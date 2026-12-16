package sdk

import (
	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/sdk/device"
)

// The audio interfaces live in package device; these names keep Config
// readable without a second import.
type (
	AudioFormat         = device.AudioFormat
	AudioDevice         = device.AudioDevice
	Recorder            = device.Recorder
	Player              = device.Player
	CaptureAvailability = device.CaptureAvailability
	NullAudio           = device.NullAudio
)

// DefaultAudioFormat is device.DefaultFormat.
func DefaultAudioFormat() AudioFormat { return device.DefaultFormat() }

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
