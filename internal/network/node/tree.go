package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	// MaxRoots is how many trees there may be.
	MaxRoots = 3
	// maxPath is how many servers a way to the root may have. A search in a
	// tree goes as far.
	maxPath = 16
	// muchLighter is how much a new way must save to leave a working parent.
	muchLighter = 2

	pingsPerMedian = 10
	mediansToAgree = 3

	treeMessagesPerMinute = 360 // three trees, a tree_hello and a tree_lost a second
)

type treeHelloBody struct {
	Root network.Signed `json:"root"`
	Cost int            `json:"cost"`
	// Path goes from the root to the server that sends it. The one before the
	// last is its parent.
	Path []network.ID `json:"path"`
}

type treeLostBody struct {
	Root network.ID `json:"root"`
}

// offer is the way to a root that a neighbour has announced.
type offer struct {
	number int64
	hello  treeHelloBody
}

// tree is this server's place in the tree of one root. A search sent along a
// tree reaches every server once.
//
// Loops cannot appear while servers announce at different moments because a
// parent must be closer to the root than this server has ever been with the
// same record of the root, and none of its descendants is. Babel (RFC 8966)
// has the same rule.
type tree struct {
	root   network.ID
	offers map[*peer]offer

	// hello is what we announce. Its path is empty while there is no way.
	hello  treeHelloBody
	parent *peer
	// number is of the newest root record we have used, renewed is when it came.
	number  int64
	renewed time.Time
	// lowest is the lowest cost we have had with that record.
	lowest int
	// waitUntil gives those who are below us time to learn of a lost parent.
	waitUntil time.Time

	surveyed int64 // when the root issued its last survey
	clients  clientCursor

	changed bool // the neighbours have not been told yet
	sent    time.Time
}

func newTrees(roots []network.ID) ([]*tree, error) {
	if len(roots) > MaxRoots {
		return nil, fmt.Errorf("the network can have at most %d roots", MaxRoots)
	}
	var trees []*tree
	for i, root := range roots {
		if root.IsZero() || slices.Contains(roots[:i], root) {
			return nil, errors.New("an empty or repeated root")
		}
		trees = append(trees, &tree{root: root, offers: map[*peer]offer{}, lowest: math.MaxInt})
	}
	return trees, nil
}

func (n *Node) tree(root network.ID) *tree {
	for _, t := range n.trees {
		if t.root == root {
			return t
		}
	}
	return nil
}

// links returns the neighbours in the tree: the parent and the children.
func (t *tree) links(self network.ID, except *peer) []*peer {
	if len(t.hello.Path) == 0 {
		return nil
	}
	var links []*peer
	for p, o := range t.offers {
		path := o.hello.Path
		child := len(path) > 1 && path[len(path)-2] == self
		if p != except && (child || p == t.parent) {
			links = append(links, p)
		}
	}
	return links
}

// cost returns the cost of the way through the neighbour. It reports false for
// a way that must not be used at all.
func (t *tree) cost(self network.ID, p *peer) (int, bool) {
	o, ok := t.offers[p]
	if !ok || p.weight.value == 0 || o.number < t.number || len(o.hello.Path) >= maxPath || slices.Contains(o.hello.Path, self) {
		return 0, false
	}
	return o.hello.Cost + p.weight.value, true
}

// safe reports whether the neighbour cannot be our descendant.
func (t *tree) safe(p *peer) bool {
	o := t.offers[p]
	return o.number > t.number || o.hello.Cost < t.lowest
}

// best returns the safe neighbour with the lightest way.
func (t *tree) best(self network.ID, safe func(*peer) bool) (best *peer, least int) {
	for p := range t.offers {
		cost, ok := t.cost(self, p)
		if !ok || !safe(p) {
			continue
		}
		if best != nil {
			hops, bestHops := len(t.offers[p].hello.Path), len(t.offers[best].hello.Path)
			if cost > least || cost == least && (hops > bestHops || hops == bestHops && slices.Compare(p.id[:], best.id[:]) > 0) {
				continue
			}
		}
		best, least = p, cost
	}
	return best, least
}

// updateTrees does everything that is due and returns when to call it again.
// It alone changes our place in the trees, so the order of events does not
// matter: they only change offers and weights. The caller holds the lock.
func (n *Node) updateTrees(now time.Time) time.Time {
	next := now.Add(time.Hour)
	soon := func(at time.Time) {
		if at.Before(next) {
			next = at
		}
	}
	for _, t := range n.trees {
		if t.root == n.id {
			if now.Sub(t.renewed) >= n.timing.treeRenew {
				n.renewRoot(t, now)
			}
			soon(t.renewed.Add(n.timing.treeRenew))
		} else {
			n.chooseParent(t, now)
			if len(t.hello.Path) > 0 {
				soon(t.renewed.Add(n.timing.treeStale))
			} else if !t.waitUntil.IsZero() {
				soon(t.waitUntil)
			}
		}
		if !t.changed {
			continue
		}
		if at := t.sent.Add(n.timing.treeGap); now.Before(at) {
			soon(at)
			continue
		}
		t.changed, t.sent = false, now
		for _, p := range n.neighbours(nil) {
			p.post("tree_hello", wire.NewRequestID(), t.hello)
		}
	}
	return next
}

func (n *Node) renewRoot(t *tree, now time.Time) {
	t.number, t.renewed = max(t.number+1, now.UnixMilli()), now
	record, err := network.SignRoot(n.key, network.Root{Number: t.number, Issued: now.UnixMilli()}, now)
	if err != nil {
		return // only a wrong key could cause it, and New has checked that
	}
	t.hello = treeHelloBody{Root: record, Path: []network.ID{n.id}}
	t.changed = true
}

func (n *Node) chooseParent(t *tree, now time.Time) {
	before := t.parent
	defer func() {
		if t.parent != before {
			n.counters.add("trees.parent_changed", 1)
		}
	}()
	if len(t.hello.Path) > 0 && now.Sub(t.renewed) >= n.timing.treeStale {
		t.number++ // the root is gone: whoever still repeats this record is wrong
	}
	safe := t.safe
	if n.anyParent {
		safe = func(p *peer) bool { return true }
	}
	current, keeps := t.cost(n.id, t.parent)
	best, least := t.best(n.id, safe)
	switch {
	case keeps && (best == nil || least > current-muchLighter):
		t.use(n.id, t.parent, current, now)
		return
	case best != nil:
		t.use(n.id, best, least, now)
		return
	case len(t.hello.Path) > 0:
		t.parent, t.hello, t.changed = nil, treeHelloBody{}, false
		t.waitUntil = now.Add(n.timing.treeWait)
		for _, p := range n.neighbours(nil) {
			p.post("tree_lost", wire.NewRequestID(), treeLostBody{Root: t.root})
		}
		return
	case t.waitUntil.IsZero() || now.Before(t.waitUntil):
		return
	}
	// Everybody below us has heard by now, so any way that is left is good.
	t.lowest, t.waitUntil = math.MaxInt, time.Time{}
	if best, least = t.best(n.id, t.safe); best != nil {
		t.use(n.id, best, least, now)
	}
}

// use makes the neighbour the parent, or takes over what the parent changed.
func (t *tree) use(self network.ID, p *peer, cost int, now time.Time) {
	o := t.offers[p]
	path := append(slices.Clone(o.hello.Path), self)
	if o.number > t.number {
		t.number, t.renewed, t.lowest = o.number, now, cost
		t.changed = true
	}
	if t.hello.Cost != cost || !slices.Equal(t.hello.Path, path) {
		t.changed = true
	}
	t.lowest = min(t.lowest, cost)
	t.parent, t.waitUntil = p, time.Time{}
	t.hello = treeHelloBody{Root: o.hello.Root, Cost: cost, Path: path}
}

// joinTrees tells a new neighbour our place in the trees.
func (n *Node) joinTrees(p *peer) {
	if !p.neighbour {
		return
	}
	for _, t := range n.trees {
		if len(t.hello.Path) > 0 {
			p.post("tree_hello", wire.NewRequestID(), t.hello)
		}
	}
}

func (n *Node) leaveTrees(p *peer) {
	for _, t := range n.trees {
		delete(t.offers, p)
	}
	n.wakeTrees()
}

func (n *Node) wakeTrees() {
	select {
	case n.treesWoken <- struct{}{}:
	default:
	}
}

// runTrees keeps our place in the trees until the node closes.
func (n *Node) runTrees() {
	for {
		n.mu.Lock()
		next := n.updateTrees(time.Now())
		n.mu.Unlock()
		timer := time.NewTimer(time.Until(next))
		select {
		case <-timer.C:
		case <-n.treesWoken:
		case <-n.ctx.Done():
			timer.Stop()
			return
		}
		timer.Stop()
	}
}

func (n *Node) handleTreeHello(p *peer, frame wire.Frame, now time.Time) {
	var hello treeHelloBody
	if !n.allowTreeMessage(p, now) {
		return
	}
	if err := json.Unmarshal(frame.Body, &hello); err != nil {
		p.refuse(frame.Request(), codeRefused, "wrong tree_hello")
		return
	}
	root, err := network.OpenRoot(hello.Root, now)
	if errors.Is(err, network.ErrSignature) || errors.Is(err, network.ErrInvalid) {
		n.punish(p, err)
		return
	}
	if err != nil {
		return
	}
	if !validPath(hello, root.ID, p.id) {
		p.refuse(frame.Request(), codeRefused, "wrong path")
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	// The other server may have a longer list of roots, so an unknown one is
	// no offence.
	if t := n.tree(root.ID); t != nil && n.peers[p.id] == p {
		t.offers[p] = offer{number: root.Number, hello: hello}
		n.wakeTrees()
	}
}

// validPath checks what can be checked about a way. A server can still claim
// to be closer to the root than it is.
func validPath(hello treeHelloBody, root, sender network.ID) bool {
	path := hello.Path
	if len(path) == 0 || len(path) > maxPath || path[0] != root || path[len(path)-1] != sender {
		return false
	}
	for i, id := range path {
		if id.IsZero() || slices.Contains(path[:i], id) {
			return false
		}
	}
	hops := len(path) - 1
	return hello.Cost >= hops && hello.Cost <= hops*heaviest
}

func (n *Node) handleTreeLost(p *peer, frame wire.Frame, now time.Time) {
	var lost treeLostBody
	if !n.allowTreeMessage(p, now) || json.Unmarshal(frame.Body, &lost) != nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if t := n.tree(lost.Root); t != nil {
		delete(t.offers, p)
		n.wakeTrees()
	}
}

func (n *Node) allowTreeMessage(p *peer, now time.Time) bool {
	if !p.neighbour {
		return false
	}
	if !p.trees.AllowN(now, 1) {
		p.cancel(errors.New("it announces its place in the trees too often"))
		return false
	}
	return true
}

// heaviest is the weight of the slowest connection.
const heaviest = 5

func weightOf(ping time.Duration) int {
	switch {
	case ping <= 50*time.Millisecond:
		return 1
	case ping <= 150*time.Millisecond:
		return 2
	case ping <= 300*time.Millisecond:
		return 3
	}
	return heaviest
}

// weight turns pings into the weight of a connection. Pings vary all the time,
// and a tree that followed them would never settle.
type weight struct {
	value     int // zero until the first ping
	pings     []time.Duration
	candidate int
	times     int // medians in a row that gave the candidate
}

// add reports whether the weight has changed.
func (w *weight) add(ping time.Duration) bool {
	if w.value == 0 {
		w.value = weightOf(ping)
		return true
	}
	w.pings = append(w.pings, ping)
	if len(w.pings) < pingsPerMedian {
		return false
	}
	slices.Sort(w.pings)
	measured := weightOf(w.pings[len(w.pings)/2])
	w.pings = w.pings[:0]
	if measured != w.candidate {
		w.candidate, w.times = measured, 0
	}
	if w.times++; measured == w.value || w.times < mediansToAgree {
		return false
	}
	w.value = measured
	return true
}

// ping measures the connection.
func (n *Node) ping(p *peer) error {
	ctx, cancel := context.WithTimeout(p.ctx, n.timing.pingTimeout)
	defer cancel()
	start := time.Now()
	if err := p.conn.Ping(ctx); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	p.lastPing = time.Since(start)
	if p.weight.add(p.lastPing) {
		n.wakeTrees()
	}
	return nil
}

func (n *Node) treeStatus() string {
	text := ""
	for _, t := range n.trees {
		place := "no way to the root"
		if t.root == n.id {
			place = "this server is the root"
		} else if len(t.hello.Path) > 0 {
			place = fmt.Sprintf("parent %s, cost %d, %d steps to the root", t.parent.id, t.hello.Cost, len(t.hello.Path)-1)
		}
		children := len(t.links(n.id, t.parent))
		text += fmt.Sprintf("tree %s: %s, children: %d\n", t.root, place, children)
	}
	return text
}
