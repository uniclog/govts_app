package rnnoise

import (
	"errors"
	"math"

	"uniclog.io/sonoryx/internal/audio"
)

const (
	SampleRate = 48000
	// FrameSize is the RNNoise frame: 10 ms at 48 kHz. The cgo build checks
	// at compile time that it matches the C library.
	FrameSize = 480
)

var ErrClosed = errors.New("RNNoise processor is closed")

var _ audio.PCMFilter = (*Processor)(nil)

type Settings interface {
	RNNoiseEnabled() bool
	RNNoiseSensitivity() float32
}

func pcm16(sample float32) int16 {
	if math.IsNaN(float64(sample)) {
		return 0
	}
	if sample > math.MaxInt16 {
		return math.MaxInt16
	}
	if sample < math.MinInt16 {
		return math.MinInt16
	}
	return int16(math.Round(float64(sample)))
}
