package client

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// Status is what a sender sees next to a message.
type Status string

const (
	Waiting   Status = "waiting"   // here or in the queue of the first server
	Sent      Status = "sent"      // a mailbox of the recipient has it
	Delivered Status = "delivered" // the recipient has confirmed it
	Failed    Status = "failed"
)

// Config is a user and where the user's data is.
type Config struct {
	// Account is the key of the user's accounts on servers. The chat key is
	// derived from it.
	Account ed25519.PrivateKey
	// Path is the file of friends.db.
	Path string
	// Event is told about every change after it is saved, from one goroutine.
	Event func(Event)
	Log   func(string)
	// AllowLocal lets a mailbox have a private address, for tests.
	AllowLocal bool

	// Zero times mean the usual ones; tests make them shorter.
	Pause  time.Duration // the shortest one between attempts to connect
	Repeat time.Duration // when to send again a message without a receipt
	Lost   time.Duration // when to replace a mailbox that does not answer
}

// EventKind tells what has changed.
type EventKind string

const (
	EventMessage  EventKind = "message"  // a new message in the history
	EventStatus   EventKind = "status"   // the status of the user's own message
	EventReaction EventKind = "reaction" // the reactions to a message
	EventFiles    EventKind = "files"    // transfers of files
	EventContacts EventKind = "contacts" // people, their names or a history
	EventState    EventKind = "state"    // the connections
)

// Event is a change. Note belongs to EventMessage, EventStatus and EventReaction.
type Event struct {
	Kind EventKind
	Peer network.ID
	Note *Note
}

// Client keeps contacts and history, the connections to the user's servers,
// sends messages and receives them. Everything survives a restart.
type Client struct {
	config Config
	keys   *network.ChatKeys
	store  *store
	ctx    context.Context
	cancel context.CancelFunc
	all    sync.WaitGroup

	sending chan struct{} // wakes the queue
	spare   chan struct{} // wakes the search for a mailbox
	told    chan struct{} // wakes the events

	mailMu   sync.Mutex // messages from several servers are handled in turn
	recordMu sync.Mutex // one change of the servers or the record at a time

	mu       sync.Mutex
	servers  map[network.ID]server
	visits   map[network.ID]chan struct{} // full while there is a connection to the server
	links    map[network.ID]*link
	record   network.User
	signed   network.Signed
	former   []network.ID // mailboxes of the record that this device found on a server
	replaced bool
	events   []Event
	accepted map[int64]*Conn          // the server connection that took a message
	resting  map[network.ID]rest      // people whose messages wait after an error
	busy     map[network.ID]bool      // people whose messages are being sent
	limited  map[bool]time.Time       // until when the server takes no receipts or texts
	avoided  map[network.ID]time.Time // servers that refused a mailbox
}

// Open opens the user's data and starts to connect.
func Open(config Config) (*Client, error) {
	if len(config.Account) != ed25519.PrivateKeySize {
		return nil, errors.New("no account key")
	}
	keys, err := network.DeriveChatKeys(config.Account.Seed())
	if err != nil {
		return nil, err
	}
	config.Pause = usual(config.Pause, time.Second)
	config.Repeat = usual(config.Repeat, 24*time.Hour)
	config.Lost = usual(config.Lost, 24*time.Hour)
	if config.Log == nil {
		config.Log = func(string) {}
	}
	store, err := openStore(config.Path, keys.ID())
	if err != nil {
		return nil, err
	}
	c := &Client{
		config: config, keys: keys, store: store,
		sending: make(chan struct{}, 1), spare: make(chan struct{}, 1), told: make(chan struct{}, 1),
		servers: map[network.ID]server{}, visits: map[network.ID]chan struct{}{}, links: map[network.ID]*link{}, accepted: map[int64]*Conn{},
		resting: map[network.ID]rest{}, busy: map[network.ID]bool{}, limited: map[bool]time.Time{}, avoided: map[network.ID]time.Time{},
	}
	if err := c.load(); err != nil {
		_ = store.close()
		return nil, fmt.Errorf("contacts database: %w", err)
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.all.Go(c.runEvents)
	c.all.Go(c.runSender)
	c.all.Go(c.runSpare)
	c.reconcile()
	return c, nil
}

func usual(value, otherwise time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return otherwise
}

func (c *Client) load() error {
	servers, err := c.store.servers()
	if err != nil {
		return err
	}
	for _, s := range servers {
		c.servers[s.ID] = s
	}
	if c.signed, err = c.store.ownRecord(); err != nil {
		return err
	}
	if c.record, err = readRecord(c.signed); err != nil {
		return err
	}
	replaced, err := getMeta(c.store.db, metaReplaced)
	c.replaced = replaced != nil
	return err
}

// Close stops everything. What was not sent leaves after the next Open.
func (c *Client) Close() error {
	c.cancel()
	c.all.Wait()
	return c.store.close()
}

// ID is the user's own key.
func (c *Client) ID() network.ID { return c.keys.ID() }

func wake(signal chan struct{}) {
	select {
	case signal <- struct{}{}:
	default:
	}
}

func (c *Client) sleep(d time.Duration, woken <-chan struct{}) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-woken:
	case <-c.ctx.Done():
		return false
	}
	return true
}

func (c *Client) tell(event Event) {
	if c.config.Event == nil {
		return
	}
	c.mu.Lock()
	c.events = append(c.events, event)
	c.mu.Unlock()
	wake(c.told)
}

func (c *Client) tellStatus(notes ...Note) {
	for _, note := range notes {
		if note.Type == network.MessageReaction {
			continue // the person sees only the reaction itself
		}
		c.tell(Event{Kind: EventStatus, Peer: note.Peer, Note: &note})
	}
}

// runEvents keeps the caller's code apart from the connections: it may take
// its time and call the client.
func (c *Client) runEvents() {
	for {
		c.mu.Lock()
		events := c.events
		c.events = nil
		c.mu.Unlock()
		for _, event := range events {
			c.config.Event(event)
		}
		select {
		case <-c.told:
		case <-c.ctx.Done():
			return
		}
	}
}

// Name is what the user calls themselves in messages.
func (c *Client) Name() (string, error) {
	name, err := getMeta(c.store.db, metaName)
	return string(name), err
}

func (c *Client) SetName(name string) error {
	if err := network.CheckName(name); err != nil {
		return err
	}
	return setMeta(c.store.db, metaName, []byte(name))
}

// Contacts returns friends, requests and blocked people.
func (c *Client) Contacts() ([]Contact, error) { return c.store.contacts() }

// ErrOffline means that none of the user's servers works now.
var ErrOffline = errors.New("there is no connection to your server")

// ErrOwnKey means the user has entered their own contact.
var ErrOwnKey = errors.New("this is your own contact")

// AddContact adds a friend, accepts a request or unblocks. An empty name
// leaves the one the contact has.
func (c *Client) AddContact(key network.ID, name string) error {
	return c.AddContactWithUnblock(key, name, true)
}

// AddContactWithUnblock lets invitation handlers preserve an explicit block.
func (c *Client) AddContactWithUnblock(key network.ID, name string, allowUnblock bool) error {
	if key == c.ID() {
		return ErrOwnKey
	}
	if key.IsZero() {
		return ErrNoContact
	}
	if err := network.CheckName(name); err != nil {
		return err
	}
	return c.changePeople(key, c.store.acceptFriend(key, name, time.Now(), allowUnblock))
}

func (c *Client) changePeople(key network.ID, err error) error {
	if err != nil {
		return err
	}
	c.tell(Event{Kind: EventContacts, Peer: key})
	wake(c.sending)
	return nil
}

func (c *Client) RenameContact(key network.ID, name string) error {
	if err := network.CheckName(name); err != nil {
		return err
	}
	return c.changePeople(key, c.store.rename(key, name))
}

// RemoveContact forgets a friend or declines a request, with the history.
func (c *Client) RemoveContact(key network.ID) error {
	return c.changePeople(key, c.store.removePerson(key))
}

// Block drops everything the person sends from now on. They are not told.
func (c *Client) Block(key network.ID) error {
	if key == c.ID() || key.IsZero() {
		return ErrNoContact
	}
	return c.changePeople(key, c.store.block(key, time.Now()))
}

func (c *Client) Unblock(key network.ID) error { return c.changePeople(key, c.store.unblock(key)) }

// History returns up to limit messages before the one with this number, the
// newest first. Zero starts from the end.
func (c *Client) History(peer network.ID, before int64, limit int) ([]Note, error) {
	return c.store.history(peer, before, limit)
}

func (c *Client) MarkRead(peer network.ID) error {
	return c.MarkReadThrough(peer, math.MaxInt64)
}

func (c *Client) Contact(peer network.ID) (Contact, error) {
	all, err := loadContacts(c.store.db, &peer)
	if err != nil || len(all) == 0 {
		return Contact{Key: peer}, err
	}
	return all[0], nil
}

func (c *Client) ByNumber(peer network.ID, cursor int64, forward bool, limit int) ([]Note, error) {
	return c.store.byNumber(peer, cursor, forward, limit)
}

func (c *Client) MarkReadThrough(peer network.ID, through int64) error {
	changed, err := c.store.markRead(peer, through)
	if err != nil || !changed {
		return err
	}
	return c.changePeople(peer, nil)
}

// DeleteMessage removes a message from this device. One that has not left yet
// is not sent.
func (c *Client) DeleteMessage(number int64) error {
	note, err := c.store.deleteNote(number)
	return c.changePeople(note.Peer, err)
}

func (c *Client) DeleteHistory(peer network.ID) error {
	return c.changePeople(peer, c.store.deleteHistory(peer))
}

// React puts an emoji on a message or takes the user's own one back.
func (c *Client) React(number int64, emoji string, on bool) (Note, error) {
	if _, known := domain.ChatReactionCode(emoji); !known {
		return Note{}, errors.New("there is no such reaction")
	}
	note, err := c.store.react(number, emoji, on, time.Now())
	if err == nil {
		c.tell(Event{Kind: EventReaction, Peer: note.Peer, Note: &note})
		wake(c.sending)
	}
	return note, err
}

// Send saves a message to a friend and sends it when it can.
func (c *Client) Send(to network.ID, text string, files ...network.File) (Note, error) {
	note, _, err := c.SendOnce(to, SendRequest{Text: text}, files...)
	return note, err
}

func (c *Client) SentByClient(to network.ID, req SendRequest) (Note, error) {
	return c.store.sentByClient(c.store.db, to, req)
}

// SendOnce reports whether the message was created by this request.
func (c *Client) SendOnce(to network.ID, req SendRequest, files ...network.File) (Note, bool, error) {
	if len(req.ClientID) > 128 {
		return Note{}, false, errors.New("invalid client message ID")
	}
	if err := network.CheckContent(req.Text, files); err != nil {
		return Note{}, false, err
	}
	note, created, err := c.store.addTextOnce(to, req, files, time.Now())
	if err == nil && created {
		c.tell(Event{Kind: EventMessage, Peer: to, Note: &note})
		wake(c.sending)
	}
	return note, created, err
}

// Resend tries a failed message once more.
func (c *Client) Resend(number int64) error {
	note, err := c.store.again(number, time.Now())
	if err == nil {
		c.tellStatus(note)
		wake(c.sending)
	}
	return err
}

// ServerState is one of the user's servers as the user sees it.
type ServerState struct {
	network.Relay
	Home    bool // the user has chosen it
	Mailbox bool // it keeps the user's mail
	Online  bool
	// Problem is a code such as wire.CodeNoAccount, or the text of an error.
	// It is empty while the server works.
	Problem string
}

// State is the user's place in the network.
type State struct {
	// Online means that messages can be sent now.
	Online bool
	// Replaced means that the key works on another device and this one has
	// stopped. TakeOver returns it here.
	Replaced bool
	// Mailboxes is how many servers keep the mail; one means no spare.
	Mailboxes int
	Servers   []ServerState
}

func (c *Client) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	state := State{Online: c.homeConn() != nil, Replaced: c.replaced}
	for _, s := range sortedServers(c.servers) {
		if s.home == 0 && !s.mailbox {
			continue
		}
		view := ServerState{Relay: s.Relay, Home: s.home > 0, Mailbox: s.mailbox}
		if l := c.links[s.ID]; l != nil {
			view.Online, view.Problem = l.conn != nil, l.problem
		}
		if s.mailbox {
			state.Mailboxes++
		}
		state.Servers = append(state.Servers, view)
	}
	return state
}

// AddServer attaches the user to one more server, up to
// network.MaxUserDiscovery. The account must already exist there. Adding a
// server again changes its address and tries to connect at once.
func (c *Client) AddServer(relay network.Relay) error {
	if relay.ID.IsZero() || relay.Addr == "" {
		return errors.New("a server needs an address and a key")
	}
	return c.changeServers(func(servers map[network.ID]server) error {
		s := servers[relay.ID]
		moved := s.Addr != relay.Addr
		s.Relay = relay
		if s.home == 0 {
			homes := 0
			for _, other := range servers {
				if other.home > 0 {
					homes++
				}
				s.home = max(s.home, other.home)
			}
			if homes >= network.MaxUserDiscovery {
				return fmt.Errorf("the user already has %d servers", homes)
			}
			s.home++
		}
		servers[relay.ID] = s
		if l := c.links[relay.ID]; l != nil {
			if moved && l.conn != nil {
				l.conn.cancel(errors.New("the server has another address"))
			}
			l.problem = "" // it is about the previous attempt
			wake(l.woken)
		}
		return nil
	})
}

// RemoveServer leaves a server. Its mailbox is still checked for a while:
// there may be messages from those who have not learnt the new address.
func (c *Client) RemoveServer(id network.ID) error {
	err := c.changeServers(func(servers map[network.ID]server) error {
		s, ok := servers[id]
		if !ok || s.home == 0 {
			return errors.New("the user is not attached to this server")
		}
		if s.attached() || s.mailbox {
			s.until = max(s.until, time.Now().Add(network.TicketTTL).UnixMilli())
		}
		s.home, s.mailbox = 0, false
		servers[id] = s
		return nil
	})
	if err != nil {
		return err
	}
	c.mu.Lock()
	for _, l := range c.links {
		wake(l.woken) // another server may take the mailbox
	}
	c.mu.Unlock()
	return c.updateRecord()
}

// TakeOver makes this the device where the key works.
func (c *Client) TakeOver() error {
	c.recordMu.Lock()
	err := c.store.tx(func(tx *sql.Tx) error {
		if err := setMeta(tx, metaReplaced, nil); err != nil {
			return err
		}
		return setMeta(tx, metaRecord, nil)
	})
	if err == nil {
		c.mu.Lock()
		c.replaced, c.record, c.signed = false, network.User{}, network.Signed{}
		c.mu.Unlock()
	}
	c.recordMu.Unlock()
	if err != nil {
		return err
	}
	c.reconcile()
	c.tell(Event{Kind: EventState})
	return nil
}

// stopReplaced gives way to another device with the same key.
func (c *Client) stopReplaced() {
	c.mu.Lock()
	if c.replaced || c.ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	c.replaced = true
	c.mu.Unlock()
	if err := setMeta(c.store.db, metaReplaced, []byte{1}); err != nil {
		c.config.Log(fmt.Sprintf("cannot save that another device works: %v", err))
	}
	c.config.Log("the key works on another device: this one stops")
	c.reconcile()
	c.tell(Event{Kind: EventState})
}

func (c *Client) handleMail(conn *Conn, mail wire.Mail) {
	c.mailMu.Lock()
	defer c.mailMu.Unlock()
	message, err := network.Open(c.keys, mail.Ciphertext)
	if err != nil {
		c.config.Log(fmt.Sprintf("a message that cannot be read was deleted: %v", err))
		_ = conn.Ack(mail.Msg)
		return
	}
	got, err := c.store.receive(message, time.Now())
	if err != nil {
		c.config.Log(fmt.Sprintf("a message was not saved: %v", err))
		conn.Close() // it comes again on the next connection
		return
	}
	if got.dropped != "" {
		c.config.Log("a message was dropped: " + got.dropped)
	}
	_ = conn.Ack(mail.Msg)
	if got.note != nil {
		c.tell(Event{Kind: EventMessage, Peer: got.note.Peer, Note: got.note})
	}
	if got.reacted != nil {
		c.tell(Event{Kind: EventReaction, Peer: got.reacted.Peer, Note: got.reacted})
	}
	c.tellStatus(got.delivered...)
	if got.answer {
		wake(c.sending)
	}
}

func sortedServers(servers map[network.ID]server) []server {
	var all []server
	for _, s := range servers {
		all = append(all, s)
	}
	// Homes in the user's order, then the others in any constant one.
	slices.SortFunc(all, func(a, b server) int {
		if (a.home > 0) != (b.home > 0) {
			return boolInt(b.home > 0) - boolInt(a.home > 0)
		}
		if a.home != b.home {
			return a.home - b.home
		}
		return slices.Compare(a.ID[:], b.ID[:])
	})
	return all
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
