package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// link is a connection on which both sides have proved their keys. Tests with
// a hundred servers use one without a network.
type link interface {
	Send(ctx context.Context, kind string, id wire.RequestID, body any) error
	Receive(ctx context.Context) (wire.Frame, error)
	Ping(ctx context.Context) error
	Close(reason string)
	Drop()
}

// queueSize is how many messages may wait for a slow server.
const queueSize = 512

// peer is a connected server.
type peer struct {
	id       network.ID
	conn     link
	outgoing bool
	ip       netip.Addr     // of the other side
	dialed   netip.AddrPort // where we reached it, for connections we opened
	seenAt   netip.Addr     // where it sees us
	// neighbour is false when the other side has enough neighbours. Such a
	// connection serves to join the network, not to search.
	neighbour bool
	// visit is a connection only to hand messages over.
	visit bool

	ctx    context.Context
	cancel context.CancelCauseFunc
	queue  chan outgoingFrame
	done   chan struct{} // closed when the connection is gone
	since  time.Time

	finds, treeFinds, lists, trees, puts *rate.Limiter

	// messages and frames count what was sent.
	messages, frames atomic.Int64

	// Guarded by Node.mu.
	lastPing  time.Duration
	waiting   map[wire.RequestID]chan wire.Frame
	weight    weight
	used      time.Time // when a message was last sent through it
	carried   bool      // it has been used for a message at all
	announces bool      // its address is being checked
}

type outgoingFrame struct {
	kind string
	id   wire.RequestID
	body any
}

// post queues a message and never waits. A server that does not read what it
// is sent is disconnected instead of holding up the others.
func (p *peer) post(kind string, id wire.RequestID, body any) {
	select {
	case p.queue <- outgoingFrame{kind, id, body}:
	default:
		p.cancel(errors.New("it does not read messages"))
	}
}

func (p *peer) refuse(id wire.RequestID, code, text string) {
	p.post("error", id, errorBody{Code: code, Text: text})
}

// serve reads messages until the connection ends.
func (n *Node) serve(p *peer) {
	defer n.remove(p)
	defer p.conn.Drop()
	defer p.cancel(nil)
	n.workers.Go(func() {
		p.cancel(n.pump(p.ctx, p.conn, p.queue, func(kind string) {
			p.frames.Add(1)
			if kind == "put" {
				p.messages.Add(1)
			}
			n.counters.add("sent."+kind, 1)
		}))
	})
	n.workers.Go(func() { p.cancel(n.keepAlive(p)) })
	err := n.read(p)
	if cause := context.Cause(p.ctx); cause != nil {
		err = cause
	}
	if !p.visit {
		log.Printf("network: server %s disconnected: %v", p.id, err)
	}
}

// pump sends the queued messages until the connection ends.
func (n *Node) pump(ctx context.Context, conn link, queue <-chan outgoingFrame, sent func(kind string)) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case frame := <-queue:
			sending, cancel := context.WithTimeout(ctx, n.timing.pingTimeout)
			err := conn.Send(sending, frame.kind, frame.id, frame.body)
			cancel()
			if err != nil {
				return err
			}
			sent(frame.kind)
		}
	}
}

func (n *Node) read(p *peer) error {
	for {
		frame, err := p.conn.Receive(p.ctx)
		if err != nil {
			return err
		}
		received := frame.Type
		switch frame.Type {
		case "error", "announced", "peers_list", "stored":
			// An error is never answered: two servers would go on forever.
			n.deliver(p, frame)
		case "announce":
			n.handleAnnounce(p, frame)
		case "peers":
			n.handlePeers(p, frame)
		case "tree_hello":
			n.handleTreeHello(p, frame, time.Now())
		case "tree_lost":
			n.handleTreeLost(p, frame, time.Now())
		case "put":
			n.handlePut(p, frame)
		case "find":
			n.handleFind(p, frame)
		case "found":
			n.handleFound(p, frame)
		case "survey":
			n.handleSurvey(p, frame)
		case "report":
			n.handleReport(p, frame)
		default:
			received = "unknown" // the names of a stranger must not fill the memory
			p.refuse(frame.Request(), codeUnsupported, "unknown message type")
		}
		n.counters.add("received."+received, 1)
	}
}

// deliver hands an answer to the call that waits for it.
func (n *Node) deliver(p *peer, frame wire.Frame) {
	n.mu.Lock()
	waiting := p.waiting[frame.Request()]
	delete(p.waiting, frame.Request())
	n.mu.Unlock()
	if waiting != nil {
		waiting <- frame // it has room for one
		return
	}
	if frame.Type == "error" || frame.Type == "stored" {
		n.passBack(p, frame)
	}
}

// call sends a request and waits for its answer.
func call[T any](ctx context.Context, n *Node, p *peer, kind string, body any, answer string) (T, error) {
	var result T
	id, waiting := wire.NewRequestID(), make(chan wire.Frame, 1)
	n.mu.Lock()
	p.waiting[id] = waiting
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(p.waiting, id)
		n.mu.Unlock()
	}()
	p.post(kind, id, body)
	select {
	case <-ctx.Done():
		return result, ctx.Err()
	case <-p.ctx.Done():
		return result, errors.New("the connection is lost")
	case frame := <-waiting:
		if frame.Type == "error" {
			var problem errorBody
			_ = json.Unmarshal(frame.Body, &problem)
			return result, &refusal{problem}
		}
		if frame.Type != answer {
			return result, fmt.Errorf("expected %s, got %.32q", answer, frame.Type)
		}
		return result, json.Unmarshal(frame.Body, &result)
	}
}

// refusal is an error the other server answered with.
type refusal struct{ errorBody }

func (r *refusal) Error() string {
	return fmt.Sprintf("the other server refused: %.32q %.200q", r.Code, r.Text)
}

func (n *Node) keepAlive(p *peer) error {
	return n.keepPinging(p.ctx, func() error {
		n.mu.Lock()
		idle := p.visit && p.outgoing && time.Since(p.used) > n.timing.visitIdle
		n.mu.Unlock()
		if idle {
			p.conn.Close("nothing more to hand over")
			return nil
		}
		return n.ping(p)
	})
}

func (n *Node) keepPinging(ctx context.Context, ping func() error) error {
	ticker := time.NewTicker(n.timing.pingInterval)
	defer ticker.Stop()
	for {
		// The first ping goes at once: without it the trees cannot use the
		// connection.
		if err := ping(); err != nil && ctx.Err() == nil {
			return fmt.Errorf("no answer to a ping: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// punish disconnects a server that passed on a record with a wrong signature.
// An honest one checks it first, so this is no accident.
func (n *Node) punish(p *peer, err error) {
	n.mu.Lock()
	n.banned.put(p.id, struct{}{}, time.Now().Add(banTime))
	n.counters.add("servers.punished", 1)
	n.mu.Unlock()
	p.cancel(fmt.Errorf("it sent a bad record: %w", err))
}
