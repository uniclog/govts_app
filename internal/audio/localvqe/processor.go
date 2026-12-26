//go:build localvqe && windows && amd64 && cgo

package localvqe

import (
	"encoding/binary"
	"errors"
	"math"
	"sync"
)

const (
	hop   = 256
	ratio = 3
	frame = 960
)

// Reference carries what the player actually delivered, including silence.
// The device callback only copies PCM. The microphone thread owns inference.
type Reference struct {
	mu           sync.Mutex
	enabled      bool
	data         [frame * 5]int16
	start, count int
	generation   uint64
}

func (r *Reference) Push(pcm []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled {
		return
	}
	for len(pcm) >= 2 {
		if r.count == len(r.data) {
			r.start = (r.start + 1) % len(r.data)
			r.count--
		}
		r.data[(r.start+r.count)%len(r.data)] = int16(binary.LittleEndian.Uint16(pcm))
		r.count++
		pcm = pcm[2:]
	}
}

func (r *Reference) setEnabled(enabled bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.enabled != enabled {
		r.enabled = enabled
		r.start, r.count = 0, 0
		r.generation++
	}
}

func (r *Reference) Reset() {
	r.mu.Lock()
	r.start, r.count = 0, 0
	r.generation++
	r.mu.Unlock()
}

func (r *Reference) read(dst []int16) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Recover from a stalled capture or an exclusive-mode burst without
	// carrying the whole backlog into the next utterance.
	if r.count > 2*len(dst) {
		r.start = (r.start + r.count - len(dst)) % len(r.data)
		r.count = len(dst)
	}
	n := min(r.count, len(dst))
	for i := 0; i < n; i++ {
		dst[i] = r.data[(r.start+i)%len(r.data)]
	}
	clear(dst[n:])
	r.start = (r.start + n) % len(r.data)
	r.count -= n
	return r.generation
}

// A windowed sinc low-pass prevents aliasing on decimation and removes
// spectral images after zero insertion. The same filter runs on both inputs.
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

type lowPass struct {
	history [taps]float64
	next    int
}

func (f *lowPass) push(sample float64) {
	f.history[f.next] = sample
	f.next = (f.next + 1) % taps
}

func (f *lowPass) sample() int16 {
	var sum float64
	for i := range coefficients {
		sum += f.history[(f.next+i)%taps] * coefficients[i]
	}
	return int16(max(-32768, min(32767, math.Round(sum))))
}

type stream struct {
	micFilter, refFilter, outputFilter lowPass
	mic, ref, out                      [hop]int16
	used                               int
	// A 20 ms input advances the model by 1, 1, 1, then 2 hops.
	// Prime the FIFO with 12 ms so the caller always receives 20 ms.
	pending [frame + hop*ratio]int16
	queued  int
}

type modelSlot struct {
	model   *model
	loading bool
	err     error
}

type Processor struct {
	mu                       sync.Mutex
	reference                *Reference
	full, echoOnly           modelSlot
	active                   *model
	echo                     bool
	closed                   bool
	epoch, capture, playback uint64
	stream                   stream
}

func NewProcessor(ref *Reference) *Processor {
	if !Available() {
		return nil
	}
	return &Processor{reference: ref}
}

func (p *Processor) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.reference != nil {
		p.reference.setEnabled(false)
	}
	for _, slot := range []*modelSlot{&p.full, &p.echoOnly} {
		if slot.model != nil {
			slot.model.close()
			slot.model = nil
		}
	}
	p.active = nil
}

// prepare runs without the capture lock. A recorder may close while the
// native library is still loading, in which case the worker owns cleanup.
func (p *Processor) prepare(slot *modelSlot, denoise bool) {
	m, err := loadModel(denoise)
	if err == nil {
		// The first inference allocates the streaming graph and scratch buffers.
		var silence, out [hop]int16
		if err = m.process(&silence, &silence, &out); err != nil {
			m.close()
			m = nil
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	slot.loading = false
	if p.closed {
		if m != nil {
			m.close()
		}
		return
	}
	slot.model, slot.err = m, err
}

// Process reports whether the selected model is still loading. While it is
// loading the caller forwards the original samples without changing filters.
func (p *Processor) Process(samples []int16, denoise, echo bool, epoch, capture uint64) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false, nil
	}
	echo = echo && p.reference != nil
	if p.echo != echo {
		p.reference.setEnabled(echo)
		p.echo = echo
	}
	if !denoise && !echo {
		p.active = nil
		return false, nil
	}
	if len(samples) != frame {
		return false, errors.New("LocalVQE requires 960 samples at 48 kHz")
	}
	selected := &p.echoOnly
	if denoise {
		selected = &p.full
	}
	if selected.err != nil {
		err := selected.err
		selected.err = nil
		return false, err
	}
	if selected.model == nil {
		if !selected.loading {
			selected.loading = true
			go p.prepare(selected, denoise)
		}
		return true, nil
	}
	var ref [frame]int16
	var playback uint64
	if echo {
		playback = p.reference.read(ref[:])
	}
	if p.active != selected.model || p.epoch != epoch || p.capture != capture || p.playback != playback {
		p.active = selected.model
		p.active.reset()
		p.epoch, p.capture, p.playback = epoch, capture, playback
		p.stream = stream{queued: 3 * (frame - hop*ratio)}
	}
	s := &p.stream
	for i, sample := range samples {
		s.micFilter.push(float64(sample))
		s.refFilter.push(float64(ref[i]))
		if i%ratio != ratio-1 {
			continue
		}
		s.mic[s.used] = s.micFilter.sample()
		s.ref[s.used] = s.refFilter.sample()
		s.used++
		if s.used < hop {
			continue
		}
		if err := p.active.process(&s.mic, &s.ref, &s.out); err != nil {
			p.active = nil
			return false, err
		}
		s.used = 0
		for _, value := range s.out {
			s.outputFilter.push(float64(value) * ratio)
			for j := 0; j < ratio; j++ {
				s.pending[s.queued] = s.outputFilter.sample()
				s.queued++
				if j < ratio-1 {
					s.outputFilter.push(0)
				}
			}
		}
	}
	copy(samples, s.pending[:frame])
	s.queued -= frame
	copy(s.pending[:s.queued], s.pending[frame:frame+s.queued])
	return false, nil
}
