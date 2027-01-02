// Package friendchat shows messages with friends in the shape of the voice
// space's chat: the same operations, pages and file calls. The desktop window
// and the web client use it, so that one chat panel serves both kinds.
//
// The target of a conversation is a contact, the ID of a message is its number
// on this device.
package friendchat

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/network/friends"
)

// Context is the chat context of these messages.
const Context = "friends"

const (
	PageSize = 50
	// maxChanges is how many changed messages a page of "changes" can miss
	// before the window has to read the history again.
	maxChanges = 512
	// registerTimeout is for a server that is off and does not even refuse.
	registerTimeout  = 12 * time.Second
	operationTimeout = 10 * time.Second
)

var (
	ErrUnavailable   = errors.New("friends-unavailable")
	ErrOtherIdentity = errors.New("friends-other-identity")
)

// Chat is one user's messages with friends. Set the fields before Open.
type Chat struct {
	// Name returns what the user is called in voice spaces; friends see it.
	Name func() string
	// Event is told the kind of every change. It may be nil.
	Event func(kind string)
	// Incoming opens a live invitation even when the conversation is hidden.
	Incoming func(contact, message string)

	mu          sync.Mutex
	registerMu  sync.Mutex
	client      *friends.Client
	config      friends.Config
	problem     error
	registering string // a server that has not answered yet
	call        *activeCall
	callFailed  bool

	// changed holds the numbers of messages whose status or reactions changed;
	// the revision of the first is changedFrom+1.
	changedMu   sync.Mutex
	changed     []int64
	changedFrom int64
}

// Open opens the messages. Nothing connects until the user has chosen a
// server. An error stays in View.
func (s *Chat) Open(config friends.Config) {
	config.Event = s.event
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config = config
	s.client, s.problem = friends.Open(config)
	if s.problem != nil {
		log.Printf("personal messages are unavailable: %v", s.problem)
	}
}

func (s *Chat) Close() {
	s.registerMu.Lock()
	defer s.registerMu.Unlock()
	s.close()
}

func (s *Chat) close() {
	s.mu.Lock()
	call := s.call
	client := s.client
	s.client = nil
	s.mu.Unlock()
	if call != nil {
		call.cancel()
		<-call.done
	}
	if client != nil {
		if err := client.Close(); err != nil {
			log.Printf("close personal messages: %v", err)
		}
	}
}

func (s *Chat) Client() (*friends.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		return nil, ErrUnavailable
	}
	return s.client, nil
}

func (s *Chat) ownName() string {
	if s.Name == nil {
		return ""
	}
	return s.Name()
}

func (s *Chat) event(event friends.Event) {
	if m := event.Message; m != nil && m.Call != nil {
		if s.Incoming != nil && event.Kind == friends.EventMessage && !m.Mine && m.Call.State == "ringing" && m.Call.Expires > time.Now().UnixMilli() {
			s.Incoming(m.Contact, strconv.FormatInt(m.Number, 10))
		}
		s.mu.Lock()
		if call := s.call; call != nil && call.number == m.Number && m.Call.State != "accepted" && m.Call.State != "ringing" {
			// A failed connection can reach us through the chat before the
			// voice session returns. Preserve the reason across cancellation.
			s.callFailed = m.Call.State == "failed"
			call.cancel()
		}
		s.mu.Unlock()
	}
	if event.Kind == friends.EventContacts {
		s.mu.Lock()
		call, client := s.call, s.client
		s.mu.Unlock()
		if call != nil && client != nil && call.contact == event.Contact {
			person, err := client.LookupContact(call.contact)
			if err != nil || person.State != friends.Friend {
				call.cancel()
			}
		}
	}
	if m := event.Message; m != nil && event.Kind != friends.EventMessage {
		s.markChanged(m.Number)
	}
	if s.Event != nil {
		s.Event(string(event.Kind))
	}
}

func (s *Chat) markChanged(number int64) {
	s.changedMu.Lock()
	defer s.changedMu.Unlock()
	s.changed = append(s.changed, number)
	if extra := len(s.changed) - maxChanges; extra > 0 {
		s.changed = slices.Delete(s.changed, 0, extra)
		s.changedFrom += int64(extra)
	}
}

func (s *Chat) changedAfter(revision int64) (numbers []int64, last int64) {
	s.changedMu.Lock()
	defer s.changedMu.Unlock()
	last = s.changedFrom + int64(len(s.changed))
	numbers = slices.Clone(s.changed[min(max(0, revision-s.changedFrom), int64(len(s.changed))):])
	slices.Sort(numbers)
	return slices.Compact(numbers), last
}

// Server is one of the servers that keep the user's messages.
type Server struct {
	friends.Server
	// Name is the one from the server history.
	Name string `json:"name"`
}

// View is what the window shows about the user in the network.
type View struct {
	Available bool     `json:"available"`
	Error     string   `json:"error,omitempty"`
	Contact   string   `json:"contact"`
	Online    bool     `json:"online"`
	Replaced  bool     `json:"replaced"`
	Servers   []Server `json:"servers"`
	BackupMS  int64    `json:"backupMs"`
}

// View returns the state. names gives the names of servers by their network
// addresses.
func (s *Chat) View(names map[string]string) View {
	s.mu.Lock()
	client, problem, registering := s.client, s.problem, s.registering
	s.mu.Unlock()
	if client == nil {
		if problem == nil {
			problem = ErrUnavailable
		}
		return View{Error: problem.Error(), Servers: []Server{}}
	}
	state := client.State()
	view := View{Available: true, Contact: client.Contact(), Online: state.Online, Replaced: state.Replaced, Servers: []Server{}}
	for _, server := range state.Servers {
		if server.Server == registering {
			continue // it may still refuse
		}
		view.Servers = append(view.Servers, Server{Server: server, Name: names[server.Server]})
	}
	return view
}

// Register makes a server keep the messages. A server that does not accept the
// user is not added.
func (s *Chat) Register(server string) error {
	s.registerMu.Lock()
	defer s.registerMu.Unlock()
	client, err := s.Client()
	if err != nil {
		return err
	}
	s.shareName(client)
	s.setRegistering(server)
	defer s.setRegistering("")
	ctx, cancel := context.WithTimeout(context.Background(), registerTimeout)
	defer cancel()
	return client.Register(ctx, server)
}

func (s *Chat) setRegistering(server string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.registering = server
}

// ChangeContact changes the relation to a person: "add", "rename", "remove",
// "block" or "unblock".
func (s *Chat) ChangeContact(action, contact, name string) error {
	client, err := s.Client()
	if err != nil {
		return err
	}
	contact, name = strings.TrimSpace(contact), strings.TrimSpace(name)
	switch action {
	case "add":
		s.shareName(client)
		return client.AcceptContact(contact, name)
	case "rename":
		return client.RenameContact(contact, name)
	case "remove":
		return client.RemoveContact(contact)
	case "block":
		return client.Block(contact)
	case "unblock":
		return client.Unblock(contact)
	}
	return errors.New("invalid contact action")
}

// shareName makes friends see the name that the user has in voice spaces.
func (s *Chat) shareName(client *friends.Client) {
	name := s.ownName()
	if current, err := client.Name(); name == "" || err != nil || current == name {
		return
	}
	if err := client.SetName(name); err != nil {
		log.Printf("save the name for friends: %v", err)
	}
}

// OnServer returns which accounts of a voice server belong to people whose
// contact the user knows: account ID to contact. request asks the file service
// of the server.
func (s *Chat) OnServer(request func(path string) (io.ReadCloser, error)) (map[string]string, error) {
	client, err := s.Client()
	if err != nil {
		return nil, err
	}
	people, err := client.Contacts()
	if err != nil || len(people) == 0 {
		return nil, err
	}
	body, err := request("/files/v1/people")
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var list struct {
		Salt   []byte            `json:"salt"`
		People map[string]string `json:"people"`
	}
	if err := json.NewDecoder(io.LimitReader(body, 16<<20)).Decode(&list); err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, p := range people {
		if id := list.People[friends.PersonTag(list.Salt, p.Contact)]; id != "" {
			links[id] = p.Contact
		}
	}
	return links, nil
}

// Get asks the file service of the voice server, for OnServer.
func Get(ctx context.Context, proxy sdkhost.FileProxy, expected, path string) (io.ReadCloser, error) {
	response, release, err := proxy.Request(ctx, expected, "GET", path, nil, nil)
	if err != nil {
		return nil, err
	}
	return body{response.Body, release}, nil
}

type body struct {
	io.Reader
	release func()
}

func (b body) Close() error { b.release(); return nil }

// NewKey checks the contact shown in the confirmation before switching the
// local identity. Opening the new database also starts a fresh transfer queue.
func (s *Chat) NewKey(contact string) error {
	s.registerMu.Lock()
	defer s.registerMu.Unlock()
	s.mu.Lock()
	client := s.client
	if client == nil || client.Contact() != contact {
		s.mu.Unlock()
		return ErrOtherIdentity
	}
	if s.call != nil {
		s.mu.Unlock()
		return errors.New("friends-key-call")
	}
	s.client = nil
	s.mu.Unlock()

	err := client.Close()
	if err == nil {
		err = friends.NewKey(s.config)
	}
	s.mu.Lock()
	s.client, s.problem = friends.Open(s.config)
	if err == nil {
		s.callFailed = false
		s.changedMu.Lock()
		s.changed, s.changedFrom = nil, 0
		s.changedMu.Unlock()
	}
	problem := s.problem
	s.mu.Unlock()
	if s.Event != nil {
		s.Event("state")
	}
	return errors.Join(err, problem)
}

// Restore puts a copy on this device. After nil the messages stay closed: the
// voice client has read the old key and has to start again too.
func (s *Chat) Restore(copied []byte, password string, replace bool) error {
	s.registerMu.Lock()
	defer s.registerMu.Unlock()
	s.close()
	s.mu.Lock()
	defer s.mu.Unlock()
	err := friends.Restore(s.config, copied, password, replace)
	if err == nil {
		return nil
	}
	s.client, s.problem = friends.Open(s.config)
	if errors.Is(err, friends.ErrOtherIdentity) {
		return ErrOtherIdentity
	}
	return err
}

// Do answers the operations of the chat.
func (s *Chat) Do(r Request) (page Page, err error) {
	client, err := s.Client()
	if err != nil {
		return page, err
	}
	cursor := int64(0)
	if r.Cursor != "" {
		if cursor, err = strconv.ParseInt(r.Cursor, 10, 64); err != nil || cursor < 0 {
			return page, errors.New("invalid chat cursor")
		}
	}
	names := names{own: client.Contact(), ownName: s.ownName()}
	page = Page{UserID: names.own, LatestID: "0", ReadID: "0", Cursor: "0", Messages: []Message{}, Dialogs: []Dialog{}}
	if r.Operation != string(chat.Dialogs) && r.Kind != string(chat.Direct) {
		return page, errors.New("invalid chat target")
	}
	if r.Operation != string(chat.Dialogs) {
		if r.Operation != string(chat.Read) && !(r.Operation == string(chat.Changes) && r.Forward) {
			p, err := client.LookupContact(r.TargetID)
			if err != nil {
				return page, err
			}
			names.person = p
			r.TargetID = p.Contact
		}
		if r.Operation == string(chat.React) || r.Operation == "resend" {
			m, err := client.Message(cursor)
			if err != nil {
				return page, err
			}
			if m.Contact != r.TargetID {
				return page, friends.ErrNoMessage
			}
		}
	}
	one := func(m friends.Message, err error) (Page, error) {
		if err == nil && m.Contact != r.TargetID {
			err = friends.ErrNoMessage
		}
		if err == nil {
			page.Messages = append(page.Messages, names.message(m))
		}
		return page, err
	}
	switch chat.Operation(r.Operation) {
	case chat.Dialogs:
		people, err := client.Contacts()
		if err != nil {
			return page, err
		}
		for _, p := range people {
			names.person = p
			dialog := Dialog{UserID: p.Contact, DisplayName: names.displayName(), LatestID: "0", ReadID: "0", Unread: uint32(p.Unread), State: string(p.State)}
			if p.Last != nil {
				last := names.message(*p.Last)
				dialog.LatestID, dialog.Last = strconv.FormatInt(p.LatestNumber, 10), &last
			}
			page.Dialogs = append(page.Dialogs, dialog)
		}
		return page, nil
	case chat.History:
		return names.history(client, page, r.TargetID, cursor, r.Forward)
	case chat.Changes:
		numbers, last := s.changedAfter(cursor)
		page.Cursor = strconv.FormatInt(last, 10)
		if r.Forward { // only the place where the changes start
			return page, nil
		}
		for _, number := range numbers {
			m, err := client.Message(number)
			if err != nil {
				continue // deleted since
			}
			if m.Contact == r.TargetID {
				page.Messages = append(page.Messages, names.message(m))
			}
		}
		return page, nil
	case chat.Send:
		s.shareName(client)
		ids := make([]string, len(r.AttachmentIDs))
		for i, id := range r.AttachmentIDs {
			ids[i] = strings.TrimPrefix(id, uploadID)
		}
		return one(client.SendOnce(r.TargetID, r.ClientID, r.Text, ids...))
	case "resend":
		if err := client.Resend(cursor); err != nil {
			return page, err
		}
		return one(client.Message(cursor))
	case chat.React:
		return one(client.React(cursor, r.Text, r.Forward))
	case chat.Read:
		return page, client.MarkReadThrough(r.TargetID, cursor)
	case chat.Delete:
		m, err := client.Message(cursor)
		if err == nil && m.Contact != r.TargetID {
			err = friends.ErrNoMessage
		}
		if err == nil {
			err = client.DeleteMessage(cursor)
		}
		if err != nil {
			return page, err
		}
		gone := names.message(m)
		gone.Deleted, gone.Text, gone.AttachmentIDs, gone.Reactions, gone.Status = true, "", nil, nil, ""
		page.Messages = append(page.Messages, gone)
		return page, nil
	}
	return page, errors.New("invalid chat operation")
}

type names struct {
	own, ownName string
	person       friends.Contact
}

func (n names) displayName() string {
	p := n.person
	switch {
	case p.Name != "":
		return p.Name
	case p.SelfName != "":
		return p.SelfName
	}
	key := strings.TrimPrefix(p.Contact, "sono:")
	return key[:min(8, len(key))] + "…"
}

func (n names) message(m friends.Message) Message {
	number := strconv.FormatInt(m.Number, 10)
	view := Message{ID: number, ClientID: m.ClientID, Revision: "0", SenderID: m.Contact, RecipientID: n.own, ChannelID: "0", SenderName: n.displayName(), Text: m.Text, SentAtMS: m.TimeMS, Status: string(m.Status)}
	if m.Call != nil {
		view.Call = &CallCard{State: m.Call.State, Expires: m.Call.Expires}
	} else if m.Type != friends.TypeText {
		view.Unknown = true
	}
	if m.Mine {
		view.SenderID, view.RecipientID, view.SenderName = n.own, m.Contact, n.ownName
	}
	for i := range m.Files {
		view.AttachmentIDs = append(view.AttachmentIDs, fileID(m.Number, i))
	}
	for _, r := range m.Reactions {
		count := uint16(0)
		for _, on := range []bool{r.Mine, r.Theirs} {
			if on {
				count++
			}
		}
		view.Reactions = append(view.Reactions, Reaction{Emoji: r.Emoji, Count: count, Mine: r.Mine})
	}
	return view
}

func (n names) history(client *friends.Client, page Page, contact string, cursor int64, forward bool) (Page, error) {
	limit := PageSize
	if forward {
		// Catch up a burst in one request while bounding each reply.
		limit = 500
	}
	part, err := client.ByNumber(contact, cursor, forward, limit+1)
	if err != nil {
		return page, err
	}
	page.HasMore = len(part) > limit
	all := part[:min(len(part), limit)]
	if !forward {
		slices.Reverse(all)
	}
	person := n.person
	page.Unread = uint32(person.Unread)
	page.LatestID = strconv.FormatInt(person.LatestNumber, 10)
	page.Cursor = strconv.FormatInt(cursor, 10)
	if len(all) > 0 {
		edge := all[0]
		if forward {
			edge = all[len(all)-1]
		}
		page.Cursor = strconv.FormatInt(edge.Number, 10)
	}
	if person.Unread == 0 {
		page.ReadID = page.LatestID
	}
	for _, m := range all {
		page.Messages = append(page.Messages, n.message(m))
	}
	return page, nil
}
