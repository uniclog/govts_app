package node

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	// circleHops is how far a search that goes to all neighbours reaches. Five
	// steps would do, but a request may come first by a long way that happens
	// to be faster, and the copy that came by a short one is then dropped.
	// More steps cost little: every server passes a request on only once.
	circleHops = 16

	maxAddresses = 100_000
	maxRoutes    = 10_000
	maxMissing   = 10_000
	maxFinds     = 50_000

	minAddressTTL = 5 * time.Minute
	maxAddressTTL = 24 * time.Hour

	// treesToTry is how many trees a search uses before the circle.
	treesToTry = 2

	// maxFoundBytes bounds the server records in an answer, so that one about
	// a user with many servers still fits in a frame.
	maxFoundBytes = wire.MaxFrame / 2
)

var (
	// ErrNotFound means nobody in the network answered for the user.
	ErrNotFound = errors.New("the user was not found")
	// ErrOffline means there is nobody to ask.
	ErrOffline = errors.New("no connection to the network")
)

type findBody struct {
	Key network.ID `json:"key"`
	// Tree is the root of the tree to go along. Without it the request goes to
	// all neighbours.
	Tree  network.ID `json:"tree,omitzero"`
	Hops  int        `json:"hops"`
	Fresh bool       `json:"fresh,omitempty"`
}

type foundBody struct {
	User network.Signed `json:"user"`
	// Servers are records of the user's servers, so that their addresses are
	// known at once. Some may be missing.
	Servers []network.Signed `json:"servers"`
	By      network.ID       `json:"by"`
}

// Found is where a user can be reached.
type Found struct {
	User   network.User
	Signed network.Signed
	// Servers are the records known for the user's servers.
	Servers []network.Server
	records []network.Signed // of the same servers
}

// address is what the table keeps about a user.
type address struct {
	Found
	answer foundBody
}

// find is a request that passes through this server, or its own search.
type find struct {
	key    network.ID
	from   *peer   // nil for our own search
	search *search // nil for someone else's
	// answered has the newest record version passed on for each server that
	// answered. One answer from each is enough to learn the way to it.
	answered map[network.ID]int64
}

type findExpiry struct {
	id    wire.RequestID
	until time.Time
}

// search is shared by everybody who looks for the same user at once.
type search struct {
	fresh  bool
	first  chan struct{} // closed by the first answer
	best   *Found
	done   chan struct{}
	result *Found
	err    error // when there is no result
}

// Resolve finds a user. With fresh it asks the network even when the answer is
// known, because that answer turned out to be out of date.
//
// A fresh search goes on even when this server serves the user itself: the
// user's other mailbox may be reachable only by a route that the search finds.
func (n *Node) Resolve(ctx context.Context, key network.ID, fresh bool) (Found, error) {
	if body, ok := n.localAnswer(key); ok {
		if local, err := n.checkFound(key, body); err == nil {
			if !fresh {
				return local, nil
			}
			found, err := n.resolve(ctx, key, true)
			if err != nil || found.User.Version < local.User.Version {
				return local, nil
			}
			return found, nil
		}
	}
	return n.resolve(ctx, key, fresh)
}

func (n *Node) resolve(ctx context.Context, key network.ID, fresh bool) (Found, error) {
	now := time.Now()
	n.mu.Lock()
	if !fresh {
		if known, ok := n.addresses.get(key, now); ok {
			n.mu.Unlock()
			return known.Found, nil
		}
		if _, missing := n.missing.get(key, now); missing {
			n.mu.Unlock()
			return Found{}, ErrNotFound
		}
	}
	s := n.searches[key]
	if s == nil || fresh && !s.fresh {
		if n.closed || len(n.neighbours(nil)) == 0 {
			n.mu.Unlock()
			return Found{}, ErrOffline
		}
		s = &search{fresh: fresh, first: make(chan struct{}), done: make(chan struct{})}
		n.searches[key] = s
		n.workers.Go(func() { n.search(key, s) })
	}
	n.mu.Unlock()
	select {
	case <-ctx.Done():
		return Found{}, ctx.Err()
	case <-s.done:
		if s.result == nil {
			return Found{}, s.err
		}
		return *s.result, nil
	}
}

// search asks along the trees and then in a circle until somebody answers. The
// trees come first because they cost far less. A late answer to an earlier
// attempt counts as well.
func (n *Node) search(key network.ID, s *search) {
	n.mu.Lock()
	var trees []*tree
	for _, t := range n.trees {
		if len(trees) < treesToTry && len(t.links(n.id, nil)) > 0 {
			trees = append(trees, t)
		}
	}
	n.mu.Unlock()
	asked, answered := false, false
	for _, t := range append(trees, nil) {
		body, wait := findBody{Key: key, Hops: circleHops, Fresh: s.fresh}, n.timing.search
		if t != nil {
			body.Tree, body.Hops, wait = t.root, maxPath, n.timing.treeSearch
		}
		if !n.ask(s, body) {
			continue
		}
		asked = true
		if t == nil {
			n.counters.add("search.circles", 1)
		} else {
			n.counters.add("search.trees", 1)
		}
		if answered = n.waitAnswer(s, wait); answered || n.ctx.Err() != nil {
			break
		}
	}
	if answered {
		// Someone may keep an old record, so the first answer is not always
		// the right one.
		n.sleep(n.timing.settle)
	}
	n.mu.Lock()
	s.result, s.err = s.best, ErrNotFound
	if s.result == nil {
		n.counters.add("search.failed", 1)
	} else {
		n.counters.add("search.found", 1)
	}
	if !asked {
		s.err = ErrOffline
	}
	if n.searches[key] == s {
		delete(n.searches, key)
	}
	if s.result == nil && asked && n.ctx.Err() == nil {
		n.missing.put(key, struct{}{}, time.Now().Add(n.timing.missing))
	}
	n.mu.Unlock()
	close(s.done)
}

// ask sends a search of our own and reports whether there was anybody to ask.
func (n *Node) ask(s *search, body findBody) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	targets := n.targets(body, nil)
	id := wire.NewRequestID()
	if len(targets) == 0 || !n.rememberFind(id, &find{key: body.Key, search: s, answered: map[network.ID]int64{}}, time.Now()) {
		return false
	}
	for _, p := range targets {
		p.post("find", id, body)
	}
	return true
}

func (n *Node) waitAnswer(s *search, wait time.Duration) bool {
	select {
	case <-s.first:
		return true
	case <-time.After(wait):
	case <-n.ctx.Done():
	}
	return false
}

// targets returns whom to pass a search to.
func (n *Node) targets(body findBody, except *peer) []*peer {
	if body.Tree.IsZero() {
		return n.neighbours(except)
	}
	if t := n.tree(body.Tree); t != nil {
		return t.links(n.id, except)
	}
	return nil
}

func (n *Node) sleep(d time.Duration) {
	select {
	case <-time.After(d):
	case <-n.ctx.Done():
	}
}

// localAnswer answers for a user of this server.
func (n *Node) localAnswer(key network.ID) (foundBody, bool) {
	if n.local == nil {
		return foundBody{}, false
	}
	signed, ok := n.local(key)
	if !ok {
		return foundBody{}, false
	}
	now := time.Now()
	user, err := network.OpenUser(signed, now)
	if err != nil || user.Key != key || !serves(user, n.id) {
		return foundBody{}, false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	answer := foundBody{User: signed, By: n.id, Servers: []network.Signed{n.ownSigned}}
	size := len(n.ownSigned.Body)
	for _, id := range serversOf(user) {
		if id == n.id {
			continue
		}
		if record, ok := n.known.record(id, now); ok && size+len(record.Body) <= maxFoundBytes {
			answer.Servers = append(answer.Servers, record)
			size += len(record.Body)
		}
	}
	return answer, true
}

func serversOf(user network.User) []network.ID {
	ids := slices.Clone(user.Discovery)
	for _, id := range user.Mailbox {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func serves(user network.User, id network.ID) bool {
	return slices.Contains(user.Discovery, id) || slices.Contains(user.Mailbox, id)
}

// neighbours returns the servers a search goes to.
func (n *Node) neighbours(except *peer) []*peer {
	var result []*peer
	for _, p := range n.peers {
		if p.neighbour && p != except {
			result = append(result, p)
		}
	}
	return result
}

// rememberFind keeps a request for as long as it may come back. An ID is never
// dropped early to make room: its repetition would then pass as a new request.
func (n *Node) rememberFind(id wire.RequestID, f *find, now time.Time) bool {
	n.forgetFinds(now)
	if n.finds[id] != nil || len(n.finds) >= maxFinds {
		return false
	}
	n.finds[id] = f
	n.findQueue = append(n.findQueue, findExpiry{id, now.Add(n.timing.remember)})
	return true
}

func (n *Node) forgetFinds(now time.Time) {
	// All live equally long, so the oldest are at the front.
	expired := 0
	for expired < len(n.findQueue) && !now.Before(n.findQueue[expired].until) {
		delete(n.finds, n.findQueue[expired].id)
		expired++
	}
	if expired > 0 {
		n.findQueue = slices.Delete(n.findQueue, 0, expired)
	}
}

func (n *Node) handleFind(p *peer, frame wire.Frame) {
	id, now := frame.Request(), time.Now()
	var body findBody
	if json.Unmarshal(frame.Body, &body) != nil || body.Key.IsZero() || body.Hops < 1 || body.Hops > maxPath || body.Tree.IsZero() && body.Hops > circleHops {
		p.refuse(id, codeRefused, "wrong find")
		return
	}
	if !p.neighbour {
		p.refuse(id, codeRefused, "you are not a neighbour")
		return
	}
	n.mu.Lock()
	if n.finds[id] != nil {
		n.mu.Unlock()
		return // it came by two ways, as it should
	}
	limiter, trusted := p.finds, n.limits.findsPerMinuteTrusted
	if !body.Tree.IsZero() {
		limiter, trusted = p.treeFinds, n.limits.treeFindsPerMinuteTrusted
	}
	raiseLimit(limiter, trusted, n.known.trusted(p.id, now))
	if !limiter.AllowN(now, 1) {
		n.mu.Unlock()
		p.refuse(id, codeRate, "too many searches")
		return
	}
	remembered := n.rememberFind(id, &find{key: body.Key, from: p, answered: map[network.ID]int64{}}, now)
	n.mu.Unlock()
	if !remembered {
		return
	}
	if answer, ok := n.localAnswer(body.Key); ok {
		p.post("found", id, answer)
		if !body.Fresh {
			return
		}
		// The other servers of the user answer too, and the routes to them
		// become known.
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if !body.Fresh {
		if known, ok := n.addresses.get(body.Key, now); ok && n.canReach(known, p, now) {
			p.post("found", id, known.answer)
			return
		}
	}
	if body.Hops > 1 {
		body.Hops--
		for _, next := range n.targets(body, p) {
			next.post("find", id, body)
		}
	}
}

// canReach reports whether an answer from the table leads anywhere: the server
// that gave it has an address, or we still have a way to it that is not back
// through the one who asks.
func (n *Node) canReach(known address, asking *peer, now time.Time) bool {
	for _, server := range known.Servers {
		if server.ID == known.answer.By && server.Reachable() {
			return true
		}
	}
	via, ok := n.routes.get(known.answer.By, now)
	return ok && via != asking.id && n.peers[via] != nil
}

func (n *Node) handleFound(p *peer, frame wire.Frame) {
	id := frame.Request()
	n.mu.Lock()
	f := n.finds[id]
	n.mu.Unlock()
	if f == nil || f.from == p {
		return // too late, or an answer to its own question
	}
	var body foundBody
	if err := json.Unmarshal(frame.Body, &body); err != nil {
		p.cancel(err)
		return
	}
	found, err := n.checkFound(f.key, body)
	if err != nil {
		if errors.Is(err, network.ErrSignature) || errors.Is(err, network.ErrInvalid) {
			n.punish(p, err)
		}
		return
	}
	now := time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	if version, answered := f.answered[body.By]; answered && version >= found.User.Version {
		return
	}
	if old, ok := n.addresses.get(f.key, now); ok && old.User.Version > found.User.Version {
		return // someone keeps an outdated record
	}
	f.answered[body.By] = found.User.Version
	until := now.Add(addressTTL(found.User, now))
	n.addresses.put(f.key, address{Found: found, answer: body}, until)
	n.routes.put(body.By, p.id, until)
	n.missing.delete(f.key)
	for i, server := range found.Servers {
		n.known.learn(server, found.records[i], now) // a message may follow
	}
	if f.from != nil {
		f.from.post("found", id, body)
		return
	}
	if f.search.best == nil {
		f.search.best = &found
		close(f.search.first)
	} else if found.User.Version > f.search.best.User.Version {
		f.search.best = &found
	}
}

// checkFound checks every signature in an answer. The user's record names the
// servers, so an answer in the name of any other server is refused.
func (n *Node) checkFound(key network.ID, body foundBody) (Found, error) {
	now := time.Now()
	user, err := network.OpenUser(body.User, now)
	if err != nil {
		return Found{}, err
	}
	if user.Key != key || !serves(user, body.By) || len(body.Servers) > len(serversOf(user)) {
		return Found{}, network.ErrInvalid
	}
	found := Found{User: user, Signed: body.User}
	for _, signed := range body.Servers {
		server, err := network.OpenServer(signed, now)
		if errors.Is(err, network.ErrExpired) || errors.Is(err, network.ErrFuture) {
			continue
		}
		if err != nil {
			return Found{}, err
		}
		if !serves(user, server.ID) {
			return Found{}, network.ErrInvalid
		}
		found.Servers, found.records = append(found.Servers, server), append(found.records, signed)
	}
	return found, nil
}

// addressTTL is a quarter of the time the user's servers have been the same:
// whoever moved yesterday may move again soon.
func addressTTL(user network.User, now time.Time) time.Duration {
	ttl := now.Sub(time.UnixMilli(user.Since)) / 4
	ttl = max(minAddressTTL, min(ttl, maxAddressTTL))
	return min(ttl, time.UnixMilli(user.Expires).Sub(now))
}
