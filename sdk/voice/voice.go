// Package voice controls the local voice: the microphone and speaker
// switches, away, voice processing (noise suppression, gain, voice gate),
// participant volumes and the microphone test. Reach it through
// sdk.Client.Voice. Setters save their value in the client's preferences,
// except mute, which lasts for the process.
package voice

import (
	"context"
	"errors"
	"sync"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/rnnoise"
	"uniclog.io/sonoryx/internal/audio/vad"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/sdk/device"
	"uniclog.io/sonoryx/sdk/internal/profile"
)

// Voice gate modes for SetVADMode.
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

// NoiseSuppressionAvailable reports whether this build carries RNNoise. It
// needs cgo; without it SetNoiseSuppression has no effect.
func NoiseSuppressionAvailable() bool { return rnnoise.Available }

// WebRTCVADAvailable reports whether speech detection is built in.
// Without it the voice gate uses the input level for all enabled modes.
func WebRTCVADAvailable() bool { return vad.WebRTCAvailable }

var (
	// ErrMicrophoneBusy: a voice session holds the microphone.
	ErrMicrophoneBusy = errors.New("the microphone is in use by the voice session")
	// ErrNoDevice: the client plays through its host's own audio, not an
	// SDK AudioDevice, so the SDK cannot open the microphone itself.
	ErrNoDevice = errors.New("this client has no SDK audio device")
)

// Client controls the voice of one sdk.Client.
type Client struct {
	core    *clientcore.App
	profile *profile.Store
	device  device.AudioDevice
	server  func() string

	mu sync.Mutex
	// test is the running TestMicrophone.
	test *micTest
}

type micTest struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// New is called by package sdk. dev is nil for a hosted client; server
// returns the current server's history key.
func New(core *clientcore.App, store *profile.Store, dev device.AudioDevice, server func() string) *Client {
	return &Client{core: core, profile: store, device: dev, server: server}
}

func (c *Client) saved(err error) error {
	if err == nil {
		c.profile.SaveAudio()
	}
	return err
}

// SetMuted switches the microphone off or on. Mute is not saved: a new
// session starts with the microphone as the user left it in this process.
func (c *Client) SetMuted(value bool) error { return c.core.SetMuted(value) }

// SetDeafened switches incoming sound off or on.
func (c *Client) SetDeafened(value bool) error { return c.saved(c.core.SetDeafened(value)) }

// SetAway marks the user away or back; with SetMuteOnAway and
// SetDeafenOnAway it also mutes or deafens until the user returns.
func (c *Client) SetAway(ctx context.Context, away bool) error { return c.core.SetAway(ctx, away) }

// ToggleAway flips away as it stands now, in one step, so two quick presses
// cannot both read the old value. changed is false when nothing was sent.
func (c *Client) ToggleAway(ctx context.Context) (changed, away bool, err error) {
	return c.core.ToggleAway(ctx)
}

// Wake asks another participant to come back with a sound cue.
func (c *Client) Wake(ctx context.Context, sessionID uint64) error {
	return c.core.Wake(ctx, sessionID)
}

// SetMuteOnAway mutes the microphone while away.
func (c *Client) SetMuteOnAway(value bool) {
	c.core.SetMuteOnAway(value)
	c.profile.SaveAudio()
}

// SetDeafenOnAway deafens while away.
func (c *Client) SetDeafenOnAway(value bool) {
	c.core.SetDeafenOnAway(value)
	c.profile.SaveAudio()
}

// ParticipantVolume is the local playback volume of another participant
// (1 = as sent).
func (c *Client) ParticipantVolume(sessionID uint64) float32 {
	return c.core.ParticipantVolume(sessionID)
}

// SetParticipantVolume sets the local playback volume of another participant
// (0..MaxParticipantVolume, 1 = as sent). With SetRememberVolumes on it is
// kept for that participant's account on this server.
func (c *Client) SetParticipantVolume(sessionID uint64, value float32) error {
	if err := c.core.SetParticipantVolume(sessionID, value); err != nil {
		return err
	}
	c.profile.SaveVolume(c.server(), sessionID, value)
	return nil
}

// SetRememberVolumes turns saving of participant volumes on or off. Off
// keeps the saved values but stops applying them.
func (c *Client) SetRememberVolumes(remember bool) {
	c.profile.Update(func(s *clientsettings.Settings) { s.RememberParticipantVolumes = remember })
	c.profile.PushVolumes(c.server())
}

// SetNoiseSuppression selects RNNoise when available or turns noise suppression off.
func (c *Client) SetNoiseSuppression(enabled bool) {
	if enabled && !rnnoise.Available {
		return
	}
	c.core.SetRNNoiseEnabled(enabled)
	c.profile.SaveNoiseSuppressor()
}

// SetNoiseSuppressor selects off, rnnoise or gtcrn for microphone noise.
func (c *Client) SetNoiseSuppressor(mode string) error {
	if mode == audio.NoiseRNNoise && !rnnoise.Available {
		return errors.New("RNNoise is unavailable")
	}
	if err := c.core.SetNoiseSuppressor(mode); err != nil {
		return err
	}
	c.profile.SaveNoiseSuppressor()
	return nil
}

// SetEchoCancellation controls the playback reference independently of noise suppression.
func (c *Client) SetEchoCancellation(enabled bool) error {
	return c.saved(c.core.SetEchoCancellation(enabled))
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
	c.profile.SaveAudio()
}

// SetVADMode selects how the voice gate decides: VADModeLevel, VADModeVAD or
// VADModeHybrid.
func (c *Client) SetVADMode(mode string) error { return c.saved(c.core.SetVADMode(mode)) }

// SetVADSensitivity sets the voice gate threshold (0..1, higher opens sooner).
func (c *Client) SetVADSensitivity(value float32) error {
	return c.saved(c.core.SetVADSensitivity(value))
}

// SetVoiceReserveKiB sets the bandwidth (KiB/s) the client keeps for voice
// when it shares the link with screen and file traffic.
func (c *Client) SetVoiceReserveKiB(value int) error {
	return c.saved(c.core.SetVoiceReserveKiB(value))
}

// TestMicrophone runs the microphone through the noise filter and voice gate
// without a connection, until ctx ends: watch the levels with
// diag.Client.AudioMeter and the gate with State.Audio.VADOpen. It fails with
// ErrMicrophoneBusy while a session holds the microphone; Connect,
// StopMicrophoneTest and a new TestMicrophone end it.
func (c *Client) TestMicrophone(ctx context.Context) error {
	if c.device == nil {
		return ErrNoDevice
	}
	c.StopMicrophoneTest()
	if active, _, _ := c.core.AudioConnectionState(); active {
		return ErrMicrophoneBusy
	}
	ctx, cancel := context.WithCancel(ctx)
	test := &micTest{cancel: cancel, done: make(chan struct{})}
	c.mu.Lock()
	c.test = test
	c.mu.Unlock()
	defer func() {
		cancel()
		c.mu.Lock()
		if c.test == test {
			c.test = nil
		}
		c.mu.Unlock()
		close(test.done)
	}()
	err := c.core.RunMicrophonePreview(ctx, func(config audio.CodecConfig) (audio.Recorder, error) {
		return c.device.OpenRecorder(device.AudioFormat{SampleRate: config.SampleRate, Channels: config.Channels, SamplesPerFrame: config.SamplesPerFrame})
	})
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil
	}
	return err
}

// StopMicrophoneTest ends a running TestMicrophone and waits until the
// microphone is free.
func (c *Client) StopMicrophoneTest() {
	c.mu.Lock()
	test := c.test
	c.mu.Unlock()
	if test != nil {
		test.cancel()
		<-test.done
	}
}
