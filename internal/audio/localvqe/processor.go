//go:build (production || localvqe) && windows && amd64 && cgo

package localvqe

import (
	"errors"
	"math"
	"os"
	"sync"

	"golang.org/x/sys/cpu"
)

func Supported() bool {
	return cpu.X86.HasAVX2 && cpu.X86.HasFMA && cpu.X86.HasF16C && cpu.X86.HasBMI2
}

// LocalVQE reads a GGUF by pathname during construction.
func withModelFile(weights []byte, open func(string) (*model, error)) (*model, error) {
	file, err := os.CreateTemp("", "sonoryx-*.gguf")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(weights)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return nil, errors.Join(err, closeErr)
	}
	return open(file.Name())
}

// WebRTC removes the echo before this model.
var silence [hop]int16

const (
	hop   = 256
	ratio = 3
	frame = 960
	// fifoPrime is the initial 12 ms of output, see stream.pending.
	fifoPrime = 3 * (frame - hop*ratio)
)

// A windowed sinc low-pass prevents aliasing on decimation and removes
// spectral images after zero insertion.
const taps = 49

var coefficients = func() [taps]float64 {
	var coeff [taps]float64
	var sum float64
	const cutoff = 7200.0 / 48000
	for i := range coeff {
		x := float64(i - taps/2)
		v := 2 * cutoff
		if x != 0 {
			v = math.Sin(2*math.Pi*cutoff*x) / (math.Pi * x)
		}
		coeff[i] = v * (0.54 - 0.46*math.Cos(2*math.Pi*float64(i)/(taps-1)))
		sum += coeff[i]
	}
	for i := range coeff {
		coeff[i] /= sum
	}
	return coeff
}()

func toSample(value float64) int16 {
	return int16(max(-32768, min(32767, math.Round(value))))
}

// lowPass keeps its history twice, so the last taps are always contiguous.
type lowPass struct {
	history [2 * taps]float64
	next    int
}

func (f *lowPass) push(sample float64) {
	f.history[f.next], f.history[f.next+taps] = sample, sample
	f.next = (f.next + 1) % taps
}

func (f *lowPass) sample() int16 {
	var sum float64
	for i, value := range f.history[f.next : f.next+taps] {
		sum += value * coefficients[i]
	}
	return toSample(sum)
}

// upsampler is lowPass after zero insertion, without multiplying the zeros.
type upsampler struct {
	history [(taps + ratio - 1) / ratio]float64 // newest first
}

func (u *upsampler) push(sample int16, out []int16) {
	copy(u.history[1:], u.history[:])
	u.history[0] = float64(sample) * ratio
	for phase := range ratio {
		var sum float64
		for i, at := 0, taps-1-phase; at >= 0; i, at = i+1, at-ratio {
			sum += u.history[i] * coefficients[at]
		}
		out[phase] = toSample(sum)
	}
}

type stream struct {
	micFilter    lowPass
	outputFilter upsampler
	mic, out     [hop]int16
	used         int
	// A 20 ms input advances the model by 1, 1, 1, then 2 hops.
	// Prime the FIFO with 12 ms so the caller always receives 20 ms.
	pending [frame + hop*ratio]int16
	queued  int
}

// Processor removes noise from 48 kHz mono microphone frames.
type Processor struct {
	mu             sync.Mutex
	model          *model
	loading        bool
	loadErr        error
	active         bool // stream continues the previous frame
	closed         bool
	epoch, capture uint64
	stream         stream
}

func NewProcessor() *Processor {
	if !Available() {
		return nil
	}
	return &Processor{}
}

func (p *Processor) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed, p.active = true, false
	if p.model != nil {
		p.model.close()
		p.model = nil
	}
}

// prepare runs without the capture lock. A recorder may close while the
// native library is still loading, in which case the worker owns cleanup.
func (p *Processor) prepare() {
	m, err := loadModel()
	if err == nil {
		// The first inference allocates the streaming graph and scratch buffers.
		var silence, out [hop]int16
		if err = m.process(&silence, &out); err != nil {
			m.close()
			m = nil
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.loading = false
	if p.closed {
		if m != nil {
			m.close()
		}
		return
	}
	p.model, p.loadErr = m, err
}

// Process reports whether the model is still loading. While it is loading the
// caller forwards the original samples without changing filters.
func (p *Processor) Process(samples []int16, enabled bool, epoch, capture uint64) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false, nil
	}
	if !enabled {
		p.active = false
		return false, nil
	}
	if len(samples) != frame {
		return false, errors.New("LocalVQE requires 960 samples at 48 kHz")
	}
	if p.loadErr != nil {
		err := p.loadErr
		p.loadErr = nil
		return false, err
	}
	if p.model == nil {
		if !p.loading {
			p.loading = true
			go p.prepare()
		}
		return true, nil
	}
	if !p.active || p.epoch != epoch || p.capture != capture {
		p.model.reset()
		p.stream = stream{queued: fifoPrime}
		p.active, p.epoch, p.capture = true, epoch, capture
	}
	return false, p.run(samples)
}

// run replaces samples with the output of the model.
func (p *Processor) run(samples []int16) error {
	s := &p.stream
	for i, sample := range samples {
		s.micFilter.push(float64(sample))
		if i%ratio != ratio-1 {
			continue
		}
		s.mic[s.used] = s.micFilter.sample()
		s.used++
		if s.used < hop {
			continue
		}
		if err := p.model.process(&s.mic, &s.out); err != nil {
			p.active = false
			return err
		}
		s.used = 0
		for _, value := range s.out {
			s.outputFilter.push(value, s.pending[s.queued:])
			s.queued += ratio
		}
	}
	copy(samples, s.pending[:frame])
	s.queued -= frame
	copy(s.pending[:s.queued], s.pending[frame:frame+s.queued])
	return nil
}
