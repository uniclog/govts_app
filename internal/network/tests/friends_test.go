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

func TestCallOnTwoDevices(t *testing.T) {
	for _, decision := range []string{"accepted", "declined"} {
		t.Run(decision, func(t *testing.T) {
			home := newServer(t, 1, white())
			caller, first, second := newPerson(t, 11, home), newPerson(t, 12, home), newPerson(t, 12, home)
			waitFor(t, usual, "all online", func() bool { return caller.Online() && first.Online() && second.Online() })
			call := network.Call{ID: network.NewNoteID(), Server: home.relay.ID, Address: "127.0.0.1:9000", Expires: time.Now().Add(network.CallLifetime).UnixMilli(), State: "ringing"}
			_, err := caller.InviteCall(first.id, call)
			must(t, err)
			waitFor(t, usual, "both invited", func() bool { return len(first.got()) == 1 && len(second.got()) == 1 })
			history, err := first.History(caller.id, 0, 10)
			must(t, err)
			must(t, first.UpdateCall(history[0].Number, decision))
			otherState := decision
			if decision == "accepted" {
				otherState = "answeredElsewhere"
			}
			waitFor(t, usual, "the other device stops ringing", func() bool {
				notes, err := second.History(caller.id, 0, 10)
				if err != nil || len(notes) != 1 {
					return false
				}
				updated, err := network.ParseCall(notes[0].Text)
				return err == nil && updated.State == otherState
			})
			if decision == "accepted" {
				notes, err := second.History(caller.id, 0, 10)
				must(t, err)
				must(t, second.UpdateCall(notes[0].Number, "cancelled"))
			}
			waitFor(t, usual, "caller sees the decision", func() bool {
				notes, err := caller.History(first.id, 0, 10)
				if err != nil || len(notes) != 1 {
					return false
				}
				updated, err := network.ParseCall(notes[0].Text)
				return err == nil && updated.State == decision
			})
		})
	}
}

func TestCallDeliveryAndDecline(t *testing.T) {
	home := newServer(t, 1, white())
	a, b := newPerson(t, 11, home), newPerson(t, 12, home)
	waitFor(t, usual, "both clients online", func() bool { return a.Online() && b.Online() })
	call := network.Call{ID: network.NewNoteID(), Server: home.relay.ID, Address: "127.0.0.1:9000", Expires: time.Now().Add(network.CallLifetime).UnixMilli(), State: "ringing"}
	note, err := a.InviteCall(b.id, call)
	must(t, err)
	waitFor(t, usual, "invitation delivered", func() bool { return a.status(note.ID) == client.Delivered })
	history, err := b.History(a.id, 0, 10)
	must(t, err)
	if len(history) != 1 || history[0].Type != network.MessageCall {
		t.Fatalf("unexpected invitation history: %v", history)
	}
	must(t, b.UpdateCall(history[0].Number, "declined"))
	waitFor(t, usual, "decline applied to original invitation", func() bool {
		notes, err := a.History(b.id, 0, 10)
		must(t, err)
		if len(notes) != 1 {
			return false
		}
		updated, err := network.ParseCall(notes[0].Text)
		return err == nil && updated.ID == call.ID && updated.State == "declined"
	})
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

func TestFullAccountRecordRejectsAdditionalRegistration(t *testing.T) {
	home, extra := newServer(t, 1, white()), newServer(t, 250, white())
	keys, err := network.DeriveChatKeys(key(11).Seed())
	must(t, err)
	conn, err := client.Dial(t.Context(), home.relay, keys, 0, client.Events{})
	must(t, err)
	defer conn.Close()
	ticket, err := conn.Attach(t.Context(), key(11))
	must(t, err)
	_, err = conn.OpenMailbox(t.Context(), ticket)
	must(t, err)
	// Simulate other devices' registrations without starting dozens of nodes.
	now := time.Now()
	record := network.User{Version: now.UnixMilli(), Since: now.UnixMilli(), Issued: now.UnixMilli(), Expires: now.Add(time.Hour).UnixMilli()}
	var published network.Signed
	for i := 1; i < 100; i++ {
		id := network.PublicID(key(byte(i)))
		record.Discovery = append(record.Discovery, id)
		record.Mailbox = append(record.Mailbox, id)
		next, err := network.SignUser(keys, record, now)
		if errors.Is(err, network.ErrRecordTooLarge) {
			break
		}
		must(t, err)
		published = next
	}
	must(t, conn.Publish(t.Context(), published))
	conn.Close()
	p := newPerson(t, 11, home)
	waitFor(t, usual, "original server online", p.Online)
	ctx, cancel := context.WithTimeout(t.Context(), usual)
	defer cancel()
	if err := p.Register(ctx, extra.relay); !errors.Is(err, client.ErrRegister) || err.Error() != "registration failed: record_too_large" {
		t.Fatalf("registration: %v", err)
	}
	state := p.State()
	if !state.Online || len(state.Servers) != 1 || !state.Servers[0].Mailbox || state.Servers[0].ID != home.relay.ID {
		t.Fatalf("original server changed: %+v", state)
	}
	waitFor(t, usual, "extra mailbox withdrawn", func() bool {
		users, err := extra.node.Load().Users()
		return err == nil && len(users) == 0
	})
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

// Two devices of one account may choose different servers. The account record
// then names all of them, and every connection keeps working.
func TestDevicesWithDifferentServers(t *testing.T) {
	home := newServer(t, 1, white())
	first := newPerson(t, 11, home)
	waitFor(t, usual, "first online", first.Online)
	second := newPerson(t, 11, home)
	waitFor(t, usual, "second online", second.Online)
	for n := byte(2); n <= 5; n++ {
		person := first
		if n > 3 {
			person = second
		}
		must(t, person.Register(t.Context(), newServer(t, n, white(home)).relay))
	}
	allWork := func(p *person) bool {
		state := p.State()
		for _, s := range state.Servers {
			if !s.Online || !s.Mailbox {
				return false
			}
		}
		return len(state.Servers) == 3 && !state.Replaced
	}
	waitFor(t, usual, "every mailbox is in the record", func() bool {
		found, err := home.node.Load().Resolve(t.Context(), first.id, false)
		return err == nil && len(found.User.Discovery) == 5 && len(found.User.Mailbox) == 5
	})
	if !allWork(first) || !allWork(second) {
		t.Fatalf("first %+v, second %+v", first.State(), second.State())
	}
}

func TestRemovingSharedServerKeepsOtherDeviceOnline(t *testing.T) {
	home := newServer(t, 1, white())
	spare := newServer(t, 2, white(home))
	first, second := newPerson(t, 11, home), newPerson(t, 11, home)
	sender := newPerson(t, 12, home)
	waitFor(t, usual, "both clients online", func() bool {
		return first.Online() && second.Online() && sender.Online()
	})
	must(t, first.Register(t.Context(), spare.relay))
	must(t, first.RemoveServer(home.relay.ID))
	waitFor(t, usual, "only spare selected", func() bool {
		state := first.State()
		return len(state.Servers) == 1 && state.Servers[0].ID == spare.relay.ID && state.Servers[0].Online
	})
	id := sender.Send(second.id, "still online")
	waitFor(t, usual, "remaining device receives", func() bool {
		return sender.status(id) == client.Delivered && len(second.got()) == 1
	})
	if !second.Online() || !second.State().Servers[0].Mailbox {
		t.Fatal("shared mailbox was closed")
	}
}

// TestRestoredCopy brings the same key online on a second device without
// copying the local history or displacing the first one.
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
	waitFor(t, usual, "both devices online", func() bool { return old.Online() && fresh.Online() })
	id := a.Send(fresh.id, "to both devices")
	waitFor(t, usual, "both receive", func() bool {
		return a.status(id) == client.Delivered && len(fresh.got()) == 1 && len(old.got()) == 1
	})
	if old.State().Replaced || fresh.State().Replaced {
		t.Fatal("a device was displaced")
	}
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
	other := newPerson(t, 11, home)
	waitFor(t, usual, "both devices online", func() bool { return ann.Online() && other.Online() })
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
	waitFor(t, usual, "both devices are told", func() bool {
		state := other.State()
		return problem() == wire.CodeBanned && !state.Online && len(state.Servers) == 1 && state.Servers[0].Problem == wire.CodeBanned
	})
	bob.Send(ann.id, "while blocked")
	time.Sleep(200 * time.Millisecond)
	if slices.Contains(ann.got(), "while blocked") || slices.Contains(other.got(), "while blocked") {
		t.Error("a blocked user receives messages")
	}
	if _, err := home.node.Load().Unblock(node.BlockedUser, ann.id); err != nil {
		t.Fatal(err)
	}
	// Either device can reconnect and acknowledge the queued letter first.
	waitFor(t, 2*usual, "the message after unblocking", func() bool {
		return slices.Contains(ann.got(), "while blocked") || slices.Contains(other.got(), "while blocked")
	})
	waitFor(t, usual, "both devices recover", func() bool { return ann.Online() && other.Online() })
	ann.Send(bob.id, "after")
	waitFor(t, usual, "the answer", func() bool { return slices.Contains(bob.got(), "after") })
}
