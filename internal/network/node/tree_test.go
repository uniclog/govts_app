package node

import (
	"container/heap"
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// model runs the tree code of many servers in virtual time: hours pass in
// seconds, and the same seed gives the same events.
type model struct {
	t      *testing.T
	random *rand.Rand
	start  time.Time
	now    time.Time
	events events
	order  int
	nodes  []*modelNode
	byID   map[network.ID]*modelNode
	links  []*modelLink
	loops  int
}

type modelNode struct {
	*Node
	wake    time.Time // the next planned update
	stopped bool
	silent  bool // connected, but does nothing
}

type modelLink struct {
	ends  [2]*modelNode
	peers [2]*peer // peers[0] is what ends[0] sees; nil while disconnected
	delay time.Duration
}

// noLink is a connection of which only the closing matters.
func noLink() link { return &memoryLink{closed: make(chan struct{}), once: &sync.Once{}} }

type event struct {
	at    time.Time
	order int
	run   func()
}

type events []event

func (e events) Len() int { return len(e) }
func (e events) Less(i, j int) bool {
	return e[i].at.Before(e[j].at) || e[i].at.Equal(e[j].at) && e[i].order < e[j].order
}
func (e events) Swap(i, j int) { e[i], e[j] = e[j], e[i] }
func (e *events) Push(x any)   { *e = append(*e, x.(event)) }
func (e *events) Pop() any {
	last := (*e)[len(*e)-1]
	*e = (*e)[:len(*e)-1]
	return last
}

// newModel makes servers of which the first ones are the roots.
func newModel(t *testing.T, count, roots int) *model {
	t.Helper()
	m := &model{t: t, random: rand.New(rand.NewPCG(3, 4)), now: time.Now(), byID: map[network.ID]*modelNode{}}
	m.start = m.now
	ids := rootIDs(roots)
	for i := range count {
		n := newNode(t, byte(i+1))
		n.timing = defaultTiming
		n.trees, _ = newTrees(ids)
		node := &modelNode{Node: n}
		m.nodes = append(m.nodes, node)
		m.byID[n.id] = node
	}
	return m
}

func rootIDs(count int) []network.ID {
	ids := make([]network.ID, count)
	for i := range ids {
		ids[i] = network.PublicID(key(byte(i + 1)))
	}
	return ids
}

func (m *model) after(d time.Duration, run func()) {
	m.order++
	heap.Push(&m.events, event{m.now.Add(d), m.order, run})
}

func (m *model) run(d time.Duration) {
	end := m.now.Add(d)
	for len(m.events) > 0 && !m.events[0].at.After(end) {
		next := heap.Pop(&m.events).(event)
		m.now = next.at
		next.run()
	}
	m.now = end
}

// link connects two servers. The weight is the same on both sides at first.
func (m *model) link(a, b, weight int) *modelLink {
	l := &modelLink{ends: [2]*modelNode{m.nodes[a], m.nodes[b]}, delay: time.Duration(weight) * 20 * time.Millisecond}
	m.links = append(m.links, l)
	m.connect(l, weight)
	return l
}

func (m *model) connect(l *modelLink, value int) {
	for i, n := range l.ends {
		p, err := n.add(&peer{id: l.ends[1-i].id, conn: noLink(), neighbour: true, weight: weight{value: value}})
		if err != nil {
			m.t.Fatal(err)
		}
		l.peers[i] = p
	}
	m.update(l.ends[0])
	m.update(l.ends[1])
}

func (m *model) disconnect(l *modelLink) {
	if l.peers[0] == nil {
		return
	}
	for i, n := range l.ends {
		n.remove(l.peers[i])
		l.peers[i] = nil
	}
	m.update(l.ends[0])
	m.update(l.ends[1])
}

func (m *model) stop(n *modelNode) {
	n.stopped = true
	for _, l := range m.links {
		if l.ends[0] == n || l.ends[1] == n {
			m.disconnect(l)
		}
	}
}

// update does what runTrees does, and sends what the server has queued.
func (m *model) update(n *modelNode) {
	if n.stopped || n.silent {
		return
	}
	next := n.updateTrees(m.now)
	if n.wake = next; next.After(m.now) {
		m.after(next.Sub(m.now), func() {
			if n.wake.Equal(next) {
				m.update(n)
			}
		})
	} else {
		m.t.Fatalf("an update asks for another one at once")
	}
	for _, l := range m.links {
		for i := range l.ends {
			if l.ends[i] == n && l.peers[i] != nil {
				m.send(l, i)
			}
		}
	}
	m.countLoops(n)
}

func (m *model) send(l *modelLink, from int) {
	to, receiver := l.ends[1-from], l.peers[1-from]
	for {
		select {
		case out := <-l.peers[from].queue:
			raw, err := json.Marshal(out.body)
			if err != nil {
				m.t.Fatal(err)
			}
			frame := wire.Frame{Type: out.kind, ID: out.id[:], Body: raw}
			m.after(l.delay, func() {
				if to.stopped || to.peers[receiver.id] != receiver {
					return
				}
				switch frame.Type {
				case "tree_hello":
					to.handleTreeHello(receiver, frame, m.now)
				case "tree_lost":
					to.handleTreeLost(receiver, frame, m.now)
				default:
					m.t.Fatalf("got %s: %s", frame.Type, frame.Body)
				}
				if err := context.Cause(receiver.ctx); err != nil {
					m.t.Fatalf("an honest server was disconnected: %v", err)
				}
				m.update(to)
			})
		default:
			return
		}
	}
}

// parents returns the real way from n to the root, or nil when it has none or
// it goes in a loop.
func (m *model) parents(n *modelNode, tree int) (way []network.ID, loop bool) {
	for at := n; ; {
		if slices.Contains(way, at.id) {
			return nil, true
		}
		way = append(way, at.id)
		t := at.trees[tree]
		if t.root == at.id {
			return way, false
		}
		if t.parent == nil {
			return nil, false
		}
		at = m.byID[t.parent.id]
	}
}

func (m *model) countLoops(n *modelNode) {
	for tree := range n.trees {
		if _, loop := m.parents(n, tree); loop {
			m.loops++
		}
	}
}

// check compares the place each server believes to have with the real one.
func (m *model) check(tree int) {
	m.t.Helper()
	reached := map[*modelNode]bool{m.nodes[tree]: !m.nodes[tree].stopped}
	for range m.nodes {
		for _, l := range m.links {
			if l.peers[0] != nil && (reached[l.ends[0]] || reached[l.ends[1]]) {
				reached[l.ends[0]], reached[l.ends[1]] = true, true
			}
		}
	}
	for i, n := range m.nodes {
		if n.stopped {
			continue
		}
		way, _ := m.parents(n, tree)
		slices.Reverse(way)
		if believed := n.trees[tree].hello.Path; !slices.Equal(way, believed) || reached[n] != (len(way) > 0) {
			m.t.Errorf("tree %d, server %d: a way of %d servers, it believes in %d, the root can be reached: %v", tree, i, len(way), len(believed), reached[n])
		}
	}
}

// randomModel has four connections per server, as the network does.
func randomModel(t *testing.T, count, roots int) *model {
	m := newModel(t, count, roots)
	weights := []int{1, 1, 2, 2, 3, 5}
	linked := map[[2]int]bool{}
	for i := range count {
		for made := 0; made < min(wantedNeighbours, count-1); {
			j := m.random.IntN(count)
			if j == i || linked[[2]int{i, j}] || linked[[2]int{j, i}] {
				continue
			}
			linked[[2]int{i, j}] = true
			m.link(i, j, weights[m.random.IntN(len(weights))])
			made++
		}
	}
	return m
}

func TestTreesRecover(t *testing.T) {
	m := randomModel(t, 100, 3)
	m.run(5 * time.Second)
	for tree := range 3 {
		m.check(tree)
	}
	for _, i := range m.random.Perm(97)[:10] {
		m.stop(m.nodes[i+3])
	}
	m.run(5 * time.Second)
	for tree := range 3 {
		m.check(tree)
	}
	// Without the first root the other trees stay as they are.
	m.stop(m.nodes[0])
	m.run(5 * time.Second)
	for tree := range 3 {
		m.check(tree)
	}
	// The records are renewed: an hour later nothing is lost.
	m.run(time.Hour)
	m.check(1)
	m.check(2)
	if m.loops > 0 {
		t.Errorf("%d loops", m.loops)
	}
}

// shake changes weights and breaks connections at random moments.
func shake(m *model, d time.Duration) {
	m.run(5 * time.Second)
	for end := m.now.Add(d); m.now.Before(end); {
		m.run(time.Duration(m.random.IntN(300)) * time.Millisecond)
		l := m.links[m.random.IntN(len(m.links))]
		switch {
		case l.peers[0] == nil:
			m.connect(l, 1)
		case m.random.IntN(4) == 0:
			m.disconnect(l)
		default:
			side := m.random.IntN(2)
			l.peers[side].weight.value = []int{1, 2, 3, 5}[m.random.IntN(4)]
			m.update(l.ends[side])
		}
	}
}

func TestTreesHaveNoLoops(t *testing.T) {
	m := randomModel(t, 40, 1)
	shake(m, 10*time.Minute)
	if m.loops > 0 {
		t.Errorf("%d loops", m.loops)
	}
	m.run(10 * time.Second)
	m.check(0)

	// The same events without the protection show that the test sees loops.
	m = randomModel(t, 40, 1)
	for _, n := range m.nodes {
		n.anyParent = true
	}
	shake(m, 10*time.Minute)
	if m.loops == 0 {
		t.Error("no loops without the protection: the test proves nothing")
	}
	t.Logf("%d loops without the protection", m.loops)
}

func (m *model) parentOf(i int) network.ID {
	if p := m.nodes[i].trees[0].parent; p != nil {
		return p.id
	}
	return network.ID{}
}

func TestSpareParent(t *testing.T) {
	// The server 3 reaches the root 0 through 1 or, a little farther, 2.
	m := newModel(t, 5, 1)
	m.link(0, 1, 1)
	m.link(0, 2, 2)
	first := m.link(1, 3, 1)
	m.link(2, 3, 1)
	m.link(3, 4, 1)
	m.run(5 * time.Second)
	if m.parentOf(3) != m.nodes[1].id || m.nodes[3].trees[0].hello.Cost != 2 {
		t.Fatalf("parent %s, cost %d", m.parentOf(3), m.nodes[3].trees[0].hello.Cost)
	}
	// The way through 2 becomes one lighter, which is not worth a change.
	first.peers[1].weight.value = 3
	m.update(m.nodes[3])
	if m.parentOf(3) != m.nodes[1].id || m.nodes[3].trees[0].hello.Cost != 4 {
		t.Errorf("the parent was changed for a little")
	}
	first.peers[1].weight.value = 5
	m.update(m.nodes[3])
	if m.parentOf(3) == m.nodes[2].id {
		t.Error("a neighbour as far as we have ever been was taken at once")
	}
	m.disconnect(first)
	m.run(3 * time.Second)
	m.check(0)
}

func TestSafeSpareParentIsTakenAtOnce(t *testing.T) {
	m := newModel(t, 4, 1)
	m.link(0, 1, 1)
	m.link(0, 2, 1)
	m.link(1, 3, 2)
	m.link(2, 3, 2)
	m.run(5 * time.Second)
	for _, l := range m.links[2:] {
		if l.ends[0].id == m.parentOf(3) {
			m.disconnect(l)
			break
		}
	}
	if m.parentOf(3).IsZero() {
		t.Error("the spare parent was not taken at once")
	}
	m.run(time.Second)
	m.check(0)
}

func TestSilentRootIsForgotten(t *testing.T) {
	m := newModel(t, 3, 1)
	m.link(0, 1, 1)
	m.link(1, 2, 1)
	m.run(5 * time.Second)
	m.nodes[0].silent = true
	m.run(defaultTiming.treeStale + 10*time.Second)
	if !m.parentOf(1).IsZero() || !m.parentOf(2).IsZero() {
		t.Error("the tree lives without its root")
	}
}

// runTree starts the trees of servers that are not started as a whole.
func runTree(n *Node, roots []network.ID) {
	n.mu.Lock()
	n.trees, _ = newTrees(roots)
	n.mu.Unlock()
	n.work(n.runTrees)
}

func inTrees(n *Node) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, t := range n.trees {
		if len(t.hello.Path) == 0 {
			return false
		}
	}
	return len(n.trees) > 0
}

func TestSearchAlongATree(t *testing.T) {
	finds := &atomic.Int64{}
	roots := rootIDs(2)
	nodes := make([]*Node, 5)
	for i := range nodes {
		nodes[i] = newNode(t, byte(i+1))
		runTree(nodes[i], roots)
	}
	for i := range nodes { // everybody with everybody
		for j := range i {
			pair(t, nodes[i], nodes[j], finds)
		}
	}
	for _, n := range nodes {
		waitFor(t, "a place in both trees", func() bool { return inTrees(n) })
	}
	time.Sleep(100 * time.Millisecond) // the parents learn of their children
	igor := chatKeys(t, 1)
	host(nodes[4], igor, userOn(t, igor, 1, nodes[4]))
	if _, err := resolve(t, nodes[3], igor.ID(), true); err != nil {
		t.Fatal(err)
	}
	if sent := finds.Load(); sent > 4 {
		t.Errorf("%d requests for 5 servers", sent)
	}
	// Nobody answers: both trees and the circle are tried.
	finds.Store(0)
	start := time.Now()
	if _, err := resolve(t, nodes[3], chatKeys(t, 2).ID(), false); !errors.Is(err, ErrNotFound) {
		t.Error(err)
	}
	if took := time.Since(start); took < 1400*time.Millisecond {
		t.Errorf("gave up after %s", took)
	}
	if sent := finds.Load(); sent < 4+4+10 || sent > 4+4+20 {
		t.Errorf("%d requests in two trees and a circle", sent)
	}
}

// TestCircleFindsWhatTreesMiss connects a server that knows no roots.
func TestCircleFindsWhatTreesMiss(t *testing.T) {
	root, asking, apart := newNode(t, 1), newNode(t, 2), newNode(t, 3)
	runTree(root, rootIDs(1))
	runTree(asking, rootIDs(1))
	pair(t, root, asking, nil)
	pair(t, asking, apart, nil)
	waitFor(t, "a place in the tree", func() bool { return inTrees(asking) })
	igor := chatKeys(t, 1)
	host(apart, igor, userOn(t, igor, 1, apart))
	if _, err := resolve(t, asking, igor.ID(), false); err != nil {
		t.Error(err)
	}
}

func TestWrongTreeMessages(t *testing.T) {
	now := time.Now()
	root, liar, stranger := network.PublicID(key(1)), network.PublicID(key(2)), network.PublicID(key(9))
	record := func(n byte, issued time.Time) network.Signed {
		signed, err := network.SignRoot(key(n), network.Root{Number: 5, Issued: issued.UnixMilli()}, issued)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	forged := record(1, now)
	forged.Sig = record(2, now).Sig
	long := []network.ID{root}
	for i := range maxPath - 1 {
		long = append(long, network.ID{byte(i + 1), 7})
	}
	for name, test := range map[string]struct {
		hello            treeHelloBody
		accepted, banned bool
	}{
		"good":                 {treeHelloBody{record(1, now), 1, []network.ID{root, liar}}, true, false},
		"forged root":          {treeHelloBody{forged, 1, []network.ID{root, liar}}, false, true},
		"itself as the root":   {treeHelloBody{record(2, now), 0, []network.ID{liar}}, false, false},
		"old record":           {treeHelloBody{record(1, now.Add(-time.Hour)), 1, []network.ID{root, liar}}, false, false},
		"too light":            {treeHelloBody{record(1, now), 0, []network.ID{root, liar}}, false, false},
		"too heavy":            {treeHelloBody{record(1, now), 6, []network.ID{root, liar}}, false, false},
		"another sender":       {treeHelloBody{record(1, now), 1, []network.ID{root, stranger}}, false, false},
		"another root":         {treeHelloBody{record(1, now), 1, []network.ID{stranger, liar}}, false, false},
		"no path":              {treeHelloBody{record(1, now), 0, nil}, false, false},
		"a server twice":       {treeHelloBody{record(1, now), 3, []network.ID{root, stranger, stranger, liar}}, false, false},
		"longer than possible": {treeHelloBody{record(1, now), 16, append(slices.Clone(long), liar)}, false, false},
	} {
		n := newNode(t, 3)
		n.trees, _ = newTrees([]network.ID{root})
		p, err := n.add(&peer{id: liar, conn: noLink(), neighbour: true, weight: weight{value: 1}})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(test.hello)
		id := wire.NewRequestID()
		n.handleTreeHello(p, wire.Frame{Type: "tree_hello", ID: id[:], Body: raw}, now)
		n.updateTrees(now)
		if got := len(n.trees[0].hello.Path) > 0; got != test.accepted {
			t.Errorf("%s: accepted = %v", name, got)
		}
		if n.isBanned(liar) != test.banned || (p.ctx.Err() != nil) != test.banned {
			t.Errorf("%s: banned = %v", name, !test.banned)
		}
		n.remove(p)
	}
}

func TestTooManyTreeMessages(t *testing.T) {
	n := newNode(t, 1)
	p, _ := n.add(&peer{id: network.ID{1}, conn: noLink(), neighbour: true})
	now := time.Now()
	for range treeMessagesPerMinute {
		n.handleTreeLost(p, wire.Frame{Body: []byte("{}")}, now)
	}
	if p.ctx.Err() != nil {
		t.Error("disconnected within the limit")
	}
	n.handleTreeLost(p, wire.Frame{Body: []byte("{}")}, now)
	if p.ctx.Err() == nil {
		t.Error("the limit does not work")
	}
	n.remove(p)
}

func TestWeightChangesSlowly(t *testing.T) {
	var w weight
	add := func(times int, ping time.Duration) (changed int) {
		for range times {
			if w.add(ping) {
				changed++
			}
		}
		return changed
	}
	if add(1, 20*time.Millisecond) != 1 || w.value != 1 {
		t.Fatalf("the first ping gave %d", w.value)
	}
	if add(20, 400*time.Millisecond); w.value != 1 {
		t.Error("changed after two medians")
	}
	add(10, 20*time.Millisecond) // back to normal, so the count starts again
	if add(20, 400*time.Millisecond); w.value != 1 {
		t.Error("the medians were not in a row")
	}
	if add(10, 400*time.Millisecond) != 1 || w.value != 5 {
		t.Errorf("three medians in a row gave %d", w.value)
	}
	for ping, want := range map[time.Duration]int{50: 1, 51: 2, 150: 2, 151: 3, 300: 3, 301: 5} {
		if got := weightOf(ping * time.Millisecond); got != want {
			t.Errorf("%d ms: %d", ping, got)
		}
	}
	// One slow answer among ten changes nothing.
	w = weight{value: 1}
	for range 10 {
		add(9, 20*time.Millisecond)
		add(1, time.Second)
	}
	if w.value != 1 {
		t.Error("single slow pings changed the weight")
	}
}

func TestRootsAreChecked(t *testing.T) {
	for name, roots := range map[string][]network.ID{
		"four": rootIDs(4), "empty": {{}}, "repeated": append(rootIDs(1), rootIDs(1)...),
	} {
		if n, err := New(Config{Key: key(1), Roots: roots}); err == nil {
			n.Close()
			t.Errorf("%s: accepted", name)
		}
	}
}

// steps returns how many connections are between two servers.
func steps(nodes []*Node, from, to *Node) int {
	distance := map[network.ID]int{from.id: 0}
	for range nodes {
		for _, n := range nodes {
			for _, id := range n.Peers() {
				if d, ok := distance[id]; ok {
					if old, ok := distance[n.id]; !ok || d+1 < old {
						distance[n.id] = d + 1
					}
				}
			}
		}
	}
	if d, ok := distance[to.id]; ok {
		return d
	}
	return -1
}

// TestHundredServersWithTrees is the network of TestHundredServers with roots.
func TestHundredServersWithTrees(t *testing.T) {
	const count, reachable = 100, 60
	random := rand.New(rand.NewPCG(1, 2))
	finds, roots := &atomic.Int64{}, rootIDs(3)
	nodes := make([]*Node, count)
	for i := range nodes {
		n := newNode(t, byte(i+1))
		n.limits.findsPerMinute, n.limits.treeFindsPerMinute, n.limits.treeMessagesPerMinute = 1e6, 1e6, 1e6
		// A hundred servers share one computer, so they get almost as much time
		// as on the internet.
		n.timing.pingTimeout, n.timing.remember = 5*time.Second, 12*time.Second
		n.timing.treeSearch, n.timing.search = 2*time.Second, 4*time.Second
		n.timing.search, n.timing.pingInterval = 5*time.Second, time.Minute
		nodes[i] = n
		runTree(n, roots)
	}
	for _, n := range nodes {
		for links := 0; links < wantedNeighbours; {
			if to := nodes[random.IntN(reachable)]; to != n && n.peer(to.id) == nil {
				pair(t, n, to, finds)
				links++
			}
		}
	}
	users := make([]*network.ChatKeys, 60)
	homes := make([]*Node, len(users))
	for i := range users {
		users[i] = chatKeys(t, byte(i+1))
		homes[i] = nodes[(i*7+3)%count]
		host(homes[i], users[i], userOn(t, users[i], 1, homes[i]))
	}
	stopped := map[*Node]bool{}
	settled := func() {
		t.Helper()
		for _, n := range nodes {
			if !stopped[n] {
				waitFor(t, "a place in the trees", func() bool { return inTrees(n) })
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	search := func(name string, from, to int, most int64) {
		t.Helper()
		start, searches := finds.Load(), 0
		var all sync.WaitGroup
		for i := from; i < to; i++ {
			asking := nodes[random.IntN(count)]
			if asking == homes[i] || stopped[asking] || stopped[homes[i]] {
				continue
			}
			searches++
			all.Go(func() {
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				if _, err := asking.Resolve(ctx, users[i].ID(), false); err != nil {
					t.Errorf("%s, user %d: %v, steps to the server: %d", name, i, err, steps(nodes, asking, homes[i]))
				}
			})
		}
		all.Wait()
		time.Sleep(200 * time.Millisecond) // the last requests still travel
		each := (finds.Load() - start) / int64(max(searches, 1))
		t.Logf("%s: %d searches, %d requests each", name, searches, each)
		if searches == 0 || each > most {
			t.Errorf("%s: more than %d requests", name, most)
		}
	}
	settled()
	search("all work", 0, 15, 110)
	for len(stopped) < 10 {
		n := nodes[3+random.IntN(count-3)]
		if !stopped[n] {
			stopped[n] = true
			n.Close()
		}
	}
	search("10 have just stopped", 15, 30, 750)
	settled()
	search("the trees have recovered", 30, 45, 110)
	for _, n := range nodes[:3] {
		stopped[n] = true
		n.Close()
	}
	search("no roots", 45, 60, 750)
}
