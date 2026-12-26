//go:build !cgo || nornnoise

package rnnoise

import (
	"fmt"

	"uniclog.io/sonoryx/internal/audio"
)

// Available reports whether this build carries the RNNoise model. This build
// has no C toolchain or opted out with the nornnoise tag: the processor keeps
// the same contract but leaves the samples unchanged.
const Available = false

// NewMicrophoneFilter skips the optional capture stage when RNNoise is unavailable.
func NewMicrophoneFilter(audio.CodecConfig, Settings) (audio.PCMFilter, error) { return nil, nil }

// Processor is the pass-through stand-in for builds without RNNoise.
type Processor struct {
	closed bool
}

func New(...Settings) (*Processor, error) { return &Processor{}, nil }

func (p *Processor) Reset() error {
	p.closed = false
	return nil
}

func (p *Processor) Process(samples []int16) error {
	if p.closed {
		return ErrClosed
	}
	if len(samples)%FrameSize != 0 {
		return fmt.Errorf("RNNoise requires blocks divisible by %d samples, got %d", FrameSize, len(samples))
	}
	return nil
}

func (p *Processor) Close() error {
	p.closed = true
	return nil
}
