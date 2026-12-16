// Package sound sets the notification sounds and spoken announcements of a
// client, previews them and plays the cues of the user's own audio
// switches. Reach it through sdk.Client.Sound. Setters save their value in
// the client's preferences.
package sound

import (
	"context"
	"errors"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/soundprefs"
	"uniclog.io/sonoryx/sdk/device"
	"uniclog.io/sonoryx/sdk/internal/profile"
)

// Sound packs for SetPack.
const (
	PackShort  = soundprefs.SoundPackShort
	PackSoft   = soundprefs.SoundPackSoft
	PackLow    = soundprefs.SoundPackLow
	PackDouble = soundprefs.SoundPackDouble
	PackSignal = soundprefs.SoundPackSignal
)

// Cues lists the cue IDs of SetCue, in a stable order: the user's own
// actions (mic-off, away, message-sent and so on), then other participants
// joining and leaving.
func Cues() []string { return append([]string(nil), soundprefs.ButtonCues...) }

// Client sets the sounds of one sdk.Client.
type Client struct {
	core    *clientcore.App
	profile *profile.Store
	// device is nil for a hosted client, which previews on its own devices.
	device device.AudioDevice
}

// New is called by package sdk; dev is nil for a hosted client.
func New(core *clientcore.App, store *profile.Store, dev device.AudioDevice) *Client {
	return &Client{core: core, profile: store, device: dev}
}

// saved records the core's audio settings after a setter succeeded.
func (c *Client) saved(err error) error {
	if err == nil {
		c.profile.SaveAudio()
	}
	return err
}

// SetPack selects the notification sound pack (see the Pack constants).
func (c *Client) SetPack(id string) error { return c.saved(c.core.SetSoundPack(id)) }

// SetVolume sets the notification and announcement volume (0..1).
func (c *Client) SetVolume(value float32) error { return c.saved(c.core.SetSoundVolume(value)) }

// SetCue turns one notification cue of Cues on or off.
func (c *Client) SetCue(id string, enabled bool) error {
	return c.saved(c.core.SetSoundCue(id, enabled))
}

// Announcements are the spoken phrases for others joining, leaving, going
// away and returning. Voice is "female" or "male". Language is ru, en, ky or
// empty to follow the client's locale.
type Announcements struct {
	Join     bool   `json:"join"`
	Leave    bool   `json:"leave"`
	Away     bool   `json:"away"`
	Returned bool   `json:"returned"`
	Voice    string `json:"voice"`
	Language string `json:"language"`
}

// Announcements returns the phrase settings as the client applies them,
// with the saved language choice (empty when it follows the locale).
func (c *Client) Announcements() Announcements {
	applied := c.core.Announcements()
	language := ""
	if saved := c.profile.Read().Announcements; saved != nil {
		language = saved.Language
	}
	return Announcements{
		Join: applied.Join, Leave: applied.Leave, Away: applied.Away, Returned: applied.Returned,
		Voice: applied.Voice, Language: language,
	}
}

// SpokenLanguage is the language the phrases are spoken in now: the saved
// choice or, without one, the one that follows the locale.
func (c *Client) SpokenLanguage() string { return c.core.Announcements().Language }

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
	c.profile.SaveAudio()
	return nil
}

// Cue is a sound of the user's own microphone and speaker switches. A client
// that draws its own mute and deafen buttons plays them around the switch.
type Cue int

const (
	CueMicMuted Cue = iota
	CueMicUnmuted
	CueSpeakerMuted
	CueSpeakerUnmuted
)

func (c Cue) kind() (clientcore.NotificationSoundKind, bool) {
	switch c {
	case CueMicMuted:
		return clientcore.NotificationMicMuted, true
	case CueMicUnmuted:
		return clientcore.NotificationMicUnmuted, true
	case CueSpeakerMuted:
		return clientcore.NotificationSpeakerMuted, true
	case CueSpeakerUnmuted:
		return clientcore.NotificationSpeakerUnmuted, true
	}
	return 0, false
}

// Play plays a cue unless the user turned it off.
func (c *Client) Play(cue Cue) {
	if kind, ok := cue.kind(); ok {
		c.core.PlayCue(kind)
	}
}

// Lead is how long to wait after Play before deafening, so the deafen does
// not cut the cue off. Zero means nothing will play.
func (c *Client) Lead(cue Cue) time.Duration {
	if kind, ok := cue.kind(); ok {
		return c.core.CueLead(kind)
	}
	return 0
}

// ErrNoDevice: the client plays through its host's own audio, not an SDK
// AudioDevice, so the SDK cannot open a player itself.
var ErrNoDevice = errors.New("this client has no SDK audio device")

// Preview plays every notification of the current sound pack at the sound
// volume. It plays through the session while connected and opens its own
// player otherwise. It returns when done or when ctx ends.
func (c *Client) Preview(ctx context.Context) error {
	pack, volume := c.core.SoundPreviewSettings()
	return c.playPreview(ctx, volume,
		func(ctx context.Context) bool { return c.core.PlaySoundPreviewInSession(ctx, pack) },
		func() [][]int16 { return c.core.RenderSoundPreview(pack, volume) },
		100*time.Millisecond)
}

// PreviewAnnouncements speaks every phrase in the selected voice and
// language, as Preview plays the sounds.
func (c *Client) PreviewAnnouncements(ctx context.Context) error {
	_, volume := c.core.SoundPreviewSettings()
	return c.playPreview(ctx, volume, c.core.PlayAnnouncementPreviewInSession, c.core.RenderAnnouncementPreview, 800*time.Millisecond)
}

func (c *Client) playPreview(ctx context.Context, volume float32, inSession func(context.Context) bool, render func() [][]int16, pause time.Duration) error {
	if volume <= 0 || inSession(ctx) {
		return nil
	}
	if c.device == nil {
		return ErrNoDevice
	}
	format := device.DefaultFormat()
	player, err := c.device.OpenPlayer(format)
	if err != nil {
		return err
	}
	defer func() { _ = player.Close() }()
	frame := format.SamplesPerFrame * format.Channels
	for _, samples := range render() {
		// Whole frames, the last one padded with silence; Write paces them.
		for start := 0; start < len(samples); start += frame {
			chunk := make([]int16, frame)
			copy(chunk, samples[start:min(start+frame, len(samples))])
			if err := player.Write(chunk); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
	return nil
}
