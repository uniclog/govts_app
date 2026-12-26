package sdk

import (
	"context"
	"errors"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/soundprefs"
	"uniclog.io/sonoryx/sdk/sound"
)

// Preferences are the user's settings the SDK keeps in DataDir/settings.json
// (the desktop client's format). Setters save them on their own.
type Preferences struct {
	DisplayName      string  `json:"displayName"`
	Locale           string  `json:"locale"`
	Deafened         bool    `json:"deafened"`
	NoiseSuppression bool    `json:"noiseSuppression"`
	NoiseSuppressor  string  `json:"noiseSuppressor"`
	EchoCancellation bool    `json:"echoCancellation"`
	NoiseStrength    float32 `json:"noiseStrength"`
	MicrophoneGain   float32 `json:"microphoneGain"`
	VADEnabled       bool    `json:"vadEnabled"`
	VADMode          string  `json:"vadMode"`
	VADSensitivity   float32 `json:"vadSensitivity"`
	SoundPack        string  `json:"soundPack"`
	SoundVolume      float32 `json:"soundVolume"`
	// SoundCues has every cue of sound.Cues(), true when it plays.
	SoundCues       map[string]bool     `json:"soundCues"`
	MuteOnAway      bool                `json:"muteOnAway"`
	DeafenOnAway    bool                `json:"deafenOnAway"`
	VoiceReserveKiB int                 `json:"voiceReserveKiB"`
	Announcements   sound.Announcements `json:"announcements"`
	// RememberVolumes keeps participant volumes per server and account.
	RememberVolumes bool `json:"rememberVolumes"`
}

// Preferences returns the saved settings as the client applies them.
func (c *Client) Preferences() Preferences {
	data := c.profile.Read()
	view := c.core.Snapshot()
	locale, _ := clientsettings.NormalizeLocale(data.Locale)
	return Preferences{
		DisplayName: data.DisplayName, Locale: locale, Deafened: c.core.SavedDeafened(),
		NoiseSuppression: view.NoiseSuppressor != audio.NoiseOff, NoiseSuppressor: view.NoiseSuppressor,
		EchoCancellation: view.EchoCancellation, NoiseStrength: view.RNNoiseSensitivity, MicrophoneGain: view.MicrophoneGain,
		VADEnabled: view.VADEnabled, VADMode: view.VADMode, VADSensitivity: view.VADSensitivity,
		SoundPack: view.SoundPack, SoundVolume: view.SoundVolume, SoundCues: soundprefs.SoundCueStates(view.SoundCues),
		MuteOnAway: view.MuteOnAway, DeafenOnAway: view.DeafenOnAway, VoiceReserveKiB: c.core.VoiceReserveKiB(),
		Announcements:   c.sound.Announcements(),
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

// serverKey is how the profile names a server: its canonical endpoint.
func serverKey(server string) string { return clientsettings.ServerKey(server) }

func (c *Client) currentServer() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return serverKey(c.options.Server)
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
				s.RecentServers = clientsettings.VisitServer(s.RecentServers, server, view.ServerInfo.Version, view.ServerInfo.MediaPort, time.Now())
			})
		}
	}()
}
