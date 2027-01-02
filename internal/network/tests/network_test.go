package tests

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
	"uniclog.io/sonoryx/internal/network/node"
	"uniclog.io/sonoryx/internal/network/wire"
)

var messages = flag.Int("messages", 200, "how many messages the test with failures sends")

func TestMain(m *testing.M) {
	flag.Parse()
	if !testing.Verbose() {
		log.SetOutput(io.Discard)
	}
	os.Exit(m.Run())
}

func key(n byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{n}, ed25519.SeedSize))
}

// server is a server of the network that can be stopped and started again at
// the same address with the same database.
type server struct {
	t      *testing.T
	config node.Config
	relay  network.Relay // through the proxy
	node   atomic.Pointer[node.Node]
	proxy  *proxy
}

func newServer(t *testing.T, n byte, change func(*node.Config)) *server {
	t.Helper()
	s := &server{t: t}
	https := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if current := s.node.Load(); current != nil {
			current.ServeHTTP(w, r)
			return
		}
		http.Error(w, "stopped", http.StatusServiceUnavailable)
	}))
	https.Config.ErrorLog = log.New(io.Discard, "", 0)
	https.StartTLS()
	t.Cleanup(https.Close)
	s.proxy = newProxy(t, https.Listener.Addr().String())
	addr := netip.MustParseAddrPort(s.proxy.listener.Addr().String())
	s.config = node.Config{
		Key: key(n), Port: addr.Port(), Quick: true, Discovery: true, Mailbox: true,
		StorePath: filepath.Join(t.TempDir(), "network.db"),
		Account:   func(context.Context, network.ID) (bool, bool, error) { return true, false, nil },
	}
	if change != nil {
		change(&s.config)
	}
	s.relay = network.Relay{Addr: addr.String(), ID: network.PublicID(s.config.Key)}
	s.start()
	t.Cleanup(s.stop)
	return s
}

func (s *server) start() {
	started, err := node.New(s.config)
	if err != nil {
		s.t.Errorf("start: %v", err)
		return
	}
	s.node.Store(started)
	started.Start()
}

func (s *server) stop() {
	if old := s.node.Swap(nil); old != nil {
		old.Close()
	}
}

// proxy lets a test break connections without a goodbye.
type proxy struct {
	listener net.Listener
	mu       sync.Mutex
	conns    map[net.Conn]bool
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{listener: listener, conns: map[net.Conn]bool{}}
	t.Cleanup(func() { listener.Close(); p.cut() })
	go func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				out, err := net.Dial("tcp", target)
				if err != nil {
					in.Close()
					return
				}
				p.mu.Lock()
				p.conns[in], p.conns[out] = true, true
				p.mu.Unlock()
				go func() { _, _ = io.Copy(out, in); out.Close(); in.Close() }()
				_, _ = io.Copy(in, out)
				out.Close()
				in.Close()
				p.mu.Lock()
				delete(p.conns, in)
				delete(p.conns, out)
				p.mu.Unlock()
			}()
		}
	}()
	return p
}

func (p *proxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for conn := range p.conns {
		conn.Close()
	}
}

// person is a user with a client. It notes what the client has told it.
type person struct {
	*client.Client
	t  *testing.T
	id network.ID

	mu       sync.Mutex
	texts    []string
	statuses map[network.NoteID]client.Status
}

func personID(t *testing.T, n byte) network.ID {
	t.Helper()
	keys, err := network.DeriveChatKeys(key(n).Seed())
	if err != nil {
		t.Fatal(err)
	}
	return keys.ID()
}

// newPerson is a user on a new device, attached to home. Users 11 and 12 are
// friends.
func newPerson(t *testing.T, n byte, home *server) *person {
	t.Helper()
	p := openPerson(t, n, filepath.Join(t.TempDir(), "friends.db"), nil)
	for _, friend := range []byte{11, 12} {
		if friend != n {
			if err := p.AddContact(personID(t, friend), ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := p.AddServer(home.relay); err != nil {
		t.Fatal(err)
	}
	return p
}

// openPerson starts the client of a device that may have worked before.
func openPerson(t *testing.T, n byte, path string, change func(*client.Config)) *person {
	t.Helper()
	p := &person{t: t, id: personID(t, n), statuses: map[network.NoteID]client.Status{}}
	config := client.Config{
		Account: key(n), Path: path, Pause: 20 * time.Millisecond,
		Event: func(event client.Event) {
			p.mu.Lock()
			defer p.mu.Unlock()
			switch {
			case event.Kind == client.EventMessage && !event.Note.Mine:
				p.texts = append(p.texts, event.Note.Text)
			case event.Kind == client.EventStatus:
				p.statuses[event.Note.ID] = event.Note.Status
			}
		},
		Log: func(text string) { log.Printf("client %d: %s", n, text) },
	}
	if change != nil {
		change(&config)
	}
	opened, err := client.Open(config)
	if err != nil {
		t.Fatal(err)
	}
	p.Client = opened
	t.Cleanup(p.Close)
	return p
}

func (p *person) Close() { _ = p.Client.Close() }

func (p *person) Send(to network.ID, text string) network.NoteID {
	note, err := p.Client.Send(to, text)
	if err != nil {
		p.t.Errorf("send: %v", err)
	}
	return note.ID
}

func (p *person) Online() bool { return p.State().Online }

// Mailboxes returns the servers that keep the mail, the user's own one first.
func (p *person) Mailboxes() (ids []network.ID) {
	for _, s := range p.State().Servers {
		if s.Mailbox {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

func (p *person) got() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.texts)
}

func (p *person) status(id network.NoteID) client.Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statuses[id]
}

func waitFor(t *testing.T, limit time.Duration, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const usual = 15 * time.Second

// waitWhileMoving waits until count reaches want. A busy computer may be slow,
// but the count must not stand still.
func waitWhileMoving(t *testing.T, want int, count func() int) {
	t.Helper()
	start, last, moved := time.Now(), -1, time.Now()
	for {
		now := count()
		if now >= want {
			t.Logf("everything is confirmed %v after the last message", time.Since(start).Round(100*time.Millisecond))
			return
		}
		if now != last {
			last, moved = now, time.Now()
		}
		if time.Since(moved) > 30*time.Second {
			t.Errorf("%d of %d are confirmed, and nothing changes", now, want)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// talk sends a text each way and waits until both are confirmed.
func talk(t *testing.T, a, b *person) {
	t.Helper()
	first, second := a.Send(b.id, "hello"), b.Send(a.id, "hello to you")
	waitFor(t, usual, "both messages are delivered", func() bool {
		return a.status(first) == client.Delivered && b.status(second) == client.Delivered
	})
	if got := b.got(); len(got) != 1 || got[0] != "hello" {
		t.Errorf("b got %q", got)
	}
	if got := a.got(); len(got) != 1 || got[0] != "hello to you" {
		t.Errorf("a got %q", got)
	}
}

func white(relays ...*server) func(*node.Config) {
	return func(c *node.Config) {
		c.AllowLocal = true
		for _, r := range relays {
			c.Relays = append(c.Relays, r.relay)
		}
	}
}

func TestTwoPeopleOnOneServer(t *testing.T) {
	home := newServer(t, 1, white())
	talk(t, newPerson(t, 11, home), newPerson(t, 12, home))
}

func TestThreeServers(t *testing.T) {
	r1 := newServer(t, 1, white())
	r2 := newServer(t, 2, white(r1))
	r3 := newServer(t, 3, white(r1))
	waitFor(t, usual, "the servers know each other", func() bool { return len(r2.node.Load().Peers()) >= 2 && len(r3.node.Load().Peers()) >= 2 })
	a, b := newPerson(t, 11, r2), newPerson(t, 12, r3)
	talk(t, a, b)

	// The recipient is offline.
	b.Close()
	id := a.Send(b.id, "while you were away")
	waitFor(t, usual, "the message is in a mailbox", func() bool { return a.status(id) == client.Sent })
	again := newPerson(t, 12, r3)
	waitFor(t, usual, "the message is received later", func() bool { return a.status(id) == client.Delivered })
	if got := again.got(); len(got) != 1 || got[0] != "while you were away" {
		t.Errorf("got %q", got)
	}
}

// chain is r1 – r2 – r3 – r4 – r5. Local addresses are refused, as private
// ones are on the internet, so every server stays with the relay it was given
// and cannot be reached otherwise.
func chain(t *testing.T, change func(i int, c *node.Config)) []*server {
	t.Helper()
	var servers []*server
	for i := range 5 {
		servers = append(servers, newServer(t, byte(i+1), func(c *node.Config) {
			if i > 0 {
				c.Relays = []network.Relay{servers[i-1].relay}
			}
			if change != nil {
				change(i, c)
			}
		}))
	}
	waitFor(t, usual, "the chain is connected", func() bool {
		for i, s := range servers {
			if want := 2 - boolInt(i == 0) - boolInt(i == 4); len(s.node.Load().Peers()) != want {
				return false
			}
		}
		return true
	})
	return servers
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestChainOfServers(t *testing.T) {
	servers := chain(t, nil)
	a, b := newPerson(t, 11, servers[0]), newPerson(t, 12, servers[4])
	talk(t, a, b)

	// The middle disappears for a while: the message waits at r1.
	servers[2].stop()
	id := a.Send(b.id, "through a break")
	time.Sleep(500 * time.Millisecond)
	if status := a.status(id); status == client.Sent || status == client.Delivered {
		t.Errorf("%s without a way", status)
	}
	servers[2].start()
	waitFor(t, usual, "the message arrives after the break", func() bool { return a.status(id) == client.Delivered })
	if got := b.got(); len(got) != 2 {
		t.Errorf("got %q", got)
	}
}

// TestGreyServersBehindWhiteOnes is the example of the protocol: r4 and r5
// cannot be reached, r5 sees only r4.
func TestGreyServersBehindWhiteOnes(t *testing.T) {
	servers := chain(t, func(i int, c *node.Config) {
		if i == 3 {
			c.AllowLocal, c.Port = true, 0 // it can reach others, not they it
		}
	})
	talk(t, newPerson(t, 11, servers[0]), newPerson(t, 12, servers[4]))
}

func TestOneMailboxIsDown(t *testing.T) {
	r1 := newServer(t, 1, white())
	r2 := newServer(t, 2, white(r1))
	r3 := newServer(t, 3, white(r1))
	servers := map[network.ID]*server{r1.relay.ID: r1, r2.relay.ID: r2, r3.relay.ID: r3}
	waitFor(t, usual, "the servers know each other", func() bool { return len(r2.node.Load().Peers()) >= 2 && len(r3.node.Load().Peers()) >= 2 })
	a := newPerson(t, 11, r1)
	b := newPerson(t, 12, r2)
	must(t, b.AddServer(r3.relay))
	waitFor(t, usual, "b has two mailboxes", func() bool { return len(b.Mailboxes()) == 2 })
	talk(t, a, b)

	// The home of b stops. The other mailbox still delivers.
	r2.stop()
	id := a.Send(b.id, "to the spare mailbox")
	if spare := b.Mailboxes()[1]; spare == a.Mailboxes()[0] {
		t.Log("the spare mailbox is the sender's own server")
	}
	waitFor(t, usual, "the message arrives by the spare mailbox", func() bool { return slices.Contains(b.got(), "to the spare mailbox") })

	// Both are down: the message waits, unless the sender's server is one.
	if spare := servers[b.Mailboxes()[1]]; spare != r1 {
		spare.stop()
		late := a.Send(b.id, "to nobody")
		time.Sleep(300 * time.Millisecond)
		if status := a.status(late); status == client.Sent {
			t.Error("sent to nobody")
		}
		spare.start()
	}
	r2.start()
	waitFor(t, usual, "the receipt comes when the home is back", func() bool { return a.status(id) == client.Delivered })
	time.Sleep(300 * time.Millisecond) // the second copy arrives too
	if got := b.got(); len(got) != len(slices.Compact(slices.Sorted(slices.Values(got)))) {
		t.Errorf("a message is shown twice: %q", got)
	}
}

func TestRecipientMovesToAnotherServer(t *testing.T) {
	alone := func(relays ...*server) func(*node.Config) {
		return func(c *node.Config) {
			for _, r := range relays {
				c.Relays = append(c.Relays, r.relay)
			}
		}
	}
	r1 := newServer(t, 1, alone())
	r2 := newServer(t, 2, alone(r1))
	r3 := newServer(t, 3, alone(r1))
	a, b := newPerson(t, 11, r1), newPerson(t, 12, r2)
	talk(t, a, b)
	b.Close()
	moved := newPerson(t, 12, r3)
	waitFor(t, usual, "the new record is published", func() bool { return moved.Online() })
	// r1 still has the old address in its table, and r2 has the old record.
	// The user has not told r2, as happens when it is lost.
	r2.stop()
	id := a.Send(b.id, "to the new place")
	waitFor(t, usual, "the message finds the new server", func() bool { return a.status(id) == client.Delivered })
	if got := moved.got(); len(got) != 1 {
		t.Errorf("got %q", got)
	}
}

func TestTwoDevicesReceiveLiveMail(t *testing.T) {
	home := newServer(t, 1, white())
	first, second := newPerson(t, 11, home), newPerson(t, 11, home)
	sender := newPerson(t, 12, home)
	waitFor(t, usual, "both devices and sender online", func() bool {
		return first.Online() && second.Online() && sender.Online()
	})
	id := sender.Send(first.id, "live")
	waitFor(t, usual, "both devices receive once", func() bool {
		return sender.status(id) == client.Delivered && len(first.got()) == 1 && len(second.got()) == 1
	})
	reply := first.Send(sender.id, "from first")
	waitFor(t, usual, "reply delivered", func() bool { return first.status(reply) == client.Delivered })
	if got := texts(t, second, sender.id); !slices.Equal(got, []string{"live"}) {
		t.Fatalf("the second device inherited outgoing history: %q", got)
	}
	second.Close()
	id = sender.Send(first.id, "while offline")
	waitFor(t, usual, "remaining device receives", func() bool {
		return sender.status(id) == client.Delivered && len(first.got()) == 2
	})
	third := newPerson(t, 11, home)
	waitFor(t, usual, "new device online", third.Online)
	id = sender.Send(first.id, "after reconnect")
	waitFor(t, usual, "live delivery resumes", func() bool {
		return sender.status(id) == client.Delivered && len(first.got()) == 3 && len(third.got()) == 1
	})
	if !slices.Equal(third.got(), []string{"after reconnect"}) {
		t.Fatalf("unexpected replay: %q", third.got())
	}
}

func TestDeviceLimitAndIndependentDisconnect(t *testing.T) {
	home := newServer(t, 1, white())
	var devices []*person
	for range 4 {
		p := newPerson(t, 11, home)
		waitFor(t, usual, "device online", p.Online)
		devices = append(devices, p)
	}
	extra := newPerson(t, 11, home)
	waitFor(t, usual, "device limit", func() bool {
		state := extra.State()
		return len(state.Servers) == 1 && state.Servers[0].Problem == wire.CodeFull
	})
	devices[0].Close()
	waitFor(t, usual, "slot released", extra.Online)
	for _, p := range devices[1:] {
		if !p.Online() || p.State().Replaced {
			t.Fatal("disconnect affected another device")
		}
	}
}

func TestLegacySessionDoesNotDisplaceNewClients(t *testing.T) {
	home := newServer(t, 1, white())
	p := newPerson(t, 11, home)
	waitFor(t, usual, "current device online", p.Online)
	keys, err := network.DeriveChatKeys(key(11).Seed())
	must(t, err)
	legacy, err := client.Dial(t.Context(), home.relay, keys, 0, client.Events{})
	must(t, err)
	defer legacy.Close()
	next, err := client.Dial(t.Context(), home.relay, keys, 0, client.Events{})
	must(t, err)
	defer next.Close()
	select {
	case <-legacy.Done():
	case <-time.After(usual):
		t.Fatal("legacy connection did not yield")
	}
	if !p.Online() || p.State().Replaced {
		t.Fatal("a legacy connection displaced a current device")
	}
}

// TestRandomFailures sends messages both ways while servers restart and
// connections break. None may be lost or shown twice.
func TestRandomFailures(t *testing.T) {
	random := rand.New(rand.NewPCG(5, 6))
	r1 := newServer(t, 1, white())
	servers := []*server{r1, newServer(t, 2, white(r1)), newServer(t, 3, white(r1))}
	a, b := newPerson(t, 11, servers[1]), newPerson(t, 12, servers[2])
	waitFor(t, usual, "both are online", func() bool { return a.Online() && b.Online() })

	stop, restarts, cuts := make(chan struct{}), 0, 0
	var trouble sync.WaitGroup
	trouble.Go(func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Duration(random.IntN(150)) * time.Millisecond):
			}
			s := servers[random.IntN(len(servers))]
			if random.IntN(3) == 0 {
				s.stop()
				time.Sleep(time.Duration(random.IntN(200)) * time.Millisecond)
				s.start()
				restarts++
			} else {
				s.proxy.cut()
				cuts++
			}
		}
	})
	var ids [2][]network.NoteID
	for i := range *messages {
		ids[0] = append(ids[0], a.Send(b.id, fmt.Sprintf("a%d", i)))
		ids[1] = append(ids[1], b.Send(a.id, fmt.Sprintf("b%d", i)))
		time.Sleep(10 * time.Millisecond)
	}
	close(stop)
	trouble.Wait()
	t.Logf("%d messages each way, %d restarts, %d breaks", *messages, restarts, cuts)
	count := func(p *person, ids []network.NoteID) (delivered int) {
		for _, id := range ids {
			if p.status(id) == client.Delivered {
				delivered++
			}
		}
		return delivered
	}
	waitWhileMoving(t, 2**messages, func() int { return count(a, ids[0]) + count(b, ids[1]) })
	for name, p := range map[string]*person{"a": b, "b": a} {
		got := p.got()
		seen := map[string]int{}
		for _, text := range got {
			seen[text]++
		}
		for i := range *messages {
			if n := seen[fmt.Sprintf("%s%d", name, i)]; n != 1 {
				t.Errorf("message %s%d was shown %d times", name, i, n)
			}
		}
	}
	if got := count(a, ids[0]) + count(b, ids[1]); got != 2**messages {
		t.Errorf("%d of %d are confirmed", got, 2**messages)
	}
}

func TestAttachNeedsAnAccount(t *testing.T) {
	var exists, banned atomic.Bool
	home := newServer(t, 1, func(c *node.Config) {
		c.Account = func(context.Context, network.ID) (bool, bool, error) { return exists.Load(), banned.Load(), nil }
	})
	dial := func(n byte) (*client.Conn, *network.ChatKeys) {
		t.Helper()
		keys, _ := network.DeriveChatKeys(key(n).Seed())
		conn, err := client.Dial(t.Context(), home.relay, keys, 0, client.Events{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(conn.Close)
		return conn, keys
	}
	conn, keys := dial(11)
	refused := func(what, code string, err error) {
		t.Helper()
		if !client.IsCode(err, code) {
			t.Errorf("%s: %v, want %s", what, err, code)
		}
	}
	_, err := conn.Attach(t.Context(), key(11))
	refused("no account", wire.CodeNoAccount, err)
	_, _, err = conn.Resolve(t.Context(), keys.ID(), false)
	refused("a search before attaching", wire.CodeNotAttached, err)
	_, err = conn.Send(t.Context(), wire.Send{To: keys.ID()})
	refused("a message before attaching", wire.CodeNotAttached, err)
	now := time.Now()
	record := func(version int64) network.Signed {
		signed, err := network.SignUser(keys, network.User{
			Discovery: []network.ID{home.relay.ID}, Mailbox: []network.ID{home.relay.ID}, Version: version,
			Since: now.UnixMilli(), Issued: now.UnixMilli(), Expires: now.Add(time.Hour).UnixMilli(),
		}, now)
		if err != nil {
			t.Fatal(err)
		}
		return signed
	}
	refused("a record before attaching", wire.CodeNotAttached, conn.Publish(t.Context(), record(1)))

	exists.Store(true)
	banned.Store(true)
	_, err = conn.Attach(t.Context(), key(11))
	refused("a banned account", wire.CodeBanned, err)
	banned.Store(false)
	ticket, err := conn.Attach(t.Context(), key(11))
	if err != nil {
		t.Fatal(err)
	}
	banned.Store(true)
	if _, err = conn.Attach(t.Context(), key(11)); err != nil {
		t.Errorf("a ban cut off an attached user: %v", err)
	}
	if err := conn.Publish(t.Context(), record(5)); err != nil {
		t.Error(err)
	}
	if err := conn.Publish(t.Context(), record(5)); err != nil {
		t.Errorf("the same record again: %v", err)
	}
	err = conn.Publish(t.Context(), record(4))
	refused("an old record", wire.CodeOldRecord, err)
	var problem *wire.Error
	if !errors.As(err, &problem) || problem.Record == nil {
		t.Error("the newer record did not come with the refusal")
	}

	// Someone else cannot use the ticket.
	thief, _ := dial(12)
	_, err = thief.OpenMailbox(t.Context(), ticket)
	refused("a stolen ticket", wire.CodeRefused, err)
	old, err := network.SignTicket(home.config.Key, network.Ticket{User: keys.ID(), Issued: now.Add(-2 * time.Hour).UnixMilli(), Expires: now.Add(-time.Hour).UnixMilli()}, now.Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.OpenMailbox(t.Context(), old)
	refused("an old ticket", wire.CodeTicketExpired, err)

	// The account is deleted: the attachment goes with it.
	exists.Store(false)
	conn.Close()
	conn, _ = dial(11)
	if conn.Ready.Attached {
		t.Error("attached without an account")
	}
}

func TestClientChecksTheServer(t *testing.T) {
	home := newServer(t, 1, nil)
	keys, _ := network.DeriveChatKeys(key(11).Seed())
	wrong := network.Relay{Addr: home.relay.Addr, ID: network.PublicID(key(9))}
	if conn, err := client.Dial(t.Context(), wrong, keys, 0, client.Events{}); err == nil || !strings.Contains(err.Error(), "did not prove") {
		if err == nil {
			conn.Close()
		}
		t.Errorf("another server was accepted: %v", err)
	}
}

// TestUnconfirmedMailComesAgain covers a break between a message and its ack.
func TestUnconfirmedMailComesAgain(t *testing.T) {
	home := newServer(t, 1, white())
	a, b := newPerson(t, 11, home), newPerson(t, 12, home)
	waitFor(t, usual, "both are online", func() bool { return a.Online() && b.Online() })
	b.Close()
	for i := range 45 { // more than two windows
		a.Send(b.id, fmt.Sprint(i))
	}
	keys, _ := network.DeriveChatKeys(key(12).Seed())
	receive := func(ack bool, want int) []network.MsgID {
		t.Helper()
		var mu sync.Mutex
		var got []network.MsgID
		conn, err := client.Dial(t.Context(), home.relay, keys, 0, client.Events{Mail: func(c *client.Conn, m wire.Mail) {
			if ack {
				if err := c.Ack(m.Msg); err != nil {
					t.Errorf("ack: %v", err)
				}
			}
			mu.Lock()
			got = append(got, m.Msg)
			mu.Unlock()
		}})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err := conn.StartMail(); err != nil {
			t.Fatal(err)
		}
		count := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
		waitFor(t, usual, fmt.Sprintf("%d messages", want), func() bool { return count() >= want })
		// The node processes commands in order. Wait for a reply after the
		// last Ack before replacing this connection, even on a slow disk.
		ctx, cancel := context.WithTimeout(t.Context(), usual)
		defer cancel()
		if _, err := conn.Servers(ctx); err != nil {
			t.Fatal(err)
		}
		if !ack || want == 0 {
			time.Sleep(200 * time.Millisecond) // watch for unexpected deliveries
		}
		if n := count(); n != want {
			t.Errorf("got %d messages, want %d", n, want)
		}
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
	first := receive(false, 20)
	all := receive(true, 45)
	if !slices.Equal(first, all[:20]) {
		t.Error("the same messages did not come again")
	}
	receive(true, 0)
}
