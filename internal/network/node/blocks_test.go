package node

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

func TestBlockedServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "blocked.json")
	owner := newListed(t, 1, func(c *Config) { c.BlocksPath = path })
	bad := newListed(t, 2, func(*Config) {})
	if _, err := bad.node.connect(t.Context(), owner.relay, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a connection", func() bool { return connected(owner.node, bad.node) && knows(owner.node, bad.relay.ID) })
	if err := owner.node.BlockServer(owner.relay.ID); err == nil {
		t.Error("a server blocked itself")
	}
	if err := owner.node.BlockServer(bad.relay.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the connection ends", func() bool { return !connected(owner.node, bad.node) && len(owner.node.Peers()) == 0 })
	check := func(n *Node, relay network.Relay) {
		t.Helper()
		if _, err := bad.node.connect(t.Context(), relay, true); err == nil {
			t.Error("a blocked server has connected")
		}
		if _, err := n.connect(t.Context(), bad.relay, true); err == nil {
			t.Error("connected to a blocked server")
		}
		record, signed := bad.node.own, bad.node.ownSigned
		n.mu.Lock()
		n.known.learn(record, signed, time.Now())
		n.mu.Unlock()
		if knows(n, bad.relay.ID) {
			t.Error("others are told about a blocked server")
		}
	}
	check(owner.node, owner.relay)
	// The decision outlives a restart, also after the server was learned of.
	again := newListed(t, 1, func(c *Config) { c.BlocksPath = path })
	check(again.node, again.relay)
	if found, err := again.node.Unblock(BlockedServer, bad.relay.ID); err != nil || !found {
		t.Fatalf("unblock: %v, %v", found, err)
	}
	if found, _ := again.node.Unblock(BlockedServer, bad.relay.ID); found {
		t.Error("unblocked twice")
	}
	if _, err := bad.node.connect(t.Context(), again.relay, true); err != nil {
		t.Errorf("after unblocking: %v", err)
	}
	if err := os.WriteFile(path, []byte("[{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Key: key(1), BlocksPath: path}); err == nil {
		t.Error("a damaged list was ignored, so the blocked ones are back")
	}
}

// TestBlockedServerCannotWriteThroughOthers: its messages come by another way.
func TestBlockedServerCannotWriteThroughOthers(t *testing.T) {
	bad, middle, home := mailNode(t, 1), mailNode(t, 2), mailNode(t, 3)
	user := openFor(t, home, 30)
	pair(t, bad, middle, nil)
	pair(t, middle, home, nil)
	route(bad, home.id, middle.id)
	route(middle, home.id, home.id)
	if got := bad.put(home.id, letter(user, "one")); got.code != string(network.ReplyStored) {
		t.Fatalf("before: %+v", got)
	}
	if err := home.BlockServer(bad.id); err != nil {
		t.Fatal(err)
	}
	if got := bad.put(home.id, letter(user, "two")); got.code != codeNoRoute || mailCount(t, home) != 1 {
		t.Errorf("after: %+v, %d messages", got, mailCount(t, home))
	}
	if !connected(middle, home) {
		t.Error("the server in between was punished")
	}
}

func TestBlockedUserLosesTheServer(t *testing.T) {
	n := mailNode(t, 1)
	user, other := openFor(t, n, 30), openFor(t, n, 31)
	account := n.user(user).account // openFor gives both the same one
	mine := letter(other, "hello")
	mine.sender = user
	if _, err := n.store.queue(mine, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := n.put(n.id, letter(user, "kept")); got.code != string(network.ReplyStored) {
		t.Fatalf("%+v", got)
	}
	if err := n.BlockUser(user); err != nil {
		t.Fatal(err)
	}
	if state, err := n.store.queue(mine, time.Now()); err != nil || state != wire.StateFailed {
		t.Errorf("an unsent message: %v, %v", state, err)
	}
	if _, known := n.hostedRecord(user); known {
		t.Error("others still find the user here")
	}
	if got := n.put(n.id, letter(user, "late")); got.code != string(network.ReplyNotHere) {
		t.Errorf("the mailbox takes messages: %+v", got)
	}
	if mailCount(t, n) != 1 {
		t.Error("the messages were lost by the block")
	}
	if len(n.Blocks()) != 2 || !n.user(other).attached() {
		t.Errorf("blocked %v", n.Blocks())
	}
	// The other one has the same account.
	if err := n.BlockAccount(account); err != nil {
		t.Fatal(err)
	}
	if n.user(other).attached() || len(n.Blocks()) != 3 {
		t.Errorf("blocked %v", n.Blocks())
	}
	if found, err := n.Unblock(BlockedAccount, account); err != nil || !found || len(n.Blocks()) != 0 {
		t.Errorf("unblock: %v, %v, left %v", found, err, n.Blocks())
	}
	if err := newNode(t, 5).BlockUser(user); err == nil {
		t.Error("a relay has no users")
	}
}
