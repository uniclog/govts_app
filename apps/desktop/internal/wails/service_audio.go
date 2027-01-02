package wailsui

import (
	"context"
	"log"
	"strings"
	"time"

	"uniclog.io/sonoryx/apps/desktop/internal/nativeaudio"
	"uniclog.io/sonoryx/sdk/sound"
)

// The audio setters below go through the SDK, which applies them to the core
// and saves them in settings.json.

func (s *Service) SetSoundPack(id string) error { return s.sdk.Sound().SetPack(id) }

func (s *Service) SetSoundVolume(value float32) error { return s.sdk.Sound().SetVolume(value) }

func (s *Service) SetMuteOnAway(value bool) error {
	s.sdk.Voice().SetMuteOnAway(value)
	return nil
}

func (s *Service) SetDeafenOnAway(value bool) error {
	s.sdk.Voice().SetDeafenOnAway(value)
	return nil
}

func (s *Service) SetSoundCue(id string, enabled bool) error {
	return s.sdk.Sound().SetCue(id, enabled)
}

func (s *Service) SetAway(away bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Voice().SetAway(ctx, away)
}

func (s *Service) Wake(sessionID string) error {
	id, err := parseUint64(sessionID, "sessionId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Voice().Wake(ctx, id)
}

// MessageReceived plays the cue for a message the chat store found. While the
// main window is minimised, in the tray or without focus, the hotkey popup
// window shows title and body as well.
func (s *Service) MessageReceived(title, body string) {
	s.sdk.Chat().MessageReceived()
	s.showMessagePopup(title, body)
}

// Popup groups: a popup held back during an exclusive full-screen game is
// summarised with the others of its group (apppopup.Group*).
const (
	PopupGroupMessage  = "message"
	PopupGroupPresence = "presence"
)

// showMessagePopup sends the popup only while the main window is inactive.
func (s *Service) showMessagePopup(title, body string) {
	s.showGroupedPopup(PopupGroupMessage, title, body)
}

// showGroupedPopup is showMessagePopup for a summary group.
func (s *Service) showGroupedPopup(group, title, body string) {
	s.settingsMu.RLock()
	inactive := s.hotkeyWindowInactive
	s.settingsMu.RUnlock()
	title, body = clipPopupText(title, 120), clipPopupText(body, 160)
	if !inactive || title == "" {
		return
	}
	s.hotkeyMu.Lock()
	send := s.messagePopup
	s.hotkeyMu.Unlock()
	if send == nil {
		return
	}
	if err := send(group, title, body); err != nil {
		log.Printf("message popup failed: error=%v", err)
	}
}

// clipPopupText keeps one line of at most limit characters.
func clipPopupText(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit-1]) + "…"
	}
	return text
}

func (s *Service) PreviewSoundPack() error { return s.audio.PreviewSoundPack() }

func (s *Service) StopSoundPreview() { s.audio.StopSoundPreview() }

func (s *Service) SetMuted(value bool) {
	s.audioSwitchMu.Lock()
	defer s.audioSwitchMu.Unlock()
	s.applyMuted(value)
}

// toggleMuted flips the microphone as it stands now. The target is read under
// the same lock as a button click, so a stale earlier reading cannot land late.
func (s *Service) toggleMuted() (changed, muted bool) {
	s.audioSwitchMu.Lock()
	defer s.audioSwitchMu.Unlock()
	if !s.sdk.State().Audio.CaptureAvailable {
		return false, false
	}
	before, _ := s.switches()
	s.applyMuted(!before)
	after, _ := s.switches()
	return after != before, after
}

func (s *Service) applyMuted(value bool) {
	before, _ := s.switches()
	if err := s.sdk.Voice().SetMuted(value); err != nil {
		log.Printf("set muted failed: value=%t error=%v", value, err)
		return
	}
	if before == value {
		return
	}
	if value {
		s.sdk.Sound().Play(sound.CueMicMuted)
		return
	}
	s.sdk.Sound().Play(sound.CueMicUnmuted)
}

func (s *Service) SetDeafened(value bool) error {
	// The deafen waits out its cue. A second click must wait too, or it
	// reads the old state and is lost.
	s.audioSwitchMu.Lock()
	defer s.audioSwitchMu.Unlock()
	return s.applyDeafened(value)
}

// toggleDeafened flips the speaker as it stands now, under the button lock.
func (s *Service) toggleDeafened() (changed, deafened bool, err error) {
	s.audioSwitchMu.Lock()
	defer s.audioSwitchMu.Unlock()
	_, before := s.switches()
	if err = s.applyDeafened(!before); err != nil {
		return false, before, err
	}
	_, after := s.switches()
	return after != before, after, nil
}

func (s *Service) applyDeafened(value bool) error {
	_, before := s.switches()
	if before != value && value {
		s.sdk.Sound().Play(sound.CueSpeakerMuted)
		if lead := s.sdk.Sound().Lead(sound.CueSpeakerMuted); lead > 0 {
			time.Sleep(lead)
		}
	}
	if err := s.sdk.Voice().SetDeafened(value); err != nil {
		return err
	}
	if before != value && !value {
		s.sdk.Sound().Play(sound.CueSpeakerUnmuted)
	}
	return nil
}

func (s *Service) SetRNNoiseEnabled(value bool) error {
	StopLocalVQE(s)
	s.sdk.Voice().SetNoiseSuppression(value)
	return nil
}

func (s *Service) SetEchoCancellation(enabled bool) error {
	return s.sdk.Voice().SetEchoCancellation(enabled)
}

func (s *Service) SetRNNoiseSensitivity(value float32) error {
	return s.sdk.Voice().SetNoiseStrength(value)
}

func (s *Service) SetMicrophoneGain(value float32) error {
	return s.sdk.Voice().SetMicrophoneGain(value)
}

func (s *Service) SetVADEnabled(value bool) error {
	s.sdk.Voice().SetVADEnabled(value)
	return nil
}

func (s *Service) SetVADMode(value string) error { return s.sdk.Voice().SetVADMode(value) }

func (s *Service) SetVADSensitivity(value float32) error {
	return s.sdk.Voice().SetVADSensitivity(value)
}

// while disconnected; a connected session already feeds the meter.
func (s *Service) SetMicrophonePreview(enabled bool) { s.audio.SetMicrophonePreview(enabled) }

// SetMicrophoneMonitor plays the user's processed microphone back to them; in
// a session it also blocks transmission until it is turned off.
func (s *Service) SetMicrophoneMonitor(enabled bool) error {
	return s.audio.SetMicrophoneMonitor(enabled)
}

func (s *Service) AudioDevices() (AudioDevicesDTO, error) {
	devices, err := s.audio.AudioDevices()
	if err != nil {
		return AudioDevicesDTO{}, err
	}
	selected := s.audio.DeviceSelection()
	return AudioDevicesDTO{Capture: audioDeviceDTOs(devices.Capture), Playback: audioDeviceDTOs(devices.Playback), SelectedCapture: selected.CaptureID, SelectedPlayback: selected.PlaybackID}, nil
}

func (s *Service) SetCaptureDevice(id string) error {
	if err := s.audio.SetCaptureDevice(strings.TrimSpace(id)); err != nil {
		return err
	}
	return s.saveSettings()
}

func (s *Service) SetPlaybackDevice(id string) error {
	if err := s.audio.SetPlaybackDevice(strings.TrimSpace(id)); err != nil {
		return err
	}
	return s.saveSettings()
}

func ConfigureAudio(s *Service, audio *nativeaudio.Controller) {
	s.audio = audio
	// Migrate old profiles once. Retain the selected voice and language for
	// SDK consumers, but desktop membership events use only short cues.
	value := s.sdk.Sound().Announcements()
	if value.Join || value.Leave || value.Away || value.Returned {
		value.Join, value.Leave, value.Away, value.Returned = false, false, false, false
		if err := s.sdk.Sound().SetAnnouncements(value); err != nil {
			log.Printf("disable spoken announcements: %v", err)
		}
	}
}

// switches reads the microphone and speaker as they stand now.
func (s *Service) switches() (muted, deafened bool) {
	audio := s.sdk.State().Audio
	return audio.Muted, audio.Deafened
}

// The SDK keeps participant volumes per server and account in
// settings.json, writes them once a slider settles and applies them on the
// next connection.

func (s *Service) RememberParticipantVolumes() bool {
	return s.sdk.Preferences().RememberVolumes
}

func (s *Service) SetRememberParticipantVolumes(value bool) error {
	s.sdk.Voice().SetRememberVolumes(value)
	return nil
}
