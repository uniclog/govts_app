package sdk

import "uniclog.io/sonoryx/internal/clientcore"

// VAD modes for SetVADMode.
const (
	VADModeLevel  = "level"  // open on input level
	VADModeVAD    = "vad"    // open on detected speech
	VADModeHybrid = "hybrid" // level and speech together (default)
)

// MaxParticipantVolume and MaxMicrophoneGain bound the volume setters.
const (
	MaxParticipantVolume = clientcore.MaxParticipantVolume
	MaxMicrophoneGain    = clientcore.MaxMicrophoneGain
)

// The setters below change the running client and save the value in the
// preferences (see Preferences).

// SetMuted switches the microphone off or on. Mute is not saved: a new
// session starts with the microphone as the user left it in this process.
func (c *Client) SetMuted(value bool) error { return c.core.SetMuted(value) }

// SetDeafened switches incoming sound off or on.
func (c *Client) SetDeafened(value bool) error { return c.saved(c.core.SetDeafened(value)) }

// SetParticipantVolume sets the local playback volume of another participant
// (0..MaxParticipantVolume, 1 = as sent). With RememberVolumes it is kept for
// that participant's account on this server.
func (c *Client) SetParticipantVolume(sessionID uint64, value float32) error {
	if err := c.core.SetParticipantVolume(sessionID, value); err != nil {
		return err
	}
	c.saveVolume(sessionID, value)
	return nil
}

// SetNoiseSuppression turns RNNoise on or off. Without RNNoise in the build
// (see NoiseSuppressionAvailable) it has no effect.
func (c *Client) SetNoiseSuppression(enabled bool) {
	c.core.SetRNNoiseEnabled(enabled)
	c.saveAudio()
}

// SetNoiseStrength mixes the denoised signal with the original (0..1).
func (c *Client) SetNoiseStrength(value float32) error {
	return c.saved(c.core.SetRNNoiseSensitivity(value))
}

// SetMicrophoneGain amplifies the microphone before processing
// (0..MaxMicrophoneGain).
func (c *Client) SetMicrophoneGain(value float32) error {
	return c.saved(c.core.SetMicrophoneGain(value))
}

// SetVADEnabled turns the voice gate on or off.
func (c *Client) SetVADEnabled(enabled bool) {
	c.core.SetVADEnabled(enabled)
	c.saveAudio()
}

// SetVADMode selects how the voice gate decides: VADModeLevel, VADModeVAD or
// VADModeHybrid.
func (c *Client) SetVADMode(mode string) error { return c.saved(c.core.SetVADMode(mode)) }

// SetVADSensitivity sets the voice gate threshold (0..1, higher opens sooner).
func (c *Client) SetVADSensitivity(value float32) error {
	return c.saved(c.core.SetVADSensitivity(value))
}

// SetSoundPack selects the notification sound pack.
func (c *Client) SetSoundPack(id string) error { return c.saved(c.core.SetSoundPack(id)) }

// SetSoundVolume sets the notification and announcement volume (0..1).
func (c *Client) SetSoundVolume(value float32) error { return c.saved(c.core.SetSoundVolume(value)) }

// SetSoundCue turns one notification cue on or off.
func (c *Client) SetSoundCue(id string, enabled bool) error {
	return c.saved(c.core.SetSoundCue(id, enabled))
}

// SetMuteOnAway mutes the microphone while away.
func (c *Client) SetMuteOnAway(value bool) {
	c.core.SetMuteOnAway(value)
	c.saveAudio()
}

// SetDeafenOnAway deafens while away.
func (c *Client) SetDeafenOnAway(value bool) {
	c.core.SetDeafenOnAway(value)
	c.saveAudio()
}

// SetVoiceReserveKiB sets the bandwidth (KiB/s) the client keeps for voice
// when it shares the link with screen and file traffic.
func (c *Client) SetVoiceReserveKiB(value int) error {
	return c.saved(c.core.SetVoiceReserveKiB(value))
}
