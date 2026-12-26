//go:build cgo && !nornnoise

package rnnoise

import (
	"fmt"

	lib "github.com/MarcosTypeAP/go-rnnoise"
	"uniclog.io/sonoryx/internal/audio"
)

// Available reports whether this build carries the RNNoise model. Builds
// without cgo, or with the nornnoise tag, pass audio through unchanged.
const Available = true

// NewMicrophoneFilter creates a filter for the client's capture format.
func NewMicrophoneFilter(config audio.CodecConfig, settings Settings) (audio.PCMFilter, error) {
	if config.SampleRate != SampleRate || config.Channels != 1 {
		return nil, fmt.Errorf("RNNoise requires %d Hz mono audio, got %d Hz with %d channels", SampleRate, config.SampleRate, config.Channels)
	}
	if config.SamplesPerFrame%FrameSize != 0 {
		return nil, fmt.Errorf("RNNoise frame size %d does not divide client frame size %d", FrameSize, config.SamplesPerFrame)
	}
	processor, err := New(settings)
	if err != nil {
		return nil, fmt.Errorf("create RNNoise processor: %w", err)
	}
	return processor, nil
}

// Both conversions fail to compile if the C library changes its frame size.
const (
	_ = uint(lib.FrameSize - FrameSize)
	_ = uint(FrameSize - lib.FrameSize)
)

// Processor applies the built-in RNNoise model to one mono 48 kHz PCM stream.
// It must be used sequentially because the model keeps history between frames.
type Processor struct {
	state      *lib.DenoiseState
	frame      []float32
	settings   Settings
	needsReset bool
}

func New(settings ...Settings) (*Processor, error) {
	p := &Processor{frame: make([]float32, FrameSize)}
	if len(settings) > 0 {
		p.settings = settings[0]
	}
	if err := p.Reset(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Processor) Reset() error {
	state, err := lib.New(nil)
	if err != nil {
		return fmt.Errorf("initialize RNNoise: %w", err)
	}
	p.state = state
	p.needsReset = false
	if len(p.frame) != FrameSize {
		p.frame = make([]float32, FrameSize)
	}
	return nil
}

func (p *Processor) Process(samples []int16) error {
	if p.state == nil {
		return ErrClosed
	}
	enabled := true
	if p.settings != nil {
		enabled = p.settings.RNNoiseEnabled()
	}
	if !enabled {
		p.needsReset = true
		return nil
	}
	if p.needsReset {
		if err := p.Reset(); err != nil {
			return err
		}
	}
	if len(samples)%FrameSize != 0 {
		return fmt.Errorf("RNNoise requires blocks divisible by %d samples, got %d", FrameSize, len(samples))
	}
	for offset := 0; offset < len(samples); offset += FrameSize {
		for i := range FrameSize {
			p.frame[i] = float32(samples[offset+i])
		}
		p.state.ProcessFrame(p.frame, p.frame)
		strength := float32(1)
		if p.settings != nil {
			strength = p.settings.RNNoiseSensitivity()
		}
		for i := range FrameSize {
			dry := float32(samples[offset+i])
			samples[offset+i] = pcm16(dry + (p.frame[i]-dry)*strength)
		}
	}
	return nil
}

func (p *Processor) Close() error {
	p.state = nil
	p.frame = nil
	return nil
}
