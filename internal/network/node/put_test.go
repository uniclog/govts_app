package node

import (
	"context"
	"encoding/json"
	"net/netip"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// mailNode is a server that keeps mail.
func mailNode(t *testing.T, n byte) *Node {
	t.Helper()
	node, err := New(Config{
		Key: key(n), Quick: true, Discovery: true, Mailbox: true, StorePath: filepath.Join(t.TempDir(), "network.db"),
		Account: func(context.Context, network.ID) (bool, bool, error) { return true, false, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(node.Close)
	return node
}

// openFor gives a user a mailbox on the server.
func openFor(t *testing.T, n *Node, user byte, others ...network.ID) network.ID {
	t.Helper()
	keys := chatKeys(t, user)
	now := time.Now()
	record := network.User{
		Discovery: []network.ID{n.id}, Mailbox: append([]network.ID{n.id}, others...), Version: 1,
		Since: now.UnixMilli(), Issued: now.UnixMilli(), Expires: now.Add(time.Hour).UnixMilli(),
	}
	signed, err := network.SignUser(keys, record, now)
	if err != nil {
		t.Fatal(err)
	}
	if record, err = network.OpenUser(signed, now); err != nil {
		t.Fatal(err)
	}
	err = n.changeUser(keys.ID(), func(h *hosted) error {
		h.account, h.mailboxUntil, h.signed, h.record = network.ID{1}, now.Add(time.Hour).UnixMilli(), signed, record
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return keys.ID()
}

func letter(to network.ID, text string) outgoing {
	ciphertext := make([]byte, 300)
	for network.CheckCiphertext(ciphertext) != nil { // only some sizes are allowed
		ciphertext = append(ciphertext, 0)
	}
	copy(ciphertext, text)
	return outgoing{to: to, ciphertext: ciphertext, msg: network.MessageID(ciphertext), expires: time.Now().Add(time.Hour).UnixMilli()}
}

func route(from *Node, to, via network.ID) {
	from.mu.Lock()
	defer from.mu.Unlock()
	from.routes.put(to, via, time.Now().Add(time.Hour))
}

func mailCount(t *testing.T, n *Node) int {
	t.Helper()
	mail, _, err := n.store.counts()
	if err != nil {
		t.Fatal(err)
	}
	return mail
}

func TestPutThroughOthers(t *testing.T) {
	a, b, c := mailNode(t, 1), mailNode(t, 2), mailNode(t, 3)
	pair(t, a, b, nil)
	pair(t, b, c, nil)
	user := openFor(t, c, 9)
	route(a, c.id, b.id)
	m := letter(user, "one")
	for range 2 { // the second is a repetition after a lost answer
		if got := a.put(c.id, m); got.code != string(network.ReplyStored) {
			t.Fatalf("got %+v", got)
		}
	}
	if got := mailCount(t, c); got != 1 {
		t.Errorf("%d copies in the mailbox", got)
	}
	// A message that was received does not come back.
	if err := c.store.ackMail(user, m.msg); err != nil {
		t.Fatal(err)
	}
	if got := a.put(c.id, m); got.code != string(network.ReplyStored) || mailCount(t, c) != 0 {
		t.Errorf("a received message: %+v, %d in the mailbox", got, mailCount(t, c))
	}
	if got := a.put(c.id, letter(network.ID{5}, "two")); got.code != string(network.ReplyNotHere) {
		t.Errorf("a stranger: %+v", got)
	}
	if got := a.put(network.ID{7}, m); got.code != codeNoRoute {
		t.Errorf("an unknown mailbox: %+v", got)
	}
}

// TestCopyReachesTheMailboxBehindAnother has a user whose mailbox c is behind
// NAT. The other one also knows the user and answers the search first.
func TestCopyReachesTheMailboxBehindAnother(t *testing.T) {
	for name, other := range map[string]int{"the sender's own server": 0, "a server on the way": 1} {
		t.Run(name, func(t *testing.T) {
			nodes := []*Node{mailNode(t, 1), mailNode(t, 2), mailNode(t, 3)}
			pair(t, nodes[0], nodes[1], nil)
			pair(t, nodes[1], nodes[2], nil)
			user := openFor(t, nodes[2], 9, nodes[other].id)
			h := nodes[2].user(user)
			if err := nodes[other].changeUser(user, func(copy *hosted) error { *copy = h; return nil }); err != nil {
				t.Fatal(err)
			}
			m := letter(user, "to both")
			if done, _ := nodes[0].sendCopies(&m); !done || len(m.stored) != 2 {
				t.Errorf("done %v, stored in %d mailboxes", done, len(m.stored))
			}
		})
	}
}

func TestPutDoesNotGoRoundForever(t *testing.T) {
	a, b, c := mailNode(t, 1), mailNode(t, 2), mailNode(t, 3)
	pair(t, a, b, nil)
	pair(t, b, c, nil)
	pair(t, c, a, nil)
	lost := network.ID{7}
	route(a, lost, b.id)
	route(b, lost, c.id)
	route(c, lost, a.id)
	if got := a.put(lost, letter(network.ID{5}, "round")); got.code != codeNoRoute {
		t.Errorf("got %+v", got)
	}
}

// TestForgedAnswerIsNotBelieved has a server on the way that says "stored" with
// its own signature.
func TestForgedAnswerIsNotBelieved(t *testing.T) {
	a, liar := mailNode(t, 1), network.PublicID(key(2))
	in, out := make(chan wire.Frame, 64), make(chan wire.Frame, 64)
	p, err := a.add(&peer{
		id: liar, ip: netip.MustParseAddr("127.0.0.1"), outgoing: true, neighbour: true,
		conn: &memoryLink{in: in, out: out, closed: make(chan struct{}), once: &sync.Once{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.work(func() { a.serve(p) })
	mailbox := network.ID{7}
	route(a, mailbox, liar)
	m := letter(network.ID{5}, "secret")
	answers := 0
	go func() {
		for frame := range out {
			if frame.Type != "put" {
				continue
			}
			now := time.Now()
			reply, err := network.SignReply(key(2), network.Reply{Msg: m.msg, Code: network.ReplyStored, Time: now.UnixMilli()}, now)
			if err != nil {
				t.Error(err)
			}
			body, _ := json.Marshal(storedBody{Reply: reply})
			answers++
			in <- wire.Frame{Type: "stored", ID: frame.ID, Body: body}
		}
	}()
	if got := a.put(mailbox, m); got.code != codeNoRoute || answers != 1 {
		t.Errorf("after %d forged answers: %+v", answers, got)
	}
}

func TestFirstAckFreesMailboxBeforeSlowDeviceDrains(t *testing.T) {
	n := mailNode(t, 1)
	user := openFor(t, n, 9)
	connect := func() *session {
		ctx, cancel := context.WithCancelCause(t.Context())
		t.Cleanup(func() { cancel(nil) })
		return &session{key: user, device: network.NewNoteID(), ctx: ctx, cancel: cancel, mail: true,
			queue: make(chan outgoingFrame, userQueueSize), unacked: map[network.MsgID]bool{}}
	}
	fast, slow := connect(), connect()
	n.mu.Lock()
	n.sessions[user] = map[network.NoteID]*session{fast.device: fast, slow.device: slow}
	n.mu.Unlock()
	t.Cleanup(func() {
		n.mu.Lock()
		delete(n.sessions, user)
		n.mu.Unlock()
	})
	ack := func(s *session, expected network.MsgID) {
		t.Helper()
		if len(s.queue) == 0 || (<-s.queue).body.(wire.Mail).Msg != expected {
			t.Fatal("missing or out-of-order delivery")
		}
		body, err := json.Marshal(wire.Ack{Msg: expected})
		if err != nil {
			t.Fatal(err)
		}
		req := wire.NewRequestID()
		n.handleUser(s, wire.Frame{Type: "ack", ID: req[:], Body: body})
	}
	var ids []network.MsgID
	for i := range mailWindow + 5 {
		m := letter(user, string(rune(i+1)))
		code, err := n.keepMail(network.Put{To: user, Msg: m.msg, Expires: m.expires}, m.ciphertext, n.id)
		if err != nil || code != network.ReplyStored {
			t.Fatalf("store message %d: %s, %v", i, code, err)
		}
		ids = append(ids, m.msg)
		ack(fast, m.msg)
	}
	if mailCount(t, n) != 0 || len(slow.queue) != mailWindow {
		t.Fatal("the slow device held the mailbox or exceeded its window")
	}
	for _, id := range ids {
		ack(slow, id)
	}
	if len(slow.queue) != 0 || len(slow.pending) != 0 {
		t.Fatal("duplicate delivery")
	}
}

func TestSecondDeviceStartsWithPendingMail(t *testing.T) {
	n := mailNode(t, 1)
	user := openFor(t, n, 9)
	var ids []network.MsgID
	for i := range mailWindow + 5 {
		m := letter(user, string(rune(i+1)))
		code, err := n.keepMail(network.Put{To: user, Msg: m.msg, Expires: m.expires}, m.ciphertext, n.id)
		if err != nil || code != network.ReplyStored {
			t.Fatalf("store message %d: %s, %v", i, code, err)
		}
		ids = append(ids, m.msg)
	}
	t.Cleanup(func() {
		n.mu.Lock()
		delete(n.sessions, user)
		n.mu.Unlock()
	})
	start := func() *session {
		ctx, cancel := context.WithCancelCause(t.Context())
		t.Cleanup(func() { cancel(nil) })
		s := &session{key: user, device: network.NewNoteID(), ctx: ctx, cancel: cancel,
			queue: make(chan outgoingFrame, userQueueSize), unacked: map[network.MsgID]bool{}}
		n.mu.Lock()
		if n.sessions[user] == nil {
			n.sessions[user] = make(map[network.NoteID]*session)
		}
		n.sessions[user][s.device] = s
		n.mu.Unlock()
		if _, _, err := n.command(s, wire.Frame{Type: "mail_start"}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	first, second := start(), start()
	if _, _, err := n.command(second, wire.Frame{Type: "mailbox_close"}); err == nil {
		t.Fatal("one device was allowed to delete the shared mailbox")
	}
	for _, s := range []*session{second, first} {
		for i, id := range ids {
			if len(s.queue) == 0 || (<-s.queue).body.(wire.Mail).Msg != id {
				t.Fatalf("device missed message %d", i)
			}
			body, err := json.Marshal(wire.Ack{Msg: id})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := n.command(s, wire.Frame{Type: "ack", Body: body}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSlowClientRecoversMailAfterQueueOverflow(t *testing.T) {
	n := mailNode(t, 1)
	user := openFor(t, n, 9)
	var ids []network.MsgID
	for i := range userQueueSize + 1 {
		m := letter(user, string(rune(i+1)))
		code, err := n.keepMail(network.Put{To: user, Msg: m.msg, Expires: m.expires}, m.ciphertext, n.id)
		if err != nil || code != network.ReplyStored {
			t.Fatalf("store message %d: %s, %v", i, code, err)
		}
		ids = append(ids, m.msg)
	}
	connect := func() *session {
		ctx, cancel := context.WithCancelCause(t.Context())
		t.Cleanup(func() { cancel(nil) })
		s := &session{key: user, ctx: ctx, cancel: cancel, mail: true,
			queue: make(chan outgoingFrame, userQueueSize), unacked: map[network.MsgID]bool{}}
		n.pushMail(s)
		return s
	}
	slow := connect()
	if len(slow.queue) != mailWindow {
		t.Fatalf("sent %d messages without acknowledgment", len(slow.queue))
	}
	for range userQueueSize - mailWindow {
		slow.post("status", wire.NewRequestID(), wire.Status{})
	}
	if slow.ctx.Err() != nil {
		t.Fatal("disconnected before the queue overflowed")
	}
	slow.post("status", wire.NewRequestID(), wire.Status{})
	if slow.ctx.Err() == nil {
		t.Fatal("a full queue did not disconnect the slow client")
	}

	fresh := connect()
	for i, id := range ids {
		if len(fresh.queue) == 0 || (<-fresh.queue).body.(wire.Mail).Msg != id {
			t.Fatalf("missing or out-of-order message %d after reconnect", i)
		}
		body, err := json.Marshal(wire.Ack{Msg: id})
		if err != nil {
			t.Fatal(err)
		}
		req := wire.NewRequestID()
		n.handleUser(fresh, wire.Frame{Type: "ack", ID: req[:], Body: body})
	}
	if fresh.ctx.Err() != nil || len(fresh.queue) != 0 || mailCount(t, n) != 0 {
		t.Fatal("mail did not drain after reconnect")
	}
}

func TestMailboxLimits(t *testing.T) {
	a, b := mailNode(t, 1), mailNode(t, 2)
	user := openFor(t, b, 9)
	accept := func(source network.ID, text string) network.ReplyCode {
		t.Helper()
		m := letter(user, text)
		code, err := b.keepMail(network.Put{To: user, Msg: m.msg, Expires: m.expires}, m.ciphertext, source)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	for i := range maxMailPerSource {
		if got := accept(a.id, string(rune('A'+i))); got != network.ReplyStored {
			t.Fatalf("message %d: %s", i, got)
		}
	}
	if got := accept(a.id, "one more"); got != network.ReplyFull {
		t.Errorf("over the limit of one server: %s", got)
	}
	if got := accept(network.ID{8}, "from another"); got != network.ReplyStored {
		t.Errorf("another server is stopped by the limit of the first: %s", got)
	}
}

// TestNewServersShareTheLimit makes keys as a flooder would.
func TestNewServersShareTheLimit(t *testing.T) {
	n := mailNode(t, 1)
	n.limits = defaultLimits
	other := mailNode(t, 2)
	pair(t, other, n, nil)
	p, now := n.peer(other.id), time.Now()
	allowed := 0
	n.mu.Lock()
	for i := range 200 {
		if _, wait := n.allowPut(p, network.ID{byte(i), 1}, now); wait == 0 {
			allowed++
		} else if wait > time.Minute {
			t.Fatalf("asked to wait %s", wait)
		}
	}
	n.mu.Unlock()
	if allowed != int(defaultLimits.putsPerMinute) {
		t.Errorf("%d messages passed", allowed)
	}
}

func TestQueueKeepsMessagesOverRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.db")
	first, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	m := letter(network.ID{5}, "kept")
	m.sender = network.ID{4}
	for range 2 {
		if state, err := first.queue(m, now); err != nil || state != wire.StateQueued {
			t.Fatalf("queue: %s, %v", state, err)
		}
	}
	if err := first.close(); err != nil {
		t.Fatal(err)
	}
	second, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.close()
	due, _, err := second.due(now, 10)
	if err != nil || len(due) != 1 || string(due[0].ciphertext) != string(m.ciphertext) {
		t.Fatalf("after a restart: %d messages, %v", len(due), err)
	}
	due[0].state, due[0].stored = wire.StateStored, []network.ID{{7}}
	if err := second.attempted(due[0], true, now, now); err != nil {
		t.Fatal(err)
	}
	if state, err := second.queue(m, now); err != nil || state != wire.StateStored {
		t.Errorf("a repetition: %s, %v", state, err)
	}
	if due, _, _ := second.due(now, 10); len(due) != 0 {
		t.Error("a finished message is sent again")
	}
	if _, err := second.queue(m, now.Add(resendAfter)); err != nil {
		t.Fatal(err)
	}
	if due, _, _ := second.due(now.Add(resendAfter), 10); len(due) != 1 || len(due[0].stored) != 0 {
		t.Error("a message without a receipt is not sent again after a long time")
	}
}
