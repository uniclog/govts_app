package device

import (
	"errors"
	"sync"
	"time"
)

var errAudioClosed = errors.New("audio stream closed")

// NullAudio is an AudioDevice without hardware: the microphone records
// silence in real time and the speaker discards what it gets. It suits bots,
// text-only clients and tests.
type NullAudio struct{}

func (NullAudio) OpenRecorder(format AudioFormat) (Recorder, error) {
	frame := time.Second * time.Duration(format.SamplesPerFrame) / time.Duration(format.SampleRate)
	return &nullRecorder{frame: frame, done: make(chan struct{}), next: time.Now()}, nil
}

func (NullAudio) OpenPlayer(AudioFormat) (Player, error) { return &nullPlayer{}, nil }

type nullRecorder struct {
	frame time.Duration
	next  time.Time
	once  sync.Once
	done  chan struct{}
}

func (r *nullRecorder) Read(samples []int16) (int, error) {
	r.next = r.next.Add(r.frame)
	timer := time.NewTimer(time.Until(r.next))
	defer timer.Stop()
	select {
	case <-r.done:
		return 0, errAudioClosed
	case <-timer.C:
	}
	clear(samples)
	return len(samples), nil
}

func (r *nullRecorder) Close() error {
	r.once.Do(func() { close(r.done) })
	return nil
}

type nullPlayer struct {
	mu     sync.Mutex
	closed bool
}

func (p *nullPlayer) Write([]int16) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errAudioClosed
	}
	return nil
}

func (p *nullPlayer) SetDeafened(bool) error { return nil }

func (p *nullPlayer) Close() error {
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	return nil
}
