package node

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	putHops     = 16
	maxTransits = 10_000
	// maxSending is how many messages of our users are on the way at once.
	maxSending = 32
	// maxQueued bounds the unsent messages of one user.
	maxQueued = 1000
	// resendAfter is when a repeated message is delivered once more.
	resendAfter = 12 * time.Hour

	codeNoRoute = "no_route"
)

type putBody struct {
	Req        network.Signed `json:"req"`
	Ciphertext []byte         `json:"ct"`
	Hops       int            `json:"hops"`
}

// storedBody carries any final answer of a mailbox, not only a good one.
type storedBody struct {
	Reply network.Signed `json:"reply"`
}

// transit is somebody else's message that passes through this server. Nothing
// of it is kept but the way back for the answer.
type transit struct {
	from, to *peer
}

func (n *Node) handlePut(p *peer, frame wire.Frame) {
	id, now := frame.Request(), time.Now()
	var body putBody
	if json.Unmarshal(frame.Body, &body) != nil || body.Hops < 1 || body.Hops > putHops {
		p.refuse(id, codeRefused, "wrong put")
		return
	}
	put, err := network.OpenPut(body.Req, body.Ciphertext, now)
	if errors.Is(err, network.ErrSignature) || errors.Is(err, network.ErrInvalid) {
		n.punish(p, err)
		return
	}
	if err != nil {
		p.refuse(id, codeRefused, "the message has expired")
		return
	}
	if put.Origin == n.id {
		return // our own, back by a loop
	}
	n.mu.Lock()
	if n.blocked(BlockedServer, put.Origin) {
		n.mu.Unlock()
		p.refuse(id, codeRefused, "this server takes nothing from the origin")
		return
	}
	if _, seen := n.transits.get(id, now); seen {
		n.mu.Unlock()
		return
	}
	source, wait := n.allowPut(p, put.Origin, now)
	if wait > 0 {
		n.mu.Unlock()
		p.post("error", id, errorBody{Code: codeRate, Text: "too many messages", RetryAfter: int(wait/time.Second) + 1})
		return
	}
	passing := &transit{from: p}
	n.transits.put(id, passing, now.Add(n.timing.remember))
	n.mu.Unlock()
	if put.Mailbox == n.id {
		n.answerPut(p, id, put, body.Ciphertext, source)
		return
	}
	if body.Hops--; body.Hops == 0 {
		p.refuse(id, codeNoRoute, "too many steps")
		return
	}
	n.work(func() {
		next := n.wayTo(n.ctx, put.Mailbox, p)
		if next == nil {
			p.refuse(id, codeNoRoute, "no way to the mailbox")
			return
		}
		n.mu.Lock()
		passing.to = next
		n.mu.Unlock()
		n.counters.add("mail.passed", 1)
		next.post("put", id, body)
	})
}

// allowPut applies the limits. New servers that come through one neighbour
// share the limit of that neighbour, or making new keys would get round it.
// The returned source is whom the message counts to in the mailbox.
func (n *Node) allowPut(p *peer, origin network.ID, now time.Time) (source network.ID, wait time.Duration) {
	source, perMinute := p.id, n.limits.putsPerMinute
	if n.known.trusted(origin, now) {
		source, perMinute = origin, n.limits.putsPerMinuteTrusted
	}
	limiter, ok := n.sources.get(source, now)
	if !ok || limiter.Burst() != int(perMinute) {
		limiter = rate.NewLimiter(rate.Limit(perMinute/60), int(perMinute))
	}
	n.sources.put(source, limiter, now.Add(time.Hour))
	raiseLimit(p.puts, n.limits.neighbourPutsPerMinuteTrusted, n.known.trusted(p.id, now))
	if !p.puts.AllowN(now, 1) || !limiter.AllowN(now, 1) {
		return source, time.Duration(60 / perMinute * float64(time.Second))
	}
	return source, 0
}

func raiseLimit(limiter *rate.Limiter, perMinute float64, trusted bool) {
	if trusted && limiter.Limit() != rate.Limit(perMinute/60) {
		limiter.SetLimit(rate.Limit(perMinute / 60))
		limiter.SetBurst(int(perMinute))
	}
}

func (n *Node) answerPut(p *peer, id wire.RequestID, put network.Put, ciphertext []byte, source network.ID) {
	code, err := n.keepMail(put, ciphertext, source)
	if err != nil {
		log.Printf("network: cannot store a message: %v", err)
		p.refuse(id, wire.CodeUnavailable, "the message was not stored")
		return
	}
	now := time.Now()
	reply, err := network.SignReply(n.key, network.Reply{Msg: put.Msg, Code: code, Time: now.UnixMilli()}, now)
	if err != nil {
		return
	}
	p.post("stored", id, storedBody{Reply: reply})
}

// passBack returns an answer to where the message came from. It reports false
// when the answer belongs to no message that passes.
func (n *Node) passBack(p *peer, frame wire.Frame) bool {
	id, now := frame.Request(), time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	passing, ok := n.transits.get(id, now)
	if !ok || passing.to != p {
		return false
	}
	passing.to = nil // one answer is enough
	passing.from.post(frame.Type, id, frame.Body)
	return true
}

// wayTo returns the connection to send a message for the mailbox to: the
// mailbox itself when it can be reached, or the neighbour that leads to it.
func (n *Node) wayTo(ctx context.Context, mailbox network.ID, except *peer) *peer {
	now := time.Now()
	n.mu.Lock()
	p := n.peers[mailbox]
	var relay network.Relay
	if s := n.known.servers[mailbox]; s != nil && len(s.Addrs) > 0 {
		if _, failed := n.unreachable.get(mailbox, now); !failed {
			relay = network.Relay{Addr: s.Addrs[rand.N(len(s.Addrs))].String(), ID: mailbox}
		}
	}
	n.mu.Unlock()
	if p == nil && relay.Addr != "" {
		p = n.visit(ctx, relay)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if p == nil {
		if via, ok := n.routes.get(mailbox, now); ok {
			p = n.peers[via]
		}
	}
	if p == nil || except != nil && p.id == except.id {
		return nil
	}
	p.used, p.carried = now, true
	return p
}

// visit connects to a server only to hand messages over. It is no neighbour,
// or every delivery would add one to both servers.
func (n *Node) visit(ctx context.Context, relay network.Relay) *peer {
	n.mu.Lock()
	if going := n.visits[relay.ID]; going != nil {
		n.mu.Unlock()
		select {
		case <-going:
		case <-ctx.Done():
		}
		return n.peer(relay.ID)
	}
	arrived := make(chan struct{})
	n.visits[relay.ID] = arrived
	n.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, n.timing.visit)
	defer cancel()
	p, err := n.open(ctx, relay, false, true)
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.visits, relay.ID)
	close(arrived)
	if err != nil {
		if p = n.peers[relay.ID]; p == nil {
			n.unreachable.put(relay.ID, struct{}{}, time.Now().Add(n.timing.unreachable))
		}
	}
	return p
}

// runQueue sends the messages of our users until the node closes.
func (n *Node) runQueue() {
	for {
		now := time.Now()
		n.mu.Lock()
		room := maxSending - len(n.sending)
		busy := len(n.sending)
		n.mu.Unlock()
		// Those on the way are still due, so ask for as many more.
		messages, next, err := n.store.due(now, maxSending+busy)
		if err != nil {
			log.Printf("network: cannot read the queue: %v", err)
			next = now.Add(n.timing.resend[0])
		}
		for _, m := range messages {
			n.mu.Lock()
			start := room > 0 && !n.sending[m.seq]
			if start {
				n.sending[m.seq] = true
				room--
			}
			n.mu.Unlock()
			if start {
				n.work(func() {
					n.send(m)
					n.mu.Lock()
					delete(n.sending, m.seq)
					n.mu.Unlock()
					n.wakeQueue()
				})
			}
		}
		timer := time.NewTimer(max(time.Until(next), time.Millisecond))
		select {
		case <-timer.C:
		case <-n.queueWoken:
		case <-n.ctx.Done():
			timer.Stop()
			return
		}
		timer.Stop()
	}
}

func (n *Node) wakeQueue() {
	select {
	case n.queueWoken <- struct{}{}:
	default:
	}
}

// send makes one attempt to deliver a message to all mailboxes of its
// recipient, and plans the next one when some of them did not confirm it.
func (n *Node) send(m outgoing) {
	before, done := m.state, false
	wait := time.Duration(0)
	if time.Now().UnixMilli() >= m.expires {
		done = true
		if m.state == wire.StateQueued {
			m.state = wire.StateFailed
		}
	} else {
		done, wait = n.sendCopies(&m)
		if n.ctx.Err() != nil && !done {
			return // the server stops: this was no attempt
		}
	}
	now := time.Now()
	pause := n.timing.resend[min(m.attempts, len(n.timing.resend)-1)]
	next := now.Add(max(wait, pause+rand.N(pause/5+1)))
	if expires := time.UnixMilli(m.expires); next.After(expires) {
		next = expires
	}
	m.attempts++
	if err := n.store.attempted(m, done, next, now); err != nil {
		log.Printf("network: cannot save the state of a message: %v", err)
		n.sleep(n.timing.resend[0]) // the message stays due
		return
	}
	if m.state != before {
		n.counters.add("mail.sender_told_"+string(m.state), 1)
		n.notify(m.sender, wire.Status{Msg: m.msg, State: m.state})
	}
}

// sendCopies reports whether nothing is left to do, and how long the other
// side asked to wait.
func (n *Node) sendCopies(m *outgoing) (done bool, wait time.Duration) {
	for _, fresh := range []bool{false, true} {
		found, err := n.Resolve(n.ctx, m.to, fresh)
		if err != nil {
			if errors.Is(err, ErrNotFound) && !fresh {
				continue
			}
			return false, 0
		}
		var left []network.ID
		for _, mailbox := range found.User.Mailbox {
			if !slices.Contains(m.stored, mailbox) {
				left = append(left, mailbox)
			}
		}
		results := make([]putResult, len(left))
		var copies sync.WaitGroup
		for i, mailbox := range left {
			copies.Go(func() {
				start := time.Now()
				results[i] = n.put(mailbox, *m)
				n.counters.add("delivery."+results[i].code, 1)
				n.counters.add("delivery.ms", time.Since(start).Milliseconds())
			})
		}
		copies.Wait()
		lost, refused := false, 0
		for i, result := range results {
			switch result.code {
			case string(network.ReplyStored):
				m.stored, m.state = append(m.stored, left[i]), wire.StateStored
			case string(network.ReplyInvalid):
				refused++
			case string(network.ReplyNotHere), codeNoRoute:
				lost = true
			}
			wait = max(wait, result.wait)
		}
		if refused > 0 && refused == len(found.User.Mailbox) {
			m.state = wire.StateFailed
			return true, 0
		}
		if refused == 0 && len(m.stored) > 0 && !slices.ContainsFunc(found.User.Mailbox, func(id network.ID) bool { return !slices.Contains(m.stored, id) }) {
			return true, 0
		}
		if !lost {
			return false, wait
		}
		// The recipient may have moved, or the way there has changed.
		n.mu.Lock()
		n.addresses.delete(m.to)
		n.mu.Unlock()
	}
	return false, wait
}

type putResult struct {
	code string
	wait time.Duration
}

// put hands one copy over and returns the answer. Only an answer with the
// mailbox's signature is final: a server on the way could make it up.
func (n *Node) put(mailbox network.ID, m outgoing) putResult {
	noRoute := putResult{code: codeNoRoute}
	record := network.Put{Mailbox: mailbox, To: m.to, Expires: m.expires}
	if mailbox == n.id {
		record.Origin, record.Msg = n.id, m.msg
		code, err := n.keepMail(record, m.ciphertext, n.id)
		if err != nil {
			log.Printf("network: cannot store a message: %v", err)
			return putResult{code: wire.CodeUnavailable}
		}
		return putResult{code: string(code)}
	}
	ctx, cancel := context.WithTimeout(n.ctx, n.timing.put)
	defer cancel()
	signed, err := network.SignPut(n.key, record, m.ciphertext, time.Now())
	if err != nil {
		return noRoute
	}
	p := n.wayTo(ctx, mailbox, nil)
	if p == nil {
		return noRoute
	}
	answer, err := call[storedBody](ctx, n, p, "put", putBody{Req: signed, Ciphertext: m.ciphertext, Hops: putHops}, "stored")
	var refused *refusal
	if errors.As(err, &refused) && refused.Code == codeRate {
		return putResult{codeRate, min(time.Duration(refused.RetryAfter)*time.Second, time.Hour)}
	}
	if err != nil {
		return noRoute
	}
	reply, err := network.OpenReply(answer.Reply, mailbox, m.msg, time.Now())
	if err != nil {
		return noRoute
	}
	return putResult{code: string(reply.Code)}
}
