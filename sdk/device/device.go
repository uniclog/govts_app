// Package device holds the audio interfaces a platform implements for a
// client: PCM streams for the microphone and the speaker. Package sdk takes
// an AudioDevice in its Config; NullAudio is one without hardware.
package device

import "uniclog.io/sonoryx/internal/audio"

// AudioFormat is the PCM format the voice pipeline reads and writes: signed
// 16-bit samples, interleaved when Channels > 1.
type AudioFormat struct {
	SampleRate      int
	Channels        int
	SamplesPerFrame int
}

// DefaultFormat is the format of every voice session: 48 kHz mono, 20 ms
// frames (960 samples).
func DefaultFormat() AudioFormat {
	config := audio.DefaultCodecConfig()
	return AudioFormat{SampleRate: config.SampleRate, Channels: config.Channels, SamplesPerFrame: config.SamplesPerFrame}
}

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
