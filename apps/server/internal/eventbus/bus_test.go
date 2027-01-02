package eventbus

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk/subscribe"
)

func TestIndependentQueuesFilteringAndOverflow(t *testing.T) {
	var bus Bus
	defer bus.Close()
	all, err := bus.Subscribe(context.Background(), subscribe.Options{Buffer: 8})
	if err != nil {
		t.Fatal(err)
	}
	slow, err := bus.Subscribe(context.Background(), subscribe.Options{Buffer: 1, Kinds: []subscribe.Kind{subscribe.ParticipantJoined}})
	if err != nil {
		t.Fatal(err)
	}
	bus.Publish(subscribe.Event{Kind: subscribe.ParticipantLeft, Revision: 1})
	bus.Publish(subscribe.Event{Kind: subscribe.ParticipantJoined, Revision: 2})
	bus.Publish(subscribe.Event{Kind: subscribe.ParticipantJoined, Revision: 3})
	if !errors.Is(slow.Err(), subscribe.ErrOverflow) {
		t.Fatalf("slow error: %v", slow.Err())
	}
	if e := <-slow.Events(); e.Revision != 2 {
		t.Fatalf("filtered event: %+v", e)
	}
	if _, ok := <-slow.Events(); ok {
		t.Fatal("overflowed queue not closed")
	}
	for revision := uint64(1); revision <= 3; revision++ {
		if e := <-all.Events(); e.Revision != revision {
			t.Fatalf("event: %+v", e)
		}
	}
	if all.Err() != nil {
		t.Fatal(all.Err())
	}
	slow.Close() // must preserve overflow error
	if !errors.Is(slow.Err(), subscribe.ErrOverflow) {
		t.Fatal(slow.Err())
	}
}

func TestLifecycle(t *testing.T) {
	var bus Bus
	ctx, cancel := context.WithCancel(context.Background())
	s, err := bus.Subscribe(ctx, subscribe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case _, ok := <-s.Events():
		if ok {
			t.Fatal("unexpected event")
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation did not close subscription")
	}
	if !errors.Is(s.Err(), context.Canceled) {
		t.Fatal(s.Err())
	}
	if _, err := bus.Subscribe(ctx, subscribe.Options{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	explicit, _ := bus.Subscribe(context.Background(), subscribe.Options{})
	explicit.Close()
	explicit.Close()
	if explicit.Err() != nil {
		t.Fatal(explicit.Err())
	}
	shutdown, _ := bus.Subscribe(context.Background(), subscribe.Options{})
	bus.Close()
	bus.Close()
	if !errors.Is(shutdown.Err(), subscribe.ErrClosed) {
		t.Fatal(shutdown.Err())
	}
	if _, err := bus.Subscribe(context.Background(), subscribe.Options{}); !errors.Is(err, subscribe.ErrClosed) {
		t.Fatal(err)
	}
	bus.Publish(subscribe.Event{})
}

func TestInvalidOptions(t *testing.T) {
	var bus Bus
	for _, options := range []subscribe.Options{{Buffer: -1}, {Buffer: 4097}, {Kinds: []subscribe.Kind{"typo"}}} {
		if _, err := bus.Subscribe(context.Background(), options); err == nil {
			t.Fatalf("accepted %+v", options)
		}
	}
}

func TestConcurrentPublishCancelAndClose(t *testing.T) {
	var bus Bus
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s, err := bus.Subscribe(ctx, subscribe.Options{})
			if err != nil {
				return
			}
			defer s.Close()
			bus.Publish(subscribe.Event{Kind: subscribe.ParticipantJoined})
			cancel()
			_ = s.Err()
		})
	}
	wg.Go(bus.Close)
	wg.Wait()
	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.subs) != 0 {
		t.Fatal("subscriptions leaked")
	}
}
