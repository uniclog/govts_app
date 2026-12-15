package sdk

import (
	"context"
	"errors"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/soundprefs"
	"uniclog.io/sonoryx/sdk/internal/profile"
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

const maxAliasRunes = 64

// ErrUnknownServer: the address is not in the server history.
var ErrUnknownServer = errors.New("server is not in the history")

// saveAudio records the core's audio settings after a setter.
func (c *Client) saveAudio() { c.profile.SaveAudio() }

// saved saves the audio settings after a setter succeeded.
func (c *Client) saved(err error) error {
	if err == nil {
		c.saveAudio()
	}
	return err
}

// Preferences returns the saved settings as the client applies them.
func (c *Client) Preferences() Preferences {
	data := c.profile.Read()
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
	c.profile.Update(func(s *clientsettings.Settings) { s.DisplayName = name })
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
	c.profile.Update(func(s *clientsettings.Settings) {
		s.Locale = normalized
		if s.Announcements != nil {
			language = s.Announcements.Language
		}
	})
	if language == "" {
		value := c.core.Announcements()
		value.Language = soundprefs.SpokenLanguage("", normalized)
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
	saved := &clientsettings.Announcements{Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned, Voice: value.Voice, Language: language}
	if err := profile.ApplyAnnouncements(c.core, saved, c.profile.Read().Locale); err != nil {
		return err
	}
	// SaveAudio keeps the saved language choice and records the rest as
	// the core applied it.
	c.profile.Update(func(s *clientsettings.Settings) { s.Announcements = saved })
	c.saveAudio()
	return nil
}

// SetRememberVolumes turns saving of participant volumes on or off. Off
// keeps the saved values but stops applying them.
func (c *Client) SetRememberVolumes(remember bool) {
	c.profile.Update(func(s *clientsettings.Settings) { s.RememberParticipantVolumes = remember })
	c.pushVolumes()
}

// serverKey is how the profile names a server: its canonical endpoint.
func serverKey(server string) string { return clientsettings.ServerKey(server) }

func (c *Client) currentServer() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return serverKey(c.options.Server)
}

// pushVolumes gives the core the saved volumes of the current server.
func (c *Client) pushVolumes() {
	data := c.profile.Read()
	volumes := map[int64]map[int64]float32{}
	if data.RememberParticipantVolumes {
		volumes = clientsettings.ServerVolumes(data.ParticipantVolumes, c.currentServer())
	}
	c.core.SetSavedParticipantVolumes(volumes)
}

// saveVolume remembers a volume for the participant's account.
func (c *Client) saveVolume(sessionID uint64, value float32) {
	view := c.core.Snapshot()
	var remote int64
	for _, p := range view.Participants {
		if p.SessionID == sessionID {
			remote = p.UserID
			break
		}
	}
	server := c.currentServer()
	saved := false
	c.profile.Update(func(s *clientsettings.Settings) {
		if !s.RememberParticipantVolumes {
			return
		}
		s.ParticipantVolumes = clientsettings.SetParticipantVolume(s.ParticipantVolumes, server, view.UserID, remote, value, value == clientcore.DefaultParticipantVolume)
		saved = true
	})
	if saved {
		c.pushVolumes()
	}
}

// recordVisits adds the server to the history each time a session to it
// starts working, until the connection ends (Disconnect, Close or the next
// Connect stop it).
func (c *Client) recordVisits(server string) {
	ctx, cancel := context.WithCancel(context.Background())
	c.mu.Lock()
	c.stopVisits = cancel
	c.mu.Unlock()
	changes, unsubscribe := c.core.Subscribe(ctx)
	go func() {
		defer unsubscribe()
		var recorded uint64
		for range changes {
			view := c.core.Snapshot()
			if view.ConnectionStatus != clientcore.ConnectionConnected || !view.SnapshotFresh || view.SessionID == recorded {
				continue
			}
			recorded = view.SessionID
			c.profile.Update(func(s *clientsettings.Settings) {
				s.RecentServers = clientsettings.VisitServer(s.RecentServers, server, view.ServerInfo.Version, time.Now())
			})
		}
	}()
}

// Servers returns the server history. Current marks the server of a working
// connection.
func (c *Client) Servers() []RecentServer {
	list := c.profile.Read().RecentServers
	clientsettings.SortServers(list)
	current := ""
	if c.core.ConnectedSession() != 0 {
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
	c.profile.Update(func(s *clientsettings.Settings) {
		for i := range s.RecentServers {
			if s.RecentServers[i].Address == address {
				found = true
				change(&s.RecentServers, i)
				return
			}
		}
	})
	if !found {
		return ErrUnknownServer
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
