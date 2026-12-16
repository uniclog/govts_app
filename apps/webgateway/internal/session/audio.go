package session

import (
	"context"
	"errors"

	"uniclog.io/sonoryx/internal/soundprefs"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/sound"
)

var ErrInvalidAudioSetting = errors.New("invalid audio setting")

type AudioSettings struct {
	Gain             float32 `json:"gain"`
	Noise            bool    `json:"noise"`
	NoiseSensitivity float32 `json:"noiseSensitivity"`
	VAD              bool    `json:"vad"`
	VADMode          string  `json:"vadMode"`
	VADSensitivity   float32 `json:"vadSensitivity"`
	SoundVolume      float32 `json:"soundVolume"`
	SoundPack        string  `json:"soundPack"`
	MuteOnAway       bool    `json:"muteOnAway"`
	DeafenOnAway     bool    `json:"deafenOnAway"`
	// Spoken join, leave, away and return phrases of other participants, at
	// SoundVolume. Each event first plays its short tone; CueJoin and
	// CueLeave switch the join and leave tones.
	AnnounceJoin     bool   `json:"announceJoin"`
	AnnounceLeave    bool   `json:"announceLeave"`
	AnnounceAway     bool   `json:"announceAway"`
	AnnounceReturned bool   `json:"announceReturned"`
	AnnounceVoice    string `json:"announceVoice"`
	AnnounceLanguage string `json:"announceLanguage"`
	CueJoin          bool   `json:"cueJoin"`
	CueLeave         bool   `json:"cueLeave"`
	// SoundCues switches the button cues (microphone, speaker, away, message,
	// screen, channel), keyed by soundprefs cue ID; a missing cue plays.
	SoundCues map[string]bool `json:"soundCues,omitempty"`
}

type AudioChange struct {
	Name    string   `json:"name"`
	Number  *float32 `json:"number"`
	Enabled *bool    `json:"enabled"`
	Choice  string   `json:"choice"`
}

func (s *Session) AudioSettings() AudioSettings {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	return audioSnapshot(s.Client)
}

func audioSnapshot(client *sdk.Client) AudioSettings {
	view := client.State().Audio
	announce := announcements(client)
	return AudioSettings{
		Gain: view.MicrophoneGain, Noise: view.NoiseSuppression, NoiseSensitivity: view.NoiseStrength,
		VAD: view.VADEnabled, VADMode: view.VADMode, VADSensitivity: view.VADSensitivity, SoundVolume: view.SoundVolume,
		SoundPack: view.SoundPack, MuteOnAway: view.MuteOnAway, DeafenOnAway: view.DeafenOnAway,
		AnnounceJoin: announce.Join, AnnounceLeave: announce.Leave, AnnounceAway: announce.Away, AnnounceReturned: announce.Returned,
		AnnounceVoice: announce.Voice, AnnounceLanguage: announce.Language,
		CueJoin:   soundprefs.SoundCueEnabled(view.SoundCues, soundprefs.CueUserJoin),
		CueLeave:  soundprefs.SoundCueEnabled(view.SoundCues, soundprefs.CueUserLeave),
		SoundCues: buttonCues(view.SoundCues),
	}
}

// announcements shows the language the phrases are spoken in when none was
// chosen: the page has no "follow the locale" choice.
func announcements(client *sdk.Client) sound.Announcements {
	value := client.Sound().Announcements()
	if value.Language == "" {
		value.Language = client.Sound().SpokenLanguage()
	}
	return value
}

func buttonCues(cues map[string]bool) map[string]bool {
	result := make(map[string]bool, len(soundprefs.ButtonCues))
	for _, id := range soundprefs.ButtonCues {
		if id != soundprefs.CueUserJoin && id != soundprefs.CueUserLeave {
			result[id] = soundprefs.SoundCueEnabled(cues, id)
		}
	}
	return result
}

// UpdateAudio applies one setting. The SDK saves it in the account's
// settings.json.
func (s *Session) UpdateAudio(change AudioChange) error {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	if s.ctx.Err() != nil {
		return ErrExpired
	}
	if err := change.apply(s.Client); err != nil {
		return errors.Join(ErrInvalidAudioSetting, err)
	}
	return nil
}

func (s *Session) ParticipantVolume(id uint64) float32 {
	return s.Client.Voice().ParticipantVolume(id)
}

// UpdateParticipantVolume sets and remembers the volume of a participant
// whose account is known.
func (s *Session) UpdateParticipantVolume(id uint64, volume float32) error {
	if s.ctx.Err() != nil {
		return ErrExpired
	}
	view := s.Client.State()
	var remote int64
	for _, participant := range view.Participants {
		if participant.SessionID == id {
			remote = participant.UserID
			break
		}
	}
	if view.UserID <= 0 || remote <= 0 {
		return ErrInvalidAudioSetting
	}
	if err := s.Client.Voice().SetParticipantVolume(id, volume); err != nil {
		return errors.Join(ErrInvalidAudioSetting, err)
	}
	return nil
}

func (change AudioChange) apply(client *sdk.Client) error {
	voice, sounds := client.Voice(), client.Sound()
	if change.Name == "soundCue" {
		if change.Enabled == nil || change.Number != nil || !soundprefs.KnownCue(change.Choice) {
			return ErrInvalidAudioSetting
		}
		return sounds.SetCue(change.Choice, *change.Enabled)
	}
	switch {
	case change.Number != nil && change.Enabled == nil && change.Choice == "":
		switch change.Name {
		case "gain":
			return voice.SetMicrophoneGain(*change.Number)
		case "noiseSensitivity":
			return voice.SetNoiseStrength(*change.Number)
		case "vadSensitivity":
			return voice.SetVADSensitivity(*change.Number)
		case "soundVolume":
			return sounds.SetVolume(*change.Number)
		}
	case change.Enabled != nil && change.Number == nil && change.Choice == "":
		switch change.Name {
		case "noise":
			voice.SetNoiseSuppression(*change.Enabled)
		case "vad":
			voice.SetVADEnabled(*change.Enabled)
		case "muteOnAway":
			voice.SetMuteOnAway(*change.Enabled)
		case "deafenOnAway":
			voice.SetDeafenOnAway(*change.Enabled)
		case "announceJoin":
			return updateAnnouncements(client, func(a *sound.Announcements) { a.Join = *change.Enabled })
		case "announceLeave":
			return updateAnnouncements(client, func(a *sound.Announcements) { a.Leave = *change.Enabled })
		case "announceAway":
			return updateAnnouncements(client, func(a *sound.Announcements) { a.Away = *change.Enabled })
		case "announceReturned":
			return updateAnnouncements(client, func(a *sound.Announcements) { a.Returned = *change.Enabled })
		case "cueJoin":
			return sounds.SetCue(soundprefs.CueUserJoin, *change.Enabled)
		case "cueLeave":
			return sounds.SetCue(soundprefs.CueUserLeave, *change.Enabled)
		default:
			return ErrInvalidAudioSetting
		}
		return nil
	case change.Choice != "" && change.Number == nil && change.Enabled == nil:
		switch change.Name {
		case "vadMode":
			return voice.SetVADMode(change.Choice)
		case "soundPack":
			return sounds.SetPack(change.Choice)
		case "announceVoice":
			return updateAnnouncements(client, func(a *sound.Announcements) { a.Voice = change.Choice })
		case "announceLanguage":
			return updateAnnouncements(client, func(a *sound.Announcements) { a.Language = change.Choice })
		}
	}
	return ErrInvalidAudioSetting
}

func updateAnnouncements(client *sdk.Client, change func(*sound.Announcements)) error {
	value := client.Sound().Announcements()
	change(&value)
	return client.Sound().SetAnnouncements(value)
}

// PreviewAnnouncements speaks every phrase of the saved voice
// through the session's audio. It returns at once; the phrases play over the
// next few seconds. A new preview replaces a running one, as on desktop: the
// phrase already playing finishes, the rest of the old preview is dropped.
func (s *Session) PreviewAnnouncements() error {
	return s.preview(s.Client.Sound().PreviewAnnouncements)
}

// PreviewSounds plays every cue of the selected sound pack through the
// session's audio. It shares the running preview with the announcements.
func (s *Session) PreviewSounds() error {
	return s.preview(s.Client.Sound().Preview)
}

// preview runs play in the session's audio; the gateway has no device of
// its own, so outside a voice session it plays nothing.
func (s *Session) preview(play func(context.Context) error) error {
	if s.ctx.Err() != nil {
		return ErrExpired
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.previewMu.Lock()
	if s.previewCancel != nil {
		s.previewCancel()
	}
	s.previewCancel = cancel
	s.previewMu.Unlock()
	go func() {
		defer cancel()
		_ = play(ctx)
	}()
	return nil
}
