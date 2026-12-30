package tests

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
	"uniclog.io/sonoryx/internal/network/node"
	"uniclog.io/sonoryx/internal/network/wire"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// texts returns the history with a person, the oldest first.
func texts(t *testing.T, p *person, peer network.ID) []string {
	t.Helper()
	notes, err := p.History(peer, 0, 1000)
	must(t, err)
	var all []string
	for _, note := range slices.Backward(notes) {
		all = append(all, note.Text)
	}
	return all
}

func statusOf(t *testing.T, p *person, peer network.ID, id network.NoteID) client.Status {
	t.Helper()
	notes, err := p.History(peer, 0, 1000)
	must(t, err)
	for _, note := range notes {
		if note.ID == id {
			return note.Status
		}
	}
	return ""
}

// TestSenderRestartsAtEveryStep closes the program of the sender before the
// message leaves, when the first server has it, when a mailbox has it and when
// the recipient has it.
func TestSenderRestartsAtEveryStep(t *testing.T) {
	r1 := newServer(t, 1, func(c *node.Config) { c.Mailbox = true })
	r2 := newServer(t, 2, func(c *node.Config) { c.Relays = []network.Relay{r1.relay} })
	path := filepath.Join(t.TempDir(), "a.db")
	a := openPerson(t, 11, path, nil)
	b := newPerson(t, 12, r2)
	waitFor(t, usual, "b is online", b.Online)
	bID := b.id
	must(t, a.AddContact(bID, "Bob"))
	restart := func() {
		a.Close()
		a = openPerson(t, 11, path, nil)
	}

	id := a.Send(bID, "hello") // there is no server yet
	restart()
	if got := statusOf(t, a, bID, id); got != client.Waiting {
		t.Fatalf("status %q after a restart without a server", got)
	}
	r2.stop() // the message can only reach the first server
	must(t, a.AddServer(r1.relay))
	waitFor(t, usual, "a is online", a.Online)
	time.Sleep(300 * time.Millisecond)
	restart()
	b.Close()
	r2.start()
	waitFor(t, usual, "the mailbox has the message", func() bool { return statusOf(t, a, bID, id) == client.Sent })
	restart()
	if got := statusOf(t, a, bID, id); got != client.Sent {
		t.Fatalf("status %q after a restart", got)
	}
	a.Close() // the receipt waits for the sender
	b = newPerson(t, 12, r2)
	waitFor(t, usual, "b has the message", func() bool { return len(b.got()) == 1 })
	a = openPerson(t, 11, path, nil)
	waitFor(t, usual, "a learns about it", func() bool { return statusOf(t, a, bID, id) == client.Delivered })
	if got := texts(t, b, a.id); !slices.Equal(got, []string{"hello"}) {
		t.Errorf("b has %q", got)
	}
}

// TestRandomRestarts closes the programs of both people and the servers at
// random moments. The history must have every message once.
func TestRandomRestarts(t *testing.T) {
	random := rand.New(rand.NewPCG(7, 8))
	r1 := newServer(t, 1, white())
	servers := []*server{r1, newServer(t, 2, white(r1)), newServer(t, 3, white(r1))}
	paths := []string{filepath.Join(t.TempDir(), "a.db"), filepath.Join(t.TempDir(), "b.db")}
	people := []*person{openPerson(t, 11, paths[0], nil), openPerson(t, 12, paths[1], nil)}
	ids := []network.ID{people[0].id, people[1].id}
	for i, p := range people {
		must(t, p.AddContact(ids[1-i], ""))
		must(t, p.AddServer(servers[i+1].relay))
	}
	count := *messages / 2
	restarts := 0
	for i := range count {
		for who, p := range people {
			p.Send(ids[1-who], fmt.Sprintf("%d-%d", who, i))
		}
		time.Sleep(time.Duration(random.IntN(30)) * time.Millisecond)
		switch random.IntN(12) {
		case 0, 1:
			who := random.IntN(2)
			people[who].Close()
			people[who] = openPerson(t, byte(11+who), paths[who], nil)
			restarts++
		case 2:
			s := servers[random.IntN(3)]
			s.stop()
			time.Sleep(50 * time.Millisecond)
			s.start()
		case 3:
			servers[random.IntN(3)].proxy.cut()
		}
	}
	t.Logf("%d messages each way, %d restarts of the programs", count, restarts)
	delivered := func(who int) (n int) {
		notes, err := people[who].History(ids[1-who], 0, 10*count)
		must(t, err)
		for _, note := range notes {
			n += boolInt(note.Mine && note.Status == client.Delivered)
		}
		return n
	}
	waitWhileMoving(t, 2*count, func() int { return delivered(0) + delivered(1) })
	for who := range people {
		got := texts(t, people[who], ids[1-who])
		if unique := slices.Compact(slices.Sorted(slices.Values(got))); len(got) != 2*count || len(unique) != 2*count {
			t.Errorf("%d has %d messages, %d of them different, want %d", who, len(got), len(unique), 2*count)
		}
	}
}

func contact(t *testing.T, p *person, key network.ID) *client.Contact {
	t.Helper()
	all, err := p.Contacts()
	must(t, err)
	for _, c := range all {
		if c.Key == key {
			return &c
		}
	}
	return nil
}

func TestStrangerSendsARequest(t *testing.T) {
	home := newServer(t, 1, white())
	b := newPerson(t, 12, home)
	stranger := openPerson(t, 21, filepath.Join(t.TempDir(), "friends.db"), nil)
	must(t, stranger.SetName("Eve"))
	must(t, stranger.AddServer(home.relay))
	if _, err := stranger.Client.Send(b.id, "hi"); !errors.Is(err, client.ErrNoContact) {
		t.Errorf("a message to nobody known: %v", err)
	}
	must(t, stranger.AddContact(b.id, "Bob"))
	waitFor(t, usual, "both are online", func() bool { return stranger.Online() && b.Online() })
	var ids []network.NoteID
	for i := range 5 {
		id := stranger.Send(b.id, fmt.Sprint(i))
		waitFor(t, usual, "the message is stored", func() bool { return stranger.status(id) == client.Sent })
		ids = append(ids, id)
	}
	time.Sleep(200 * time.Millisecond)
	request := contact(t, b, stranger.id)
	if request == nil || !request.Request() || request.SelfName != "Eve" || request.Unread != 3 {
		t.Fatalf("request %+v", request)
	}
	if got := texts(t, b, stranger.id); len(got) != 3 {
		t.Errorf("a stranger's messages: %q", got)
	}
	if stranger.status(ids[0]) != client.Sent {
		t.Error("the stranger learnt that the message has arrived")
	}
	must(t, b.AddContact(stranger.id, "Eva"))
	waitFor(t, usual, "the receipt after the request is accepted", func() bool { return stranger.status(ids[2]) == client.Delivered })
	if stranger.status(ids[4]) == client.Delivered {
		t.Error("a dropped message was confirmed")
	}

	must(t, b.Block(stranger.id))
	blocked := stranger.Send(b.id, "are you there?")
	waitFor(t, usual, "the message is stored", func() bool { return stranger.status(blocked) == client.Sent })
	time.Sleep(200 * time.Millisecond)
	if got := texts(t, b, stranger.id); len(got) != 3 {
		t.Errorf("a blocked person wrote %q", got)
	}
	if _, err := b.Client.Send(stranger.id, "no"); !errors.Is(err, client.ErrBlocked) {
		t.Errorf("a message to a blocked person: %v", err)
	}

	must(t, b.Unblock(stranger.id))
	must(t, b.RemoveContact(stranger.id))
	if contact(t, b, stranger.id) != nil {
		t.Error("the contact is still there")
	}
	stranger.Send(b.id, "once more")
	waitFor(t, usual, "a new request", func() bool { c := contact(t, b, stranger.id); return c != nil && c.Request() && c.Unread == 1 })
}

// TestMoveToAnotherServer changes the server on the same device. A message
// that waits in the old mailbox is not lost.
func TestMoveToAnotherServer(t *testing.T) {
	var servers []*server
	for i := range 3 {
		servers = append(servers, newServer(t, byte(i+1), func(c *node.Config) {
			for _, s := range servers {
				c.Relays = append(c.Relays, s.relay)
			}
		}))
	}
	path := filepath.Join(t.TempDir(), "b.db")
	a, b := newPerson(t, 11, servers[0]), openPerson(t, 12, path, nil)
	must(t, b.AddContact(a.id, ""))
	must(t, b.AddServer(servers[1].relay))
	waitFor(t, usual, "both are online", func() bool { return a.Online() && b.Online() })
	b.Close()
	old := a.Send(b.id, "to the old server")
	waitFor(t, usual, "the message is stored", func() bool { return a.status(old) == client.Sent })
	b = openPerson(t, 12, path, nil)
	must(t, b.AddServer(servers[2].relay))
	must(t, b.RemoveServer(servers[1].relay.ID))
	waitFor(t, usual, "the message comes from the old mailbox", func() bool { return a.status(old) == client.Delivered })
	waitFor(t, usual, "the new mailbox works", func() bool { return slices.Equal(b.Mailboxes(), []network.ID{servers[2].relay.ID}) })
	time.Sleep(300 * time.Millisecond) // the old server learns the new record
	id := a.Send(b.id, "to the new server")
	waitFor(t, usual, "the message comes to the new one", func() bool { return a.status(id) == client.Delivered })
	if state := b.State(); len(state.Servers) != 1 {
		t.Errorf("servers %+v", state.Servers)
	}
	b.Close()
	b = openPerson(t, 12, path, nil)
	servers[1].stop()
	id = a.Send(b.id, "without the old server")
	waitFor(t, usual, "a message without the old server", func() bool { return a.status(id) == client.Delivered })
}

func TestManualRegistration(t *testing.T) {
	home := newServer(t, 1, nil)
	next := newServer(t, 2, nil)
	refused := newServer(t, 3, func(c *node.Config) {
		c.Account = func(context.Context, network.ID) (bool, bool, error) { return false, false, nil }
	})
	p := openPerson(t, 11, filepath.Join(t.TempDir(), "friends.db"), nil)
	must(t, p.Register(t.Context(), home.relay))
	contact := p.ID()
	friend := personID(t, 12)
	must(t, p.AddContact(friend, "Bob"))
	p.Send(friend, "hello")

	must(t, p.RemoveServer(home.relay.ID))
	if state := p.State(); state.Online || len(state.Servers) != 0 {
		t.Fatalf("still registered: %+v", state)
	}
	if err := p.Register(t.Context(), refused.relay); !errors.Is(err, client.ErrRegister) {
		t.Fatalf("rejected registration: %v", err)
	}
	if state := p.State(); state.Online || len(state.Servers) != 0 {
		t.Fatalf("a server was selected without consent: %+v", state)
	}
	must(t, p.Register(t.Context(), next.relay))
	if state := p.State(); !state.Online || len(state.Servers) != 1 || state.Servers[0].Relay != next.relay {
		t.Fatalf("unexpected registrations: %+v", state)
	}
	history, err := p.History(friend, 0, 10)
	must(t, err)
	if p.ID() != contact || len(history) != 1 || history[0].Text != "hello" {
		t.Fatal("the contact or history changed")
	}
}

func TestChooseSpareMailbox(t *testing.T) {
	home := newServer(t, 1, white())
	unselected := newServer(t, 2, white(home))
	spare := newServer(t, 3, white(home))
	waitFor(t, usual, "servers are available", func() bool {
		return len(home.node.Load().Peers()) >= 2
	})
	path := filepath.Join(t.TempDir(), "friends.db")
	p := openPerson(t, 11, path, nil)
	must(t, p.AddServer(home.relay))
	waitFor(t, usual, "home registration", p.Online)
	must(t, p.AddServer(spare.relay))
	waitFor(t, usual, "chosen spare", func() bool {
		return slices.Equal(p.Mailboxes(), []network.ID{home.relay.ID, spare.relay.ID})
	})
	spare.stop()
	must(t, p.RemoveServer(spare.relay.ID))
	p.Close()
	p = openPerson(t, 11, path, nil)
	waitFor(t, usual, "home after restart", p.Online)
	if state := p.State(); len(state.Servers) != 1 || state.Servers[0].ID != home.relay.ID || state.Mailboxes != 1 {
		t.Fatalf("unexpected registrations: %+v", state)
	}
	if users, err := unselected.node.Load().Users(); err != nil || len(users) != 0 {
		t.Fatalf("unexpected registrations: %+v, %v", users, err)
	}
}

func TestRegisterRequiresMailbox(t *testing.T) {
	next := newServer(t, 1, func(c *node.Config) { c.Mailbox = false })
	p := openPerson(t, 11, filepath.Join(t.TempDir(), "friends.db"), nil)
	if err := p.Register(t.Context(), next.relay); !errors.Is(err, client.ErrNoMailbox) {
		t.Fatalf("registration without a mailbox: %v", err)
	}
	if state := p.State(); state.Online || len(state.Servers) != 0 {
		t.Fatalf("unexpected registrations: %+v", state)
	}
}

func TestRegisterTimeoutRollsBackAttachment(t *testing.T) {
	home := newServer(t, 1, nil)
	var checked atomic.Bool
	next := newServer(t, 2, func(c *node.Config) {
		c.Account = func(context.Context, network.ID) (bool, bool, error) {
			time.Sleep(500 * time.Millisecond)
			checked.Store(true)
			return true, false, nil
		}
	})
	p := openPerson(t, 11, filepath.Join(t.TempDir(), "friends.db"), nil)
	must(t, p.Register(t.Context(), home.relay))
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if err := p.Register(ctx, next.relay); !errors.Is(err, client.ErrRegister) {
		t.Fatalf("registration timeout: %v", err)
	}
	if state := p.State(); !state.Online || len(state.Servers) != 1 || state.Servers[0].Relay != home.relay {
		t.Fatalf("unexpected registrations: %+v", state)
	}
	waitFor(t, usual, "late attachment withdrawn", func() bool {
		users, err := next.node.Load().Users()
		return checked.Load() && err == nil && len(users) == 0
	})
}

func TestUnlinkLastServerStopsMail(t *testing.T) {
	home := newServer(t, 1, nil)
	a, b := newPerson(t, 11, home), newPerson(t, 12, home)
	waitFor(t, usual, "registered", func() bool { return a.Online() && b.Online() })
	first := a.Send(b.id, "before")
	waitFor(t, usual, "delivery", func() bool { return a.status(first) == client.Delivered })
	must(t, b.RemoveServer(home.relay.ID))
	waitFor(t, usual, "withdrawn", func() bool {
		users, err := home.node.Load().Users()
		return err == nil && len(users) == 1 && users[0].Key == a.id
	})
	if state := b.State(); state.Online || state.Mailboxes != 0 || len(state.Servers) != 0 {
		t.Fatalf("registration still active: %+v", state)
	}
	a.Send(b.id, "after")
	time.Sleep(300 * time.Millisecond)
	if !slices.Equal(b.got(), []string{"before"}) {
		t.Fatalf("messages after unlink: %v", b.got())
	}
}

func TestTwoDiscoveryServers(t *testing.T) {
	r1 := newServer(t, 1, white())
	r2, r3 := newServer(t, 2, white(r1)), newServer(t, 3, white(r1))
	a, b := newPerson(t, 11, r2), newPerson(t, 12, r1)
	must(t, a.AddServer(r3.relay))
	waitFor(t, usual, "both servers of a work", func() bool {
		online := 0
		for _, s := range a.State().Servers {
			online += boolInt(s.Home && s.Online)
		}
		return online == 2 && b.Online()
	})
	r2.stop()
	id := a.Send(b.id, "by the other server")
	waitFor(t, usual, "the message arrives", func() bool { return a.status(id) == client.Delivered })
	r3.stop()
	waitFor(t, usual, "a is offline", func() bool { return !a.Online() })
	id = a.Send(b.id, "later")
	r2.start()
	waitFor(t, usual, "the first server is back", func() bool { return a.status(id) == client.Delivered })
}

// TestRestoredCopy moves the key to a new device. The old one stops and must
// not disturb the new one, even if it was off at the time.
func TestRestoredCopy(t *testing.T) {
	home := newServer(t, 1, white())
	a := newPerson(t, 11, home)
	oldPath, newPath := filepath.Join(t.TempDir(), "old.db"), filepath.Join(t.TempDir(), "new.db")
	old := openPerson(t, 12, oldPath, nil)
	must(t, old.SetName("Bob"))
	must(t, old.AddContact(a.id, "Ann"))
	must(t, old.AddServer(home.relay))
	waitFor(t, usual, "the old device is online", old.Online)
	copied, err := old.Backup("correct horse")
	must(t, err)
	if _, err := client.OpenBackup(copied, "wrong horse"); !errors.Is(err, client.ErrWrongPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	backup, err := client.OpenBackup(copied, "correct horse")
	must(t, err)
	must(t, backup.Import(newPath))
	old.Close() // it is off while the new one starts

	fresh := openPerson(t, 12, newPath, nil)
	waitFor(t, usual, "the new device is online", fresh.Online)
	if c := contact(t, fresh, a.id); c == nil || c.Name != "Ann" || !c.Friend {
		t.Errorf("contact %+v", c)
	}
	if name, _ := fresh.Name(); name != "Bob" {
		t.Errorf("name %q", name)
	}
	old = openPerson(t, 12, oldPath, nil)
	waitFor(t, usual, "the old device stops", func() bool { return old.State().Replaced })
	time.Sleep(200 * time.Millisecond)
	if state := fresh.State(); state.Replaced || !state.Online {
		t.Errorf("the old device disturbed the new one: %+v", state)
	}
	id := a.Send(fresh.id, "to the new device")
	waitFor(t, usual, "the new device receives", func() bool { return a.status(id) == client.Delivered && len(fresh.got()) == 1 })

	// The user returns to the old device.
	old.Close()
	old = openPerson(t, 12, oldPath, nil)
	time.Sleep(200 * time.Millisecond)
	if state := old.State(); !state.Replaced || state.Online {
		t.Errorf("the old device forgot that it was replaced: %+v", state)
	}
	must(t, old.TakeOver())
	waitFor(t, usual, "the old device works again", func() bool { return old.Online() && fresh.State().Replaced })
	id = a.Send(old.id, "to the old device")
	waitFor(t, usual, "the old device receives", func() bool { return a.status(id) == client.Delivered })
}

func TestServerWithoutAnAccount(t *testing.T) {
	var exists atomic.Bool
	home := newServer(t, 1, func(c *node.Config) {
		c.Account = func(context.Context, network.ID) (bool, bool, error) { return exists.Load(), false, nil }
	})
	p := newPerson(t, 11, home)
	waitFor(t, usual, "the reason is known", func() bool {
		state := p.State()
		return len(state.Servers) == 1 && state.Servers[0].Problem == wire.CodeNoAccount && !state.Online
	})
	exists.Store(true)
	must(t, p.AddServer(home.relay)) // the user tries again after signing in
	waitFor(t, usual, "the user is attached", p.Online)
}

// TestUnconfirmedMessageIsRepeated covers a lost receipt: the recipient's
// answer never reaches the sender, who asks again.
func TestUnconfirmedMessageIsRepeated(t *testing.T) {
	home := newServer(t, 1, white())
	a := openPerson(t, 11, filepath.Join(t.TempDir(), "a.db"), func(c *client.Config) { c.Repeat = 700 * time.Millisecond })
	b := openPerson(t, 12, filepath.Join(t.TempDir(), "b.db"), nil)
	must(t, a.AddContact(b.id, ""))
	must(t, a.AddServer(home.relay))
	must(t, b.AddServer(home.relay)) // for b, a is a stranger: no receipt
	waitFor(t, usual, "both are online", func() bool { return a.Online() && b.Online() })
	id := a.Send(b.id, "hello")
	waitFor(t, usual, "b has the message", func() bool { return len(b.got()) == 1 })
	// The history is lost together with the receipt, as on a new device.
	must(t, b.RemoveContact(a.id))
	must(t, b.AddContact(a.id, ""))
	b.Send(a.id, "I am here") // a learns that b is online and still silent
	waitFor(t, usual, "the repetition is confirmed", func() bool { return a.status(id) == client.Delivered })
	if got := b.got(); len(got) != 1 {
		t.Errorf("b saw %q", got)
	}
}

// TestBlockedUserReturns shows what a user sees whom the owner of the server
// has blocked, and that nothing is lost when it was a mistake.
func TestBlockedUserReturns(t *testing.T) {
	home := newServer(t, 1, func(c *node.Config) { c.AllowLocal = true })
	ann, bob := newPerson(t, 11, home), newPerson(t, 12, home)
	problem := func() string {
		for _, s := range ann.State().Servers {
			if s.ID == home.relay.ID {
				return s.Problem
			}
		}
		return "no server"
	}
	ann.Send(bob.id, "before")
	waitFor(t, usual, "the first message", func() bool { return slices.Contains(bob.got(), "before") })
	if err := home.node.Load().BlockUser(ann.id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, usual, "the user is told", func() bool { return problem() == wire.CodeBanned })
	bob.Send(ann.id, "while blocked")
	time.Sleep(200 * time.Millisecond)
	if slices.Contains(ann.got(), "while blocked") {
		t.Error("a blocked user receives messages")
	}
	if _, err := home.node.Load().Unblock(node.BlockedUser, ann.id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*usual, "the message after unblocking", func() bool { return slices.Contains(ann.got(), "while blocked") })
	ann.Send(bob.id, "after")
	waitFor(t, usual, "the answer", func() bool { return slices.Contains(bob.got(), "after") })
}
