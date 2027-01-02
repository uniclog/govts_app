// Package eventbus implements bounded, independent server event subscriptions.
package eventbus

import (
	"context"
	"fmt"
	"sync"

	"uniclog.io/sonoryx/sdk/subscribe"
)

// Bus is ready to use at its zero value. It never invokes consumer code.
type Bus struct {
	mu     sync.Mutex
	closed bool
	subs   map[*subscription]struct{}
}

var _ subscribe.Source = (*Bus)(nil)

type subscription struct {
	bus    *Bus
	events chan subscribe.Event
	kinds  map[subscribe.Kind]bool
	err    error // protected by bus.mu
	stop   func() bool
}

func (b *Bus) Subscribe(ctx context.Context, options subscribe.Options) (subscribe.Subscription, error) {
	if options.Buffer < 0 || options.Buffer > 4096 {
		return nil, fmt.Errorf("subscription buffer must be 0..4096")
	}
	kinds := make(map[subscribe.Kind]bool, len(options.Kinds))
	for _, kind := range options.Kinds {
		switch kind {
		case subscribe.ParticipantJoined, subscribe.ParticipantLeft, subscribe.ParticipantMoved,
			subscribe.ParticipantAudio, subscribe.ParticipantPresence, subscribe.ScreenStreamStarted,
			subscribe.ScreenStreamStopped, subscribe.ChannelUpdated, subscribe.ChannelDeleted:
			kinds[kind] = true
		default:
			return nil, fmt.Errorf("unknown server event kind %q", kind)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.closed {
		return nil, subscribe.ErrClosed
	}
	capacity := options.Buffer
	if capacity == 0 {
		capacity = 256
	}
	s := &subscription{bus: b, events: make(chan subscribe.Event, capacity), kinds: kinds}
	if b.subs == nil {
		b.subs = make(map[*subscription]struct{})
	}
	b.subs[s] = struct{}{}
	s.stop = context.AfterFunc(ctx, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.removeLocked(s, ctx.Err())
	})
	return s, nil
}

// Publish never waits for a consumer. Events contain values only, so each
// subscriber owns its copy. Callers serialize publications to preserve order.
func (b *Bus) Publish(event subscribe.Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		if len(s.kinds) != 0 && !s.kinds[event.Kind] {
			continue
		}
		select {
		case s.events <- event:
		default:
			b.removeLocked(s, subscribe.ErrOverflow)
		}
	}
}

func (b *Bus) removeLocked(s *subscription, err error) {
	if _, ok := b.subs[s]; !ok {
		return
	}
	delete(b.subs, s)
	s.err = err
	if s.stop != nil {
		s.stop()
	}
	close(s.events)
}

// Close disconnects subscribers and rejects future subscriptions.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for s := range b.subs {
		b.removeLocked(s, subscribe.ErrClosed)
	}
}

func (s *subscription) Events() <-chan subscribe.Event { return s.events }
func (s *subscription) Err() error {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	return s.err
}
func (s *subscription) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	s.bus.removeLocked(s, nil)
}
