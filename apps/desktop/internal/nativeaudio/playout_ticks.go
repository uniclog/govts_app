package nativeaudio

import (
	"sync"

	"uniclog.io/sonoryx/internal/audio/localvqe"
)

// playoutTicks counts the codec frames the current output device consumed
// for audio.PlayoutClock. It outlives device switches, so the pipeline keeps
// one playout clock.
//
// Frames are counted rather than sent one value each, so a pipeline that falls
// behind catches up on the exact number of frames played instead of losing
// the ones a full channel would drop. Only the current device counts: a
// player is opened under a new id and becomes current in handOver, which also
// discards frames the old device counted but the pipeline never took. An old
// device's callback that is still running is ignored from then on, because
// the check and the count happen under the same lock as the hand-over.
type playoutTicks struct {
	mu        sync.Mutex
	device    uint64
	pending   int
	ready     chan struct{}
	reference *localvqe.Reference
}

func newPlayoutTicks() *playoutTicks {
	return &playoutTicks{ready: make(chan struct{}, 1)}
}

// add counts frames consumed by device; another device's frames are ignored.
func (t *playoutTicks) add(device uint64, frames int) {
	if frames <= 0 {
		return
	}
	t.mu.Lock()
	if device != t.device {
		t.mu.Unlock()
		return
	}
	t.pending += frames
	t.mu.Unlock()
	select {
	case t.ready <- struct{}{}:
	default:
	}
}

// handOver makes device the one that paces playout.
func (t *playoutTicks) handOver(device uint64) {
	t.mu.Lock()
	t.device = device
	t.pending = 0
	if t.reference != nil {
		t.reference.Reset()
	}
	t.mu.Unlock()
}

func (t *playoutTicks) recordOutput(device uint64, pcm []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if device == t.device && t.reference != nil {
		t.reference.Push(pcm)
	}
}

func (t *playoutTicks) take() (int, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	frames := t.pending
	t.pending = 0
	return frames, t.device
}
