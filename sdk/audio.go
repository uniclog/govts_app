package sdk

import (
	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/rnnoise"
)

// AudioFormat is the PCM format the voice pipeline reads and writes: signed
// 16-bit samples, interleaved when Channels > 1.
type AudioFormat struct {
	SampleRate      int
	Channels        int
	SamplesPerFrame int
}

// DefaultAudioFormat is the format of every voice session: 48 kHz mono,
// 20 ms frames (960 samples).
func DefaultAudioFormat() AudioFormat {
	config := audio.DefaultCodecConfig()
	return AudioFormat{SampleRate: config.SampleRate, Channels: config.Channels, SamplesPerFrame: config.SamplesPerFrame}
}

// NoiseSuppressionAvailable reports whether this build carries RNNoise. It
// needs cgo; without it the noise suppression setting has no effect.
func NoiseSuppressionAvailable() bool { return rnnoise.Available }

// AudioDevice opens PCM streams for one voice session. The SDK opens one
// recorder and one player per session and closes both when the session ends;
// closing must unblock a pending Read or Write.
type AudioDevice interface {
	OpenRecorder(AudioFormat) (Recorder, error)
	OpenPlayer(AudioFormat) (Player, error)
}

// Recorder delivers captured samples. Read blocks until it fills samples or
// fails; it returns the number of samples written.
type Recorder interface {
	Read(samples []int16) (int, error)
	Close() error
}

// Player plays mixed samples. Write blocks while the device buffer is full.
type Player interface {
	Write(samples []int16) error
	// SetDeafened is called when the user deafens; a player should drop
	// what it has buffered so the sound stops at once.
	SetDeafened(bool) error
	Close() error
}

// CaptureAvailability is optionally implemented by a Recorder whose
// microphone can disappear and return (a headset unplugged, permission
// revoked). The SDK then stops sending voice instead of failing the session.
type CaptureAvailability interface {
	Available() bool
	SetAvailabilityHandler(func(bool))
}

// coreAudio adapts an AudioDevice to the core's PCM interfaces.
type coreAudio struct{ device AudioDevice }

func (a coreAudio) NewSession() audio.Session { return coreAudioSession(a) }

type coreAudioSession struct{ device AudioDevice }

func formatOf(config audio.CodecConfig) AudioFormat {
	return AudioFormat{SampleRate: config.SampleRate, Channels: config.Channels, SamplesPerFrame: config.SamplesPerFrame}
}

func (s coreAudioSession) OpenRecorder(config audio.CodecConfig) (audio.Recorder, error) {
	// The core finds CaptureAvailability on the returned value itself.
	return s.device.OpenRecorder(formatOf(config))
}

func (s coreAudioSession) OpenPlayer(config audio.CodecConfig) (audio.DeafenPlayer, error) {
	return s.device.OpenPlayer(formatOf(config))
}
