// Package aec3 removes the sound of the speakers from the microphone with the
// echo canceller of WebRTC. Windows amd64 builds with cgo include it under
// the production or aec3 build tag.
package aec3

import (
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

// block is 10 ms at 48 kHz, the frame size of WebRTC.
const block = 480

// Reference carries what the player actually delivered, including silence.
// The device callback only copies PCM. The microphone thread owns the filter.
type Reference struct {
	mu           sync.Mutex
	enabled      bool
	data         [block * 10]int16
	start, count int
	generation   uint64
}

func (r *Reference) Push(pcm []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled {
		return
	}
	for ; len(pcm) >= 2; pcm = pcm[2:] {
		if r.count == len(r.data) {
			r.start = (r.start + 1) % len(r.data)
			r.count--
		}
		r.data[(r.start+r.count)%len(r.data)] = int16(binary.LittleEndian.Uint16(pcm))
		r.count++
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

// Reset starts a new echo path, for example after an output device change.
func (r *Reference) Reset() {
	r.mu.Lock()
	r.start, r.count = 0, 0
	r.generation++
	r.mu.Unlock()
}

// next takes 10 ms of playback, or reports that less than that is waiting.
func (r *Reference) next(dst *[block]int16) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count < block {
		return false
	}
	for i := range dst {
		dst[i] = r.data[(r.start+i)%len(r.data)]
	}
	r.start = (r.start + block) % len(r.data)
	r.count -= block
	return true
}

func (r *Reference) currentGeneration() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.generation
}

type echoFilter interface {
	render(*[block]int16) error
	capture(*[block]int16) error
	close()
}

// Canceller cleans 48 kHz mono microphone frames.
type Canceller struct {
	mu                sync.Mutex
	reference         *Reference
	create            func() (echoFilter, error)
	filter            echoFilter
	closed            bool
	retrying          bool
	retryAfter        time.Time
	epoch             uint64
	capture, playback uint64
}

// New returns nil when the build has no echo canceller.
func New(reference *Reference) *Canceller {
	if !Available {
		return nil
	}
	return &Canceller{
		reference: reference,
		create:    func() (echoFilter, error) { return newNative() },
	}
}

// Process removes the echo from samples in place. epoch changes with every
// mute, capture with every input device.
func (c *Canceller) Process(samples []int16, enabled bool, epoch, capture uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	if !enabled {
		c.stop()
		return nil
	}
	if len(samples)%block != 0 {
		return errors.New("echo cancellation requires 10 ms blocks at 48 kHz")
	}
	if !c.retryAfter.IsZero() && time.Now().Before(c.retryAfter) {
		return nil
	}
	c.reference.setEnabled(true)
	playback := c.reference.currentGeneration()
	if c.filter == nil || c.capture != capture || c.playback != playback {
		c.release()
		filter, err := c.create()
		if err != nil {
			return c.recoverFrom(err)
		}
		c.filter, c.capture, c.playback, c.epoch = filter, capture, playback, epoch
	}
	if err := c.run(samples, false); err != nil {
		return err
	}
	c.retrying = false
	c.retryAfter = time.Time{}
	if c.epoch != epoch {
		c.epoch = epoch
		// The filter bank still holds a few milliseconds from before the unmute.
		clear(samples[:min(block, len(samples))])
	}
	return nil
}

// ObserveMuted keeps the filter adapted while the microphone is muted, so the
// echo does not return after every unmute. It leaves samples unchanged.
func (c *Canceller) ObserveMuted(samples []int16, enabled bool, capture uint64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !enabled {
		c.stop()
		return nil
	}
	if c.filter == nil || c.capture != capture || len(samples)%block != 0 {
		return nil
	}
	return c.run(samples, true)
}

func (c *Canceller) run(samples []int16, muted bool) error {
	var speaker [block]int16
	for c.reference.next(&speaker) {
		if err := c.filter.render(&speaker); err != nil {
			return c.recoverFrom(err)
		}
	}
	// Commit the whole frame only after every block succeeds.
	var scratch [2 * block]int16
	clean := append(scratch[:0], samples...)
	for i := 0; i < len(clean); i += block {
		if err := c.filter.capture((*[block]int16)(clean[i:])); err != nil {
			return c.recoverFrom(err)
		}
	}
	if !muted {
		copy(samples, clean)
	}
	return nil
}

func (c *Canceller) release() {
	if c.filter != nil {
		c.filter.close()
		c.filter = nil
	}
}

func (c *Canceller) stop() {
	c.release()
	c.reference.setEnabled(false)
	c.retrying = false
	c.retryAfter = time.Time{}
}

// Retry once on the next live frame. Repeated failures must not rebuild the
// native filter or flood the log on every 20 ms frame.
func (c *Canceller) recoverFrom(err error) error {
	c.release()
	c.reference.setEnabled(false)
	if c.retrying {
		c.retryAfter = time.Now().Add(time.Second)
	}
	c.retrying = true
	return err
}

func (c *Canceller) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.stop()
}
