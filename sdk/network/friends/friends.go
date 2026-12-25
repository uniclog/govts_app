// Package friends is personal messages over the Sonoryx network: contacts,
// history, delivery statuses and an encrypted copy. It works without a
// connection to a voice space and without sdk.Client.
//
// A person is known by a contact, a string that starts with "sono:". Messages
// travel by the user's servers, which cannot read them. A server is written
// as "sono-relay:host:port#key"; servers.Client.NetworkAddress makes it from
// the server history. The user must already have an account on the server:
// connect to its voice space once.
//
// Everything is kept in DataDir/friends.db. The history is not encrypted
// there: the user's account on the device protects it.
package friends

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/fileclient"
	"uniclog.io/sonoryx/internal/filequeue"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
	"uniclog.io/sonoryx/internal/network/wire"
)

var (
	ErrOwnContact       = client.ErrOwnKey
	ErrNoContact        = client.ErrNoContact
	ErrBlocked          = client.ErrBlocked
	ErrNoMessage        = client.ErrNoMessage
	ErrClientIDConflict = client.ErrClientIDConflict
	ErrWrongPassword    = client.ErrWrongPassword
	ErrDamagedBackup    = client.ErrDamagedBackup
	ErrShortPassword    = client.ErrShortPassword
	// ErrOtherIdentity: the device has another key than the data or the copy.
	ErrOtherIdentity = errors.New("the device has another key")
)

const (
	// MaxText is how many bytes of UTF-8 a message may have.
	MaxText = network.MaxText
	// MaxName is how many bytes a name may have.
	MaxName = network.MaxSenderName
	// MaxServers is how many servers a user may be attached to.
	MaxServers = network.MaxUserDiscovery
	// MinPassword is how many characters the password of a copy needs.
	MinPassword = client.MinBackupPassword
)

// Problems of a server that the user can do something about. Any other text
// in Server.Problem is an error for the log.
const (
	ProblemNoAccount = wire.CodeNoAccount // connect to the voice space first
	ProblemBanned    = wire.CodeBanned    // choose another server
)

// Config sets up a Client.
type Config struct {
	// DataDir is a private directory for friends.db and, when Identity is nil,
	// client.seed. Use the one of sdk.Client: the account must be the same.
	DataDir string
	// Identity keeps the client seed, as sdk.Config.Identity does.
	Identity identity.Store
	// Event is told about every change after it is saved, from one goroutine.
	// It may call the client, except Close.
	Event func(Event)
	// Logger receives diagnostic lines without texts and names. Nil discards
	// them.
	Logger *log.Logger
	// AllowLocal lets mailboxes have private addresses, for tests on one
	// computer.
	AllowLocal bool
}

// MessageStatus is how far the user's own message has come.
type MessageStatus string

const (
	StatusWaiting   MessageStatus = "waiting"
	StatusSent      MessageStatus = "sent"
	StatusDelivered MessageStatus = "delivered"
	StatusFailed    MessageStatus = "failed"
)

// TypeText is the type of an ordinary message. One of another type came from a
// newer version: ask the user to update the application.
const TypeText = "text"

// Message is a message in the history.
type Message struct {
	// Number is unique on this device and grows with every message.
	Number   int64  `json:"number"`
	ClientID string `json:"clientId,omitempty"`
	Contact  string `json:"contact"`
	Mine     bool   `json:"mine"`
	Type     string `json:"type"`
	Text     string `json:"text"`
	// Files are up to MaxFiles; Client.Download and Client.Image take their
	// place in this list.
	Files     []File     `json:"files"`
	Reactions []Reaction `json:"reactions"`
	TimeMS    int64      `json:"time"`
	// Status belongs to the user's own messages.
	Status MessageStatus `json:"status,omitempty"`
	Read   bool          `json:"read"`
}

// ContactState is the relation to a person.
type ContactState string

const (
	Friend ContactState = "friend"
	// Request is a stranger who has written. They are not told that the
	// messages have arrived until AddContact.
	Request ContactState = "request"
	Blocked ContactState = "blocked"
)

// Contact is a person.
type Contact struct {
	Contact string `json:"contact"`
	Name    string `json:"name"`
	// SelfName is what the person calls themselves. Nobody has checked it:
	// show it as such.
	SelfName     string       `json:"selfName"`
	State        ContactState `json:"state"`
	AddedMS      int64        `json:"added"`
	Unread       int          `json:"unread"`
	LatestNumber int64        `json:"latestNumber,omitempty"`
	Last         *Message     `json:"last,omitempty"`
}

// Server is one of the user's servers.
type Server struct {
	// Server is the whole form, "sono-relay:host:port#key".
	Server  string `json:"server"`
	Address string `json:"address"`
	// Chosen servers were added by the user. The others only keep the mail.
	Chosen  bool `json:"chosen"`
	Mailbox bool `json:"mailbox"`
	Online  bool `json:"online"`
	// Problem is ProblemNoAccount, ProblemBanned or the text of an error.
	Problem string `json:"problem,omitempty"`
}

// State is the user's place in the network.
type State struct {
	// Online means that messages can be sent now.
	Online bool `json:"online"`
	// Replaced means that the key works on another device and this one has
	// stopped. TakeOver returns it here.
	Replaced bool `json:"replaced"`
	// Mailboxes is how many servers keep the mail. With one there is no spare:
	// warn the user.
	Mailboxes int      `json:"mailboxes"`
	Servers   []Server `json:"servers"`
}

// EventKind tells what has changed.
type EventKind string

const (
	EventMessage  EventKind = "message"  // a new message, also the user's own
	EventStatus   EventKind = "status"   // the status of the user's own message
	EventReaction EventKind = "reaction" // the reactions to a message
	EventFiles    EventKind = "files"    // read Transfers again
	EventContacts EventKind = "contacts" // read Contacts and the open history again
	EventState    EventKind = "state"    // read State again
)

// Event is a change. Message belongs to EventMessage and EventStatus.
type Event struct {
	Kind    EventKind `json:"kind"`
	Contact string    `json:"contact,omitempty"`
	Message *Message  `json:"message,omitempty"`
}

// Client is the user in the network. All methods are safe for concurrent use.
type Client struct {
	core      *client.Client
	transfers *fileclient.Client
	queue     *filequeue.FileQueue
	local     bool
}

func databasePath(dir string) string { return filepath.Join(dir, "friends.db") }
func seedPath(dir string) string     { return filepath.Join(dir, "client.seed") }

// Open opens the user's data and connects to the servers in the background.
// One program at a time can use a DataDir. Close the client when done.
func Open(config Config) (*Client, error) {
	if config.DataDir == "" {
		return nil, errors.New("friends: DataDir is required")
	}
	load := func() (key identityKey, err error) { return identity.LoadOrCreate(seedPath(config.DataDir)) }
	if config.Identity != nil {
		load = func() (identityKey, error) { return identity.LoadFrom(config.Identity) }
	}
	account, err := load()
	if err != nil {
		return nil, err
	}
	setup := client.Config{Account: account, Path: databasePath(config.DataDir), AllowLocal: config.AllowLocal}
	if config.Event != nil {
		setup.Event = func(event client.Event) { config.Event(eventFrom(event)) }
	}
	if config.Logger != nil {
		setup.Log = func(text string) { config.Logger.Print(text) }
	}
	core, err := client.Open(setup)
	if errors.Is(err, client.ErrOtherUser) {
		return nil, fmt.Errorf("%w: %v", ErrOtherIdentity, err)
	}
	if err != nil {
		return nil, err
	}
	c := &Client{core: core, local: config.AllowLocal}
	c.openFiles(config.DataDir)
	return c, nil
}

// Close stops the client. Unsent messages leave after the next Open.
// Transfers go on then too.
func (c *Client) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := c.queue.Close(ctx)
	c.transfers.Close()
	return errors.Join(err, c.core.Close())
}

// Contact returns the user's own contact, to give to friends.
func (c *Client) Contact() string { return network.FormatContact(c.core.ID()) }

// CheckContact reports what is wrong with a contact, for an input field.
func CheckContact(contact string) error {
	_, err := network.ParseContact(contact)
	return err
}

// Name is what the user calls themselves in messages.
func (c *Client) Name() (string, error) { return c.core.Name() }

func (c *Client) SetName(name string) error { return c.core.SetName(name) }

// State returns the connections.
func (c *Client) State() State {
	state := c.core.State()
	view := State{Online: state.Online, Replaced: state.Replaced, Mailboxes: state.Mailboxes, Servers: []Server{}}
	for _, s := range state.Servers {
		view.Servers = append(view.Servers, Server{Server: s.Relay.String(), Address: s.Addr, Chosen: s.Home, Mailbox: s.Mailbox, Online: s.Online, Problem: s.Problem})
	}
	return view
}

// AddServer attaches the user to a server. The outcome comes with EventState.
// Adding a server again tries to connect at once.
func (c *Client) AddServer(server string) error {
	relay, err := network.ParseRelay(server)
	if err != nil {
		return err
	}
	return c.core.AddServer(relay)
}

// ErrRegister means that Register has left things as they were.
var ErrRegister = errors.New("registration failed")

// Register is AddServer that waits for the outcome. If the server does not
// answer until the end of ctx or refuses, it is not added. The error is then
// ErrRegister, with ProblemNoAccount or ProblemBanned after a colon if that is
// the reason.
func (c *Client) Register(ctx context.Context, server string) error {
	relay, err := network.ParseRelay(server)
	if err != nil {
		return err
	}
	for _, s := range c.core.State().Servers {
		if s.Relay.ID == relay.ID && s.Home {
			return c.core.AddServer(relay)
		}
	}
	if err := c.core.AddServer(relay); err != nil {
		return err
	}
	fail := func(err error) error { return errors.Join(err, c.core.RemoveServer(relay.ID)) }
	check := time.NewTicker(50 * time.Millisecond)
	defer check.Stop()
	for {
		for _, s := range c.core.State().Servers {
			switch {
			case s.Relay.ID != relay.ID:
			case s.Online:
				return nil
			case s.Problem == ProblemNoAccount || s.Problem == ProblemBanned:
				return fail(fmt.Errorf("%w: %s", ErrRegister, s.Problem))
			case s.Problem != "":
				return fail(ErrRegister)
			}
		}
		select {
		case <-ctx.Done():
			return fail(ErrRegister)
		case <-check.C:
		}
	}
}

// RemoveServer leaves a server. To move, add the new server first. The old
// mailbox is checked for 30 more days.
func (c *Client) RemoveServer(server string) error {
	relay, err := network.ParseRelay(server)
	if err != nil {
		return err
	}
	return c.core.RemoveServer(relay.ID)
}

// TakeOver makes this the device where the key works; see State.Replaced.
func (c *Client) TakeOver() error { return c.core.TakeOver() }

// Contacts returns everybody, those with the newest messages first.
func (c *Client) Contacts() ([]Contact, error) {
	people, err := c.core.Contacts()
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(people, func(a, b client.Contact) int { return int(max(-1, min(1, lastTime(b)-lastTime(a)))) })
	all := make([]Contact, 0, len(people))
	for _, p := range people {
		all = append(all, contactFrom(p))
	}
	return all, nil
}

func contactFrom(p client.Contact) Contact {
	view := Contact{Contact: network.FormatContact(p.Key), Name: p.Name, SelfName: p.SelfName, State: Friend, AddedMS: p.Added, Unread: p.Unread, LatestNumber: p.LatestNumber}
	switch {
	case p.Blocked:
		view.State = Blocked
	case p.Request():
		view.State = Request
	}
	if p.Last != nil {
		last := messageFrom(*p.Last)
		view.Last = &last
	}
	return view
}

// LookupContact returns one contact's details without loading previews.
func (c *Client) LookupContact(contact string) (Contact, error) {
	key, err := network.ParseContact(contact)
	if err != nil {
		return Contact{}, err
	}
	p, err := c.core.Contact(key)
	return contactFrom(p), err
}

func lastTime(c client.Contact) int64 {
	if c.Last != nil {
		return c.Last.Time
	}
	return c.Added
}

// AddContact adds a friend, accepts a request or unblocks. An empty name
// leaves the one the contact has.
func (c *Client) AddContact(contact, name string) error {
	return with(contact, func(key network.ID) error { return c.core.AddContact(key, name) })
}

// AcceptContact adds a friend only if there is no explicit block.
func (c *Client) AcceptContact(contact, name string) error {
	return with(contact, func(key network.ID) error { return c.core.AddContactWithUnblock(key, name, false) })
}

func (c *Client) RenameContact(contact, name string) error {
	return with(contact, func(key network.ID) error { return c.core.RenameContact(key, name) })
}

// RemoveContact forgets a friend or declines a request, with the history.
func (c *Client) RemoveContact(contact string) error { return with(contact, c.core.RemoveContact) }

// Block drops everything the person sends from now on. They are not told.
func (c *Client) Block(contact string) error { return with(contact, c.core.Block) }

func (c *Client) Unblock(contact string) error { return with(contact, c.core.Unblock) }

func with(contact string, do func(network.ID) error) error {
	key, err := network.ParseContact(contact)
	if err != nil {
		return err
	}
	return do(key)
}

// Send saves a text to a friend and sends it when it can. The program may be
// closed at any time: the message leaves after the next Open. transferIDs are
// uploads for this friend that are ready; with them the text may be empty.
func (c *Client) Send(contact, text string, transferIDs ...string) (message Message, err error) {
	return c.SendOnce(contact, "", text, transferIDs...)
}

// SendOnce uses a caller's ID to recognize retries, even after reopening the database.
// Reusing the ID with different text or uploads returns ErrClientIDConflict.
func (c *Client) SendOnce(contact, clientID, text string, transferIDs ...string) (message Message, err error) {
	err = with(contact, func(key network.ID) error {
		req := client.SendRequest{ClientID: clientID, Text: text, TransferIDs: transferIDs}
		files, err := c.readyFiles(network.FormatContact(key), transferIDs)
		if err != nil {
			// A concurrent send may already have consumed the uploaded files.
			if clientID != "" {
				note, lookupErr := c.core.SentByClient(key, req)
				if lookupErr == nil {
					message = messageFrom(note)
					return nil
				}
				if !errors.Is(lookupErr, ErrNoMessage) {
					return lookupErr
				}
			}
			return err
		}
		note, created, err := c.core.SendOnce(key, req, files...)
		if err == nil {
			if created && len(transferIDs) > 0 {
				c.markSent(transferIDs)
			}
			message = messageFrom(note)
		}
		return err
	})
	return message, err
}

// Resend tries a failed message once more.
func (c *Client) Resend(number int64) error { return c.core.Resend(number) }

// Message returns one message.
func (c *Client) Message(number int64) (Message, error) {
	note, err := c.core.Note(number)
	return messageFrom(note), err
}

// PersonTag is how a server names the person with a contact in the list of its
// accounts, "" if the contact is wrong; see /files/v1/people of the server.
func PersonTag(salt []byte, contact string) string {
	key, err := network.ParseContact(contact)
	if err != nil {
		return ""
	}
	return network.PersonTag(salt, key)
}

// History returns up to limit messages before the one with this number, the
// newest first. Zero starts from the end.
func (c *Client) History(contact string, before int64, limit int) ([]Message, error) {
	all := []Message{}
	err := with(contact, func(key network.ID) error {
		notes, err := c.core.History(key, before, max(1, min(limit, 1000)))
		for _, note := range notes {
			all = append(all, messageFrom(note))
		}
		return err
	})
	return all, err
}

// ByNumber reads in arrival order, ascending for new messages and descending for older ones.
func (c *Client) ByNumber(contact string, cursor int64, forward bool, limit int) ([]Message, error) {
	key, err := network.ParseContact(contact)
	if err != nil {
		return nil, err
	}
	notes, err := c.core.ByNumber(key, cursor, forward, max(1, min(limit, 1000)))
	all := make([]Message, len(notes))
	for i, note := range notes {
		all[i] = messageFrom(note)
	}
	return all, err
}

// MarkReadThrough leaves later arrivals unread.
func (c *Client) MarkReadThrough(contact string, through int64) error {
	return with(contact, func(key network.ID) error { return c.core.MarkReadThrough(key, through) })
}

// MarkRead marks all messages of a contact as read. The contact is not told.
func (c *Client) MarkRead(contact string) error { return with(contact, c.core.MarkRead) }

// DeleteMessage removes a message from this device only. One that has not
// left yet is not sent.
func (c *Client) DeleteMessage(number int64) error { return c.core.DeleteMessage(number) }

func (c *Client) DeleteHistory(contact string) error { return with(contact, c.core.DeleteHistory) }

// Backup returns a copy of the key, contacts and servers, encrypted with a
// password, but not of the history. Whoever has the copy and the password has
// the user's accounts. Without a copy a lost device means a lost contact.
func (c *Client) Backup(password string) ([]byte, error) { return c.core.Backup(password) }

func messageFrom(n client.Note) Message {
	message := Message{Number: n.Number, ClientID: n.ClientID, Contact: network.FormatContact(n.Peer), Mine: n.Mine, Type: string(n.Type), Text: n.Text, TimeMS: n.Time, Status: MessageStatus(n.Status), Read: n.Read, Files: []File{}, Reactions: []Reaction{}}
	for _, f := range n.Files {
		message.Files = append(message.Files, File{Name: f.Name, Size: f.Size})
	}
	for _, r := range n.Reactions {
		message.Reactions = append(message.Reactions, Reaction(r))
	}
	return message
}

func eventFrom(e client.Event) Event {
	event := Event{Kind: EventKind(e.Kind)}
	if !e.Peer.IsZero() {
		event.Contact = network.FormatContact(e.Peer)
	}
	if e.Note != nil {
		message := messageFrom(*e.Note)
		event.Message = &message
	}
	return event
}
