package sdk

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/soundprefs"
)

// Preferences are the user's settings the SDK keeps in DataDir/settings.json
// (the desktop client's format). Setters save them on their own.
type Preferences struct {
	DisplayName      string  `json:"displayName"`
	Locale           string  `json:"locale"`
	Deafened         bool    `json:"deafened"`
	NoiseSuppression bool    `json:"noiseSuppression"`
	NoiseStrength    float32 `json:"noiseStrength"`
	MicrophoneGain   float32 `json:"microphoneGain"`
	VADEnabled       bool    `json:"vadEnabled"`
	VADMode          string  `json:"vadMode"`
	VADSensitivity   float32 `json:"vadSensitivity"`
	SoundPack        string  `json:"soundPack"`
	SoundVolume      float32 `json:"soundVolume"`
	// SoundCues has every cue of SoundCues(), true when it plays.
	SoundCues       map[string]bool `json:"soundCues"`
	MuteOnAway      bool            `json:"muteOnAway"`
	DeafenOnAway    bool            `json:"deafenOnAway"`
	VoiceReserveKiB int             `json:"voiceReserveKiB"`
	Announcements   Announcements   `json:"announcements"`
	// RememberVolumes keeps participant volumes per server and account.
	RememberVolumes bool `json:"rememberVolumes"`
}

// Announcements are the spoken phrases for others joining, leaving, going
// away and returning. Voice is "female" or "male". Language is ru, en, ky or
// empty to follow Locale.
type Announcements struct {
	Join     bool   `json:"join"`
	Leave    bool   `json:"leave"`
	Away     bool   `json:"away"`
	Returned bool   `json:"returned"`
	Voice    string `json:"voice"`
	Language string `json:"language"`
}

// RecentServer is an entry of the server history: favorites first, then the
// thirty most recently visited.
type RecentServer struct {
	Address       string `json:"address"`
	Alias         string `json:"alias,omitempty"`
	Version       string `json:"version,omitempty"`
	Favorite      bool   `json:"favorite"`
	LastVisitedMS int64  `json:"lastVisited"`
	Current       bool   `json:"current"`
}

const (
	profileSaveDelay = 400 * time.Millisecond
	maxRecentServers = 30
	maxAliasRunes    = 64
	visitTimeout     = time.Minute
)

var errUnknownServer = errors.New("server is not in the history")

// profile is the saved settings file. It keeps fields it does not manage
// (window, hotkeys, devices) as it read them.
type profile struct {
	mu    sync.Mutex
	store *clientsettings.Store
	data  clientsettings.Settings
	timer *time.Timer
	// saveMu orders writes so a late timer cannot overwrite a newer flush.
	saveMu sync.Mutex
}

func defaultSettings() clientsettings.Settings {
	return clientsettings.Settings{
		VoiceUplinkReserveKiB: 128, RNNoiseEnabled: true, RNNoiseSensitivity: 1, MicrophoneGain: 1,
		SoundVolume: soundprefs.DefaultSoundVolume, MuteOnAway: true, HotkeyNotifications: true,
		RememberParticipantVolumes: true,
	}
}

// openProfile loads the settings and applies them to the core. A missing
// file starts from the defaults; a damaged one is replaced on the next save.
func openProfile(dir string, core *clientcore.App, logf func(string, ...any)) *profile {
	p := &profile{store: clientsettings.NewStore(filepath.Join(dir, "settings.json"))}
	data, err := p.store.Load()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf("load settings failed, using defaults: %v", err)
		}
		p.data = defaultSettings()
		applyAnnouncements(core, nil, "")
		return p
	}
	p.data = data
	var restore []error
	restore = append(restore,
		core.SetVoiceReserveKiB(data.VoiceUplinkReserveKiB),
		core.SetVADMode(data.VADMode),
		core.SetVADSensitivity(data.VADSensitivity),
		core.SetRNNoiseSensitivity(data.RNNoiseSensitivity),
		core.SetMicrophoneGain(data.MicrophoneGain),
		core.SetSoundPack(data.SoundPack),
		core.SetSoundVolume(data.SoundVolume),
		core.SetDeafened(data.Deafened),
		applyAnnouncements(core, data.Announcements, data.Locale),
	)
	core.SetRNNoiseEnabled(data.RNNoiseEnabled)
	core.SetVADEnabled(data.VADEnabled)
	core.SetMuteOnAway(data.MuteOnAway)
	core.SetDeafenOnAway(data.DeafenOnAway)
	core.SetSoundCues(data.SoundCues)
	if err := errors.Join(restore...); err != nil {
		logf("restore settings: %v", err)
	}
	return p
}

// spokenLanguage resolves an empty choice to the interface language, or to
// Russian when that language has no phrases.
func spokenLanguage(choice, locale string) string {
	if choice != "" {
		return choice
	}
	language, _ := soundprefs.NormalizeAnnounceLanguage(locale)
	return language
}

func applyAnnouncements(core *clientcore.App, saved *clientsettings.Announcements, locale string) error {
	value := soundprefs.DefaultAnnouncements()
	language := ""
	if saved != nil {
		value = soundprefs.Announcements{Join: saved.Join, Leave: saved.Leave, Away: saved.Away, Returned: saved.Returned, Voice: saved.Voice}
		language = saved.Language
	}
	value.Language = spokenLanguage(language, locale)
	return core.SetAnnouncements(value)
}

// update changes the saved data under the lock and schedules a write.
func (p *profile) update(change func(*clientsettings.Settings)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(&p.data)
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(profileSaveDelay, func() { _ = p.flush() })
}

func (p *profile) read() clientsettings.Settings {
	p.mu.Lock()
	defer p.mu.Unlock()
	data := p.data
	data.RecentServers = append([]clientsettings.RecentServer(nil), p.data.RecentServers...)
	return data
}

// flush writes pending changes now.
func (p *profile) flush() error {
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	p.mu.Lock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	data := p.data
	data.ParticipantVolumes = cloneVolumes(p.data.ParticipantVolumes)
	p.mu.Unlock()
	return p.store.Save(data)
}

func cloneVolumes(source map[string]map[string]float32) map[string]map[string]float32 {
	result := make(map[string]map[string]float32, len(source))
	for account, volumes := range source {
		result[account] = maps.Clone(volumes)
	}
	return result
}

// saveAudio records the core's current audio settings.
func (c *Client) saveAudio() {
	view := c.core.Snapshot()
	deafened := c.core.SavedDeafened()
	reserve := c.core.VoiceReserveKiB()
	announcements := c.core.Announcements()
	c.profile.update(func(s *clientsettings.Settings) {
		s.VoiceUplinkReserveKiB = reserve
		s.Deafened = deafened
		s.RNNoiseEnabled = view.RNNoiseEnabled
		s.RNNoiseSensitivity = view.RNNoiseSensitivity
		s.MicrophoneGain = view.MicrophoneGain
		s.VADEnabled = view.VADEnabled
		s.VADMode = view.VADMode
		s.VADSensitivity = view.VADSensitivity
		s.SoundPack = view.SoundPack
		s.SoundVolume = view.SoundVolume
		s.MuteOnAway = view.MuteOnAway
		s.DeafenOnAway = view.DeafenOnAway
		s.SoundCues = soundprefs.NormalizeSoundCues(view.SoundCues)
		language := ""
		if s.Announcements != nil {
			language = s.Announcements.Language
		}
		s.Announcements = &clientsettings.Announcements{Join: announcements.Join, Leave: announcements.Leave, Away: announcements.Away, Returned: announcements.Returned, Voice: announcements.Voice, Language: language}
	})
}

// saved applies err-free changes: it saves the audio settings after a
// setter succeeded.
func (c *Client) saved(err error) error {
	if err == nil {
		c.saveAudio()
	}
	return err
}

// Preferences returns the saved settings as the client applies them.
func (c *Client) Preferences() Preferences {
	data := c.profile.read()
	view := c.core.Snapshot()
	announcements := c.core.Announcements()
	language := ""
	if data.Announcements != nil {
		language = data.Announcements.Language
	}
	locale, _ := clientsettings.NormalizeLocale(data.Locale)
	return Preferences{
		DisplayName: data.DisplayName, Locale: locale, Deafened: c.core.SavedDeafened(),
		NoiseSuppression: view.RNNoiseEnabled, NoiseStrength: view.RNNoiseSensitivity, MicrophoneGain: view.MicrophoneGain,
		VADEnabled: view.VADEnabled, VADMode: view.VADMode, VADSensitivity: view.VADSensitivity,
		SoundPack: view.SoundPack, SoundVolume: view.SoundVolume, SoundCues: soundprefs.SoundCueStates(view.SoundCues),
		MuteOnAway: view.MuteOnAway, DeafenOnAway: view.DeafenOnAway, VoiceReserveKiB: c.core.VoiceReserveKiB(),
		Announcements: Announcements{
			Join: announcements.Join, Leave: announcements.Leave, Away: announcements.Away, Returned: announcements.Returned,
			Voice: announcements.Voice, Language: language,
		},
		RememberVolumes: data.RememberParticipantVolumes,
	}
}

// SetDisplayName saves the name Connect uses when ConnectOptions.Name is empty.
func (c *Client) SetDisplayName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("display name is required")
	}
	c.profile.update(func(s *clientsettings.Settings) { s.DisplayName = name })
	return nil
}

// SetLocale saves the interface language (2–8 lowercase letters, such as ru,
// en, ky). Announcements without their own language follow it.
func (c *Client) SetLocale(locale string) error {
	normalized, ok := clientsettings.NormalizeLocale(locale)
	if !ok {
		return errors.New("locale must be 2 to 8 lowercase letters")
	}
	var language string
	c.profile.update(func(s *clientsettings.Settings) {
		s.Locale = normalized
		if s.Announcements != nil {
			language = s.Announcements.Language
		}
	})
	if language == "" {
		value := c.core.Announcements()
		value.Language = spokenLanguage("", normalized)
		return c.core.SetAnnouncements(value)
	}
	return nil
}

// SetAnnouncements replaces the spoken phrase settings.
func (c *Client) SetAnnouncements(value Announcements) error {
	language := strings.TrimSpace(value.Language)
	if language != "" {
		if _, ok := soundprefs.NormalizeAnnounceLanguage(language); !ok {
			return errors.New("unknown announcement language")
		}
	}
	locale := c.profile.read().Locale
	err := c.core.SetAnnouncements(soundprefs.Announcements{
		Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned,
		Voice: value.Voice, Language: spokenLanguage(language, locale),
	})
	if err != nil {
		return err
	}
	c.profile.update(func(s *clientsettings.Settings) {
		s.Announcements = &clientsettings.Announcements{Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned, Voice: value.Voice, Language: language}
	})
	c.saveAudio()
	return nil
}

// SetRememberVolumes turns saving of participant volumes on or off. Off
// keeps the saved values but stops applying them.
func (c *Client) SetRememberVolumes(remember bool) {
	c.profile.update(func(s *clientsettings.Settings) { s.RememberParticipantVolumes = remember })
	c.pushVolumes()
}

// serverKey is how the profile names a server: its normalized endpoint.
func serverKey(server string) string {
	server = strings.TrimSpace(server)
	if endpoint, err := clientcore.ParseServerEndpoint(server); err == nil {
		return endpoint.String()
	}
	return server
}

func (c *Client) currentServer() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return serverKey(c.options.Server)
}

// pushVolumes gives the core the saved volumes of the current server.
func (c *Client) pushVolumes() {
	server := c.currentServer()
	data := c.profile.read()
	result := make(map[int64]map[int64]float32)
	if data.RememberParticipantVolumes {
		prefix := server + "|"
		for account, volumes := range data.ParticipantVolumes {
			local, err := strconv.ParseInt(strings.TrimPrefix(account, prefix), 10, 64)
			if !strings.HasPrefix(account, prefix) || err != nil {
				continue
			}
			remote := make(map[int64]float32, len(volumes))
			for user, value := range volumes {
				if id, err := strconv.ParseInt(user, 10, 64); err == nil {
					remote[id] = value
				}
			}
			result[local] = remote
		}
	}
	c.core.SetSavedParticipantVolumes(result)
}

// saveVolume remembers a volume for the participant's account.
func (c *Client) saveVolume(sessionID uint64, value float32) {
	view := c.core.Snapshot()
	var remote int64
	for _, p := range view.Participants {
		if p.SessionID == sessionID {
			remote = p.UserID
		}
	}
	server := c.currentServer()
	saved := false
	c.profile.update(func(s *clientsettings.Settings) {
		if !s.RememberParticipantVolumes || view.UserID == 0 || remote == 0 {
			return
		}
		account := server + "|" + strconv.FormatInt(view.UserID, 10)
		user := strconv.FormatInt(remote, 10)
		if s.ParticipantVolumes == nil {
			s.ParticipantVolumes = make(map[string]map[string]float32)
		}
		volumes := s.ParticipantVolumes[account]
		if value == clientcore.DefaultParticipantVolume {
			delete(volumes, user)
			if len(volumes) == 0 {
				delete(s.ParticipantVolumes, account)
			}
		} else {
			if volumes == nil {
				volumes = make(map[string]float32)
				s.ParticipantVolumes[account] = volumes
			}
			volumes[user] = value
		}
		saved = true
	})
	if saved {
		c.pushVolumes()
	}
}

// recordVisit adds the server to the history once the connection works.
func (c *Client) recordVisit(server string) {
	ctx, cancel := context.WithTimeout(context.Background(), visitTimeout)
	c.mu.Lock()
	if c.stopVisit != nil {
		c.stopVisit()
	}
	c.stopVisit = cancel
	c.mu.Unlock()
	changes, unsubscribe := c.core.Subscribe(ctx)
	go func() {
		defer cancel()
		defer unsubscribe()
		for range changes {
			view := c.core.Snapshot()
			if view.ConnectionStatus != clientcore.ConnectionConnected || !view.SnapshotFresh {
				continue
			}
			c.profile.update(func(s *clientsettings.Settings) {
				s.RecentServers = visit(s.RecentServers, server, view.ServerInfo.Version)
			})
			return
		}
	}()
}

func visit(list []clientsettings.RecentServer, address, version string) []clientsettings.RecentServer {
	index := -1
	for i := range list {
		if list[i].Address == address {
			index = i
		}
	}
	if index < 0 {
		list = append(list, clientsettings.RecentServer{Address: address})
		index = len(list) - 1
	}
	list[index].LastVisited = time.Now().UnixMilli()
	list[index].Version = version
	sortServers(list)
	unpinned := 0
	kept := list[:0]
	for _, server := range list {
		if !server.Favorite {
			unpinned++
			if unpinned > maxRecentServers {
				continue
			}
		}
		kept = append(kept, server)
	}
	return kept
}

func sortServers(list []clientsettings.RecentServer) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Favorite != list[j].Favorite {
			return list[i].Favorite
		}
		return list[i].LastVisited > list[j].LastVisited
	})
}

// Servers returns the server history. Current marks the server of a working
// connection.
func (c *Client) Servers() []RecentServer {
	list := c.profile.read().RecentServers
	sortServers(list)
	current := ""
	if c.core.Snapshot().ConnectionStatus == clientcore.ConnectionConnected {
		current = c.currentServer()
	}
	result := make([]RecentServer, 0, len(list))
	for _, s := range list {
		result = append(result, RecentServer{Address: s.Address, Alias: s.Alias, Version: s.Version, Favorite: s.Favorite, LastVisitedMS: s.LastVisited, Current: s.Address == current})
	}
	return result
}

// changeServer applies change to the history entry of address.
func (c *Client) changeServer(address string, change func(*[]clientsettings.RecentServer, int)) error {
	address = serverKey(address)
	found := false
	c.profile.update(func(s *clientsettings.Settings) {
		for i := range s.RecentServers {
			if s.RecentServers[i].Address == address {
				found = true
				change(&s.RecentServers, i)
				return
			}
		}
	})
	if !found {
		return errUnknownServer
	}
	return nil
}

// SetServerFavorite pins a server to the top of the history.
func (c *Client) SetServerFavorite(address string, favorite bool) error {
	return c.changeServer(address, func(list *[]clientsettings.RecentServer, i int) { (*list)[i].Favorite = favorite })
}

// SetServerAlias names a server in the history (at most 64 characters, empty
// to clear).
func (c *Client) SetServerAlias(address, alias string) error {
	alias = strings.TrimSpace(alias)
	if len([]rune(alias)) > maxAliasRunes {
		return errors.New("server alias must be at most 64 characters")
	}
	return c.changeServer(address, func(list *[]clientsettings.RecentServer, i int) { (*list)[i].Alias = alias })
}

// DeleteServer removes a server from the history.
func (c *Client) DeleteServer(address string) error {
	return c.changeServer(address, func(list *[]clientsettings.RecentServer, i int) {
		*list = append((*list)[:i], (*list)[i+1:]...)
	})
}
