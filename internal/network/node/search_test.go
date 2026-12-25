package node

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

func chatKeys(t testing.TB, n byte) *network.ChatKeys {
	t.Helper()
	keys, err := network.DeriveChatKeys(key(n).Seed())
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// userOn signs a user's record that names the servers.
func userOn(t testing.TB, keys *network.ChatKeys, version int64, servers ...*Node) network.Signed {
	t.Helper()
	now := time.Now()
	record := network.User{Version: version, Since: now.Add(-time.Hour).UnixMilli(), Issued: now.UnixMilli(), Expires: now.Add(network.UserTTL).UnixMilli()}
	for _, server := range servers {
		record.Discovery = append(record.Discovery, server.id)
		if len(record.Mailbox) < network.MaxUserMailbox {
			record.Mailbox = append(record.Mailbox, server.id)
		}
	}
	signed, err := network.SignUser(keys, record, now)
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

// host makes the server answer for the user.
func host(n *Node, keys *network.ChatKeys, signed network.Signed) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.local = func(key network.ID) (network.Signed, bool) { return signed, key == keys.ID() }
}

// chain returns servers r1–r5 where each is connected only to the next, and
// the number of searches sent between them. None has an address.
func chain(t *testing.T, count int) ([]*Node, *atomic.Int64) {
	t.Helper()
	finds, nodes := &atomic.Int64{}, make([]*Node, count)
	for i := range nodes {
		nodes[i] = newNode(t, byte(i+1))
		nodes[i].limits.findsPerMinute = 1000
		if i > 0 {
			pair(t, nodes[i], nodes[i-1], finds)
		}
	}
	return nodes, finds
}

func resolve(t *testing.T, n *Node, key network.ID, fresh bool) (Found, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	return n.Resolve(ctx, key, fresh)
}

func TestSearchPassesThroughOtherServers(t *testing.T) {
	nodes, finds := chain(t, 6)
	igor := chatKeys(t, 1)
	host(nodes[5], igor, userOn(t, igor, 1, nodes[5]))
	found, err := resolve(t, nodes[0], igor.ID(), false)
	if err != nil || found.User.Key != igor.ID() || len(found.Servers) != 1 || found.Servers[0].ID != nodes[5].id {
		t.Fatalf("found %+v: %v", found, err)
	}
	// Every server on the way now knows the next step to r6.
	for i, n := range nodes[:5] {
		n.mu.Lock()
		via, ok := n.routes.get(nodes[5].id, time.Now())
		n.mu.Unlock()
		if !ok || via != nodes[i+1].id {
			t.Errorf("r%d: the way to r6 is through %s", i+1, via)
		}
	}
	sent := finds.Load()
	if _, err := resolve(t, nodes[0], igor.ID(), false); err != nil || finds.Load() != sent {
		t.Errorf("a known user was searched for again: %v", err)
	}
	// r2 answers from its table, so nobody after it is asked.
	nodes[0].mu.Lock()
	nodes[0].addresses.delete(igor.ID())
	nodes[0].mu.Unlock()
	if _, err := resolve(t, nodes[0], igor.ID(), false); err != nil || finds.Load() != sent+1 {
		t.Errorf("the neighbour's table was not used: %d requests, %v", finds.Load()-sent, err)
	}
	sent = finds.Load()
	if _, err := resolve(t, nodes[0], igor.ID(), true); err != nil || finds.Load() != sent+5 {
		t.Errorf("a fresh search did not go to the end: %d requests, %v", finds.Load()-sent, err)
	}
}

func TestSearchEndsAfterTheLastHop(t *testing.T) {
	nodes, _ := chain(t, circleHops+2)
	igor, last := chatKeys(t, 1), nodes[circleHops+1]
	host(last, igor, userOn(t, igor, 1, last))
	if _, err := resolve(t, nodes[0], igor.ID(), false); !errors.Is(err, ErrNotFound) {
		t.Errorf("one hop too many: %v", err)
	}
	if _, err := resolve(t, nodes[1], igor.ID(), false); err != nil {
		t.Errorf("the last hop: %v", err)
	}
}

// TestLongWayIsFaster has a server two steps away where the request comes
// first by five quick steps. The slow short one is then a repetition.
func TestLongWayIsFaster(t *testing.T) {
	nodes, _ := chain(t, 7)
	slowPair(t, nodes[0], nodes[5], nil, 100*time.Millisecond)
	igor := chatKeys(t, 1)
	host(nodes[6], igor, userOn(t, igor, 1, nodes[6]))
	if _, err := resolve(t, nodes[0], igor.ID(), false); err != nil {
		t.Error(err)
	}
}

func TestSearchInALoopEnds(t *testing.T) {
	nodes, finds := chain(t, 4)
	pair(t, nodes[3], nodes[0], finds)
	pair(t, nodes[2], nodes[0], finds)
	start := time.Now()
	if _, err := resolve(t, nodes[0], chatKeys(t, 1).ID(), false); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	// Each server passes a request on once: at most twice per connection.
	if finds.Load() > 10 {
		t.Errorf("%d requests for 5 connections", finds.Load())
	}
	sent := finds.Load()
	if _, err := resolve(t, nodes[0], chatKeys(t, 1).ID(), false); !errors.Is(err, ErrNotFound) || finds.Load() != sent {
		t.Errorf("a missing user was searched for again at once: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("the answer from memory was slow")
	}
}

func TestSearchWithoutNeighbours(t *testing.T) {
	n := newNode(t, 1)
	if _, err := resolve(t, n, chatKeys(t, 1).ID(), false); !errors.Is(err, ErrOffline) {
		t.Errorf("got %v", err)
	}
	// It must not be remembered as a missing user.
	other := newNode(t, 2)
	igor := chatKeys(t, 1)
	host(other, igor, userOn(t, igor, 1, other))
	pair(t, n, other, nil)
	if _, err := resolve(t, n, igor.ID(), false); err != nil {
		t.Error(err)
	}
}

func TestNewestRecordWins(t *testing.T) {
	igor := chatKeys(t, 1)
	centre, old, fresh := newNode(t, 1), newNode(t, 2), newNode(t, 3)
	pair(t, centre, old, nil)
	pair(t, centre, fresh, nil)
	host(old, igor, userOn(t, igor, 1, old, fresh))
	host(fresh, igor, userOn(t, igor, 2, old, fresh))
	for range 5 {
		found, err := resolve(t, centre, igor.ID(), true)
		if err != nil || found.User.Version != 2 {
			t.Fatalf("version %d: %v", found.User.Version, err)
		}
	}
	// Both answered, so there is a way to each of the user's servers.
	centre.mu.Lock()
	defer centre.mu.Unlock()
	if centre.routes.len() == 0 {
		t.Error("no routes")
	}
}

func TestManyLookForTheSameUserAtOnce(t *testing.T) {
	nodes, finds := chain(t, 2)
	igor := chatKeys(t, 1)
	host(nodes[1], igor, userOn(t, igor, 1, nodes[1]))
	var all sync.WaitGroup
	for range 50 {
		all.Go(func() {
			if _, err := nodes[0].Resolve(t.Context(), igor.ID(), false); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if finds.Load() != 1 {
		t.Errorf("%d requests", finds.Load())
	}
}

// TestForgedAnswers lets a dishonest neighbour answer.
func TestForgedAnswers(t *testing.T) {
	igor, eve := chatKeys(t, 1), chatKeys(t, 2)
	good := newNode(t, 3)
	past := time.Now().Add(-40 * 24 * time.Hour)
	expired, err := network.SignUser(igor, network.User{
		Discovery: []network.ID{good.id}, Mailbox: []network.ID{good.id}, Version: 1,
		Since: past.UnixMilli(), Issued: past.UnixMilli(), Expires: past.Add(network.UserTTL).UnixMilli(),
	}, past)
	if err != nil {
		t.Fatal(err)
	}
	broken := userOn(t, igor, 1, good)
	broken.Sig = userOn(t, eve, 1, good).Sig
	for name, test := range map[string]struct {
		answer foundBody
		banned bool
	}{
		"another user":            {foundBody{User: userOn(t, eve, 1, good), By: good.id}, true},
		"wrong signature":         {foundBody{User: broken, By: good.id}, true},
		"in the name of a server": {foundBody{User: userOn(t, igor, 1, good), By: network.PublicID(key(9))}, true},
		"a stranger's server":     {foundBody{User: userOn(t, igor, 1, good), By: good.id, Servers: []network.Signed{newNode(t, 8).ownSigned}}, true},
		"expired":                 {foundBody{User: expired, By: good.id}, false},
	} {
		n, liar := newNode(t, 1), newNode(t, 2)
		// The liar's side is driven by hand.
		in, out := make(chan wire.Frame, 8), make(chan wire.Frame, 8)
		closed := make(chan struct{})
		p, err := n.add(&peer{id: liar.id, neighbour: true, conn: &memoryLink{in: in, out: out, closed: closed, once: &sync.Once{}}})
		if err != nil {
			t.Fatal(err)
		}
		n.work(func() { n.serve(p) })
		go func() {
			frame := <-out
			raw, _ := json.Marshal(test.answer)
			in <- wire.Frame{Type: "found", ID: frame.ID, Body: raw}
		}()
		if found, err := resolve(t, n, igor.ID(), false); err == nil {
			t.Errorf("%s: accepted %+v", name, found)
		}
		if n.isBanned(liar.id) != test.banned {
			t.Errorf("%s: banned = %v", name, !test.banned)
		}
	}
}

func TestSearchesAreLimited(t *testing.T) {
	n, neighbour := newNode(t, 1), newNode(t, 2)
	finds := &atomic.Int64{}
	third := newNode(t, 3)
	pair(t, third, n, finds)
	pair(t, neighbour, n, nil)
	for range 30 {
		neighbour.mu.Lock()
		p := neighbour.peers[n.id]
		neighbour.mu.Unlock()
		p.post("find", wire.NewRequestID(), findBody{Key: chatKeys(t, 1).ID(), Hops: 2})
	}
	time.Sleep(200 * time.Millisecond)
	if sent := finds.Load(); sent < 5 || sent > 11 {
		t.Errorf("%d of 30 searches were passed on, want about 10", sent)
	}
}

func TestAddressTTL(t *testing.T) {
	now := time.Now()
	for since, want := range map[time.Duration]time.Duration{
		time.Minute: minAddressTTL, 4 * time.Hour: time.Hour, 365 * 24 * time.Hour: maxAddressTTL, -time.Hour: minAddressTTL,
	} {
		user := network.User{Since: now.Add(-since).UnixMilli(), Expires: now.Add(network.UserTTL).UnixMilli()}
		if got := addressTTL(user, now); (got - want).Abs() > time.Second {
			t.Errorf("the same servers for %s: %s, want %s", since, got, want)
		}
	}
	if got := addressTTL(network.User{Since: 1, Expires: now.Add(time.Minute).UnixMilli()}, now); got > time.Minute {
		t.Errorf("kept %s longer than the record lives", got)
	}
}

// TestHundredServers searches in a network of 60 servers with an address and
// 40 without, where some have just stopped.
func TestHundredServers(t *testing.T) {
	const count, reachable = 100, 60
	random := rand.New(rand.NewPCG(1, 2))
	finds := &atomic.Int64{}
	nodes := make([]*Node, count)
	for i := range nodes {
		nodes[i] = newNode(t, byte(i+1))
		nodes[i].limits.findsPerMinute = 1e6
		nodes[i].timing.search = 5 * time.Second
	}
	for _, n := range nodes {
		for links := 0; links < wantedNeighbours; {
			to := nodes[random.IntN(reachable)]
			if to != n && n.peer(to.id) == nil {
				// Different delays let requests come by long ways first.
				slowPair(t, n, to, finds, time.Duration(random.IntN(20))*time.Millisecond)
				links++
			}
		}
	}
	users := make([]*network.ChatKeys, 40)
	homes := make([]*Node, len(users))
	for i := range users {
		users[i] = chatKeys(t, byte(i+1))
		homes[i] = nodes[(i*7+3)%count]
		host(homes[i], users[i], userOn(t, users[i], 1, homes[i]))
	}
	stopped := map[*Node]bool{}
	search := func(from, to int) {
		t.Helper()
		start, searches, slowest := finds.Load(), 0, time.Duration(0)
		for i := from; i < to; i++ {
			asking := nodes[random.IntN(count)]
			if asking == homes[i] || stopped[asking] || stopped[homes[i]] {
				continue
			}
			began := time.Now()
			if _, err := resolve(t, asking, users[i].ID(), false); err != nil {
				t.Errorf("user %d: %v", i, err)
			}
			slowest = max(slowest, time.Since(began))
			searches++
		}
		time.Sleep(100 * time.Millisecond) // the last requests still travel
		each := (finds.Load() - start) / int64(max(searches, 1))
		t.Logf("%d stopped: %d searches, %d requests each, the slowest %s", len(stopped), searches, each, slowest)
		if each > 750 {
			t.Errorf("%d requests for one search", each)
		}
	}
	search(0, 20)
	for len(stopped) < 10 {
		n := nodes[random.IntN(count)]
		if !stopped[n] {
			stopped[n] = true
			n.Close()
		}
	}
	search(20, 40)
}
