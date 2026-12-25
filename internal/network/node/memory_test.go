package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network/wire"
)

// memoryLink joins two nodes without a network.
type memoryLink struct {
	in, out chan wire.Frame
	closed  chan struct{} // shared by both ends
	once    *sync.Once
	finds   *atomic.Int64
	delay   time.Duration
}

func (l *memoryLink) Send(ctx context.Context, kind string, id wire.RequestID, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if kind == "find" && l.finds != nil {
		l.finds.Add(1)
	}
	time.Sleep(l.delay)
	select {
	case l.out <- wire.Frame{Type: kind, ID: id[:], Body: raw}:
		return nil
	case <-l.closed:
		return errors.New("closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *memoryLink) Receive(ctx context.Context) (wire.Frame, error) {
	select {
	case frame := <-l.in:
		return frame, nil
	case <-l.closed:
		return wire.Frame{}, errors.New("closed")
	case <-ctx.Done():
		return wire.Frame{}, ctx.Err()
	}
}

func (l *memoryLink) Ping(context.Context) error { return nil }
func (l *memoryLink) Close(string)               { l.Drop() }
func (l *memoryLink) Drop()                      { l.once.Do(func() { close(l.closed) }) }

// pair makes a connection that from opened to to.
func pair(t *testing.T, from, to *Node, finds *atomic.Int64) {
	t.Helper()
	slowPair(t, from, to, finds, 0)
}

func slowPair(t *testing.T, from, to *Node, finds *atomic.Int64, delay time.Duration) {
	t.Helper()
	a, b := make(chan wire.Frame, 64), make(chan wire.Frame, 64)
	closed, once := make(chan struct{}), &sync.Once{}
	ip := netip.MustParseAddr("127.0.0.1")
	start := func(n *Node, p *peer) {
		if _, err := n.add(p); err != nil {
			t.Fatal(err)
		}
		n.work(func() { n.serve(p) })
	}
	start(from, &peer{id: to.id, ip: ip, outgoing: true, neighbour: true, conn: &memoryLink{a, b, closed, once, finds, delay}})
	start(to, &peer{id: from.id, ip: ip, neighbour: true, conn: &memoryLink{b, a, closed, once, finds, delay}})
}
