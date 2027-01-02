package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"golang.org/x/time/rate"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	maxSessions = 1000
	maxDevices  = 4
	// maxHosted bounds mailboxes, and maxPerDiscovery those that one other
	// server gave tickets for: anybody can start a server and sign tickets.
	maxHosted       = network.MaxReportedClients - maxSessions
	maxPerDiscovery = 1000

	maxMail          = 500
	maxMailPerSource = 100
	// mailWindow is how many messages a client may leave unconfirmed.
	mailWindow = 20
	// Leave room for replies and status updates alongside the mail window.
	userQueueSize = 64

	sendsPerMinute    = 30
	resolvesPerMinute = 30
	receiptsPerMinute = 60

	resolveTimeout = 10 * time.Second
	maxServersList = 20
)

// session is a connected user.
type session struct {
	key    network.ID
	device network.NoteID
	conn   link
	ctx    context.Context
	cancel context.CancelCauseFunc
	queue  chan outgoingFrame
	limits *userLimits

	// Protected by Node.mailMu. A device can drain a bounded live backlog
	// even after a faster device has acknowledged the shared mailbox entry.
	pending []mail
	mail    bool  // the client asked for its mail
	last    int64 // the last message it was sent
	unacked map[network.MsgID]bool
}

// userLimits outlive the connection, or a new one would reset them.
type userLimits struct{ sends, resolves, receipts *rate.Limiter }

func (s *session) post(kind string, id wire.RequestID, body any) {
	select {
	case s.queue <- outgoingFrame{kind, id, body}:
	default:
		s.cancel(errors.New("it does not read messages"))
	}
}

func (s *session) refuse(id wire.RequestID, code, text string) {
	s.post("error", id, errorBody{Code: code, Text: text})
}

func (n *Node) acceptUser(w http.ResponseWriter, r *http.Request, ip netip.Addr, finish func()) {
	conn, err := wire.Accept(w, r)
	if err != nil {
		return
	}
	defer conn.Drop()
	ctx, cancel := context.WithTimeout(n.ctx, n.timing.handshake)
	defer cancel()
	auth, id, err := n.welcomeUser(ctx, conn)
	finish()
	if err != nil {
		conn.Close("handshake failed")
		return
	}
	key := auth.Key
	ready := n.ready(key)
	s := &session{key: key, conn: conn, queue: make(chan outgoingFrame, userQueueSize), unacked: map[network.MsgID]bool{}}
	if auth.Device != nil {
		s.device = *auth.Device
	}
	s.ctx, s.cancel = context.WithCancelCause(n.ctx)
	defer s.cancel(nil)
	n.mu.Lock()
	if n.blocked(BlockedUser, key) { // while the handshake went on
		n.mu.Unlock()
		conn.Close(wire.CodeBanned)
		return
	}
	devices := n.sessions[key]
	old := devices[s.device]
	if old == nil && len(devices) >= maxDevices {
		n.mu.Unlock()
		_ = conn.Send(ctx, "error", id, errorBody{Code: wire.CodeFull, Text: "too many connected devices"})
		return
	}
	if len(devices) == 0 {
		devices = make(map[network.NoteID]*session)
		n.sessions[key] = devices
		n.journal.record(key, true)
	}
	devices[s.device] = s
	ready.Shared = len(devices) > 1
	// No notification to this session may precede the handshake reply.
	s.post("ready", id, ready)
	if old == nil && len(devices) == 2 {
		for _, other := range devices {
			if other != s && other.device != (network.NoteID{}) {
				other.post("shared", wire.NewRequestID(), true)
			}
		}
	}
	limits, ok := n.userLimits.get(key, time.Now())
	if !ok {
		perMinute := func(count float64) *rate.Limiter { return rate.NewLimiter(rate.Limit(count/60), int(count)) }
		limits = &userLimits{perMinute(n.limits.sendsPerMinute), perMinute(n.limits.resolvesPerMinute), perMinute(n.limits.receiptsPerMinute)}
	}
	n.userLimits.put(key, limits, time.Now().Add(time.Hour))
	s.limits = limits
	n.mu.Unlock()
	if old != nil {
		n.dismiss(old, wire.CodeReplaced, "this device opened another connection")
	}
	defer func() {
		n.mu.Lock()
		if devices := n.sessions[key]; devices[s.device] == s {
			delete(devices, s.device)
			if len(devices) == 0 {
				delete(n.sessions, key)
				n.journal.record(key, false)
			} else if len(devices) == 1 {
				for _, other := range devices {
					if other.device != (network.NoteID{}) {
						other.post("shared", wire.NewRequestID(), false)
					}
				}
			}
		}
		n.mu.Unlock()
	}()
	n.workers.Go(func() {
		s.cancel(n.pump(s.ctx, s.conn, s.queue, func(kind string) { n.counters.add("users.sent."+kind, 1) }))
	})
	n.workers.Go(func() {
		s.cancel(n.keepPinging(s.ctx, func() error {
			ctx, cancel := context.WithTimeout(s.ctx, n.timing.pingTimeout)
			defer cancel()
			return conn.Ping(ctx)
		}))
	})
	for {
		frame, err := conn.Receive(s.ctx)
		if err != nil {
			return
		}
		n.handleUser(s, frame)
	}
}

// welcomeUser proves the server's key first: the client does not show its own
// to a stranger.
func (n *Node) welcomeUser(ctx context.Context, conn *wire.Conn) (wire.ClientAuth, wire.RequestID, error) {
	frame, err := conn.Receive(ctx)
	if err != nil {
		return wire.ClientAuth{}, wire.RequestID{}, err
	}
	var hello wire.ClientHello
	if frame.Type != "hello" || json.Unmarshal(frame.Body, &hello) != nil {
		return wire.ClientAuth{}, wire.RequestID{}, refuse(ctx, conn, frame, codeRefused, "expected hello")
	}
	version := n.commonVersion(hello.Versions)
	if version == 0 {
		return wire.ClientAuth{}, wire.RequestID{}, refuse(ctx, conn, frame, codeVersion, "no common protocol version")
	}
	n.mu.Lock()
	record := n.ownSigned
	n.mu.Unlock()
	welcome := wire.ClientWelcome{Version: version, Record: record, Sig: network.ServerProof(n.key, conn.Binding()), MultiDevice: true}
	if err := conn.Send(ctx, "hello", frame.Request(), welcome); err != nil {
		return wire.ClientAuth{}, wire.RequestID{}, err
	}
	auth, err := expect[wire.ClientAuth](ctx, conn, "auth", frame.Request())
	if err != nil {
		return wire.ClientAuth{}, wire.RequestID{}, err
	}
	if auth.Key.IsZero() || !network.CheckClientProof(n.id, auth.Key, conn.Binding(), auth.Sig) {
		return wire.ClientAuth{}, wire.RequestID{}, refuse(ctx, conn, frame, codeRefused, "wrong signature")
	}
	if n.isBlocked(BlockedUser, auth.Key) {
		return wire.ClientAuth{}, wire.RequestID{}, refuse(ctx, conn, frame, wire.CodeBanned, "the owner of the server has blocked you")
	}
	if auth.Device != nil && *auth.Device == (network.NoteID{}) {
		return wire.ClientAuth{}, wire.RequestID{}, refuse(ctx, conn, frame, codeRefused, "invalid device")
	}
	if auth.Device == nil && auth.Version != 0 && auth.Version < n.user(auth.Key).record.Version {
		return wire.ClientAuth{}, wire.RequestID{}, refuse(ctx, conn, frame, wire.CodeReplaced, "the key is used on another device")
	}
	return auth, frame.Request(), nil
}

// devices snapshots the sessions without holding the node lock across I/O.
func (n *Node) devices(key network.ID) []*session {
	n.mu.Lock()
	defer n.mu.Unlock()
	list := make([]*session, 0, len(n.sessions[key]))
	for _, s := range n.sessions[key] {
		list = append(list, s)
	}
	return list
}

func (n *Node) commonVersion(offered []int) int {
	version := 0
	for _, v := range offered {
		if v > version && slices.Contains(n.versions, v) {
			version = v
		}
	}
	return version
}

func (n *Node) ready(key network.ID) wire.ClientReady {
	h := n.checkAccount(key)
	ready := wire.ClientReady{Attached: h.attached(), MailboxUntil: h.mailboxUntil}
	if len(h.signed.Body) > 0 {
		ready.Record = &h.signed
	}
	return ready
}

// AllowCall checks the current attachment for the caller. A guest may have
// no local account. Both roles are subject to the node's blocks.
func (n *Node) AllowCall(user network.ID, caller bool) (bool, error) {
	if !n.discovery || n.account == nil || n.isBlocked(BlockedUser, user) {
		return false, nil
	}
	h := n.user(user)
	if !h.attached() {
		return !caller, nil
	}
	ctx, cancel := context.WithTimeout(n.ctx, 5*time.Second)
	defer cancel()
	exists, banned, err := n.account(ctx, h.account)
	return exists && !banned && !n.isBlocked(BlockedAccount, h.account), err
}

// checkAccount returns the user. A deleted account takes the attachment with
// it.
func (n *Node) checkAccount(key network.ID) hosted {
	h := n.user(key)
	if !h.attached() || n.account == nil {
		return h
	}
	ctx, cancel := context.WithTimeout(n.ctx, 5*time.Second)
	defer cancel()
	if exists, _, err := n.account(ctx, h.account); err != nil || exists {
		return h
	}
	_ = n.changeUser(key, func(h *hosted) error { h.account = network.ID{}; return nil })
	return n.user(key)
}

// closeOldMailboxes forgets the users who have not renewed their mailboxes.
func (n *Node) closeOldMailboxes(now time.Time) {
	n.mu.Lock()
	var old []network.ID
	for key, h := range n.hosted {
		if h.mailboxUntil != 0 && !h.hasMailbox(now) {
			old = append(old, key)
		}
	}
	n.mu.Unlock()
	for _, key := range old {
		_ = n.changeUser(key, func(h *hosted) error {
			if !h.hasMailbox(now) {
				h.mailboxUntil, h.discovery = 0, network.ID{}
			}
			return nil
		})
	}
}

func (n *Node) user(key network.ID) hosted {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.hosted[key]
}

// changeUser changes what is kept about a user, in the database and then in
// memory. A user of whom nothing is left is forgotten.
func (n *Node) changeUser(key network.ID, change func(*hosted) error) error {
	n.usersMu.Lock()
	defer n.usersMu.Unlock()
	h := n.user(key)
	if err := change(&h); err != nil {
		return err
	}
	gone := !h.attached() && h.mailboxUntil == 0
	var err error
	if gone {
		err = n.store.deleteUser(key)
	} else {
		err = n.store.saveUser(key, h)
	}
	if err != nil {
		log.Printf("network: cannot save a user: %v", err)
		return &wire.Error{Code: wire.CodeUnavailable, Text: "the change was not saved"}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.hosted[key].account != h.account {
		n.peopleRevision++
	}
	if gone {
		delete(n.hosted, key)
	} else {
		n.hosted[key] = h
	}
	n.addresses.delete(key)
	n.missing.delete(key)
	return nil
}

func (n *Node) hostedRecord(key network.ID) (network.Signed, bool) {
	h := n.user(key)
	return h.signed, len(h.signed.Body) > 0
}

// handleUser answers one command.
func (n *Node) handleUser(s *session, frame wire.Frame) {
	id := frame.Request()
	answer, kind, err := n.command(s, frame)
	var refused *wire.Error
	switch {
	case errors.As(err, &refused):
		s.post("error", id, *refused)
	case err != nil:
		s.refuse(id, codeRefused, "wrong "+frame.Type)
	case kind != "":
		s.post(kind, id, answer)
	}
}

func read[T any](frame wire.Frame) (T, error) {
	var body T
	err := json.Unmarshal(frame.Body, &body)
	return body, err
}

// command runs a command and returns its answer. No kind means that the
// answer comes later or is not needed.
func (n *Node) command(s *session, frame wire.Frame) (answer any, kind string, err error) {
	switch frame.Type {
	case "attach", "detach", "servers", "resolve", "send", "files", "voice_address":
		if !n.discovery {
			return nil, "", &wire.Error{Code: codeUnsupported, Text: "this server has no Discovery role"}
		}
		if frame.Type != "attach" && !n.checkAccount(s.key).attached() {
			return nil, "", &wire.Error{Code: wire.CodeNotAttached, Text: "attach to this server first"}
		}
	case "mailbox_open":
		if !n.mailbox {
			return nil, "", &wire.Error{Code: codeUnsupported, Text: "this server has no Mailbox role"}
		}
	}
	switch frame.Type {
	case "error":
		return nil, "", nil // never answered: it could go on forever
	case "attach":
		ticket, err := n.attach(s, frame)
		return wire.Attached{Ticket: ticket}, "attached", err
	case "detach":
		if len(n.devices(s.key)) > 1 {
			return struct{}{}, "detached", nil
		}
		return struct{}{}, "detached", n.changeUser(s.key, func(h *hosted) error { h.account = network.ID{}; return nil })
	case "retire":
		if len(n.devices(s.key)) > 1 {
			return struct{}{}, "retired", nil
		}
		// Stop accepting new mail without deleting the pending messages.
		// They can still be read if the user chooses this server again.
		return struct{}{}, "retired", n.changeUser(s.key, func(h *hosted) error {
			h.account, h.discovery, h.mailboxUntil = network.ID{}, network.ID{}, 0
			return nil
		})
	case "servers":
		n.mu.Lock()
		servers := n.known.mailboxes(maxServersList, time.Now())
		n.mu.Unlock()
		return wire.ServersList{Servers: servers}, "servers_list", nil
	case "files":
		files, err := n.filesFor(s)
		return files, "files_access", err
	case "voice_address":
		n.mu.Lock()
		record := n.ownSigned
		n.mu.Unlock()
		return record, "voice_address", nil
	case "resolve":
		return nil, "", n.resolveFor(s, frame)
	case "send":
		status, err := n.sendFor(s, frame)
		return status, "accepted", err
	case "device_call":
		// Live control only. Never put a device update into the mailbox.
		body, err := read[wire.Mail](frame)
		if err != nil || s.device == (network.NoteID{}) || network.CheckCiphertext(body.Ciphertext) != nil {
			return nil, "", &wire.Error{Code: codeRefused, Text: "invalid device call"}
		}
		if err := limited(s.limits.receipts); err != nil {
			return nil, "", err
		}
		for _, other := range n.devices(s.key) {
			if other.device != s.device && other.device != (network.NoteID{}) {
				other.post("device_call", wire.NewRequestID(), body)
			}
		}
		return nil, "", nil
	case "mailbox_open":
		opened, err := n.openMailbox(s, frame)
		return opened, "mailbox_opened", err
	case "mailbox_close":
		n.mailMu.Lock()
		defer n.mailMu.Unlock()
		if len(n.devices(s.key)) > 1 {
			return nil, "", &wire.Error{Code: wire.CodeRefused, Text: "another device is using the mailbox"}
		}
		if err := n.changeUser(s.key, func(h *hosted) error { h.mailboxUntil, h.discovery = 0, network.ID{}; return nil }); err != nil {
			return nil, "", err
		}
		s.mail, s.pending = false, nil
		clear(s.unacked)
		return struct{}{}, "mailbox_closed", n.store.deleteMail(s.key)
	case "publish":
		return struct{}{}, "published", n.publish(s, frame)
	case "mail_start":
		n.mailMu.Lock()
		defer n.mailMu.Unlock()
		s.mail = true
		// A second reader can acknowledge the entire backlog before the
		// first reader's window opens again. Reserve both deliveries now.
		for _, reader := range n.devices(s.key) {
			n.pushMail(reader)
		}
		if s.device != (network.NoteID{}) {
			return struct{}{}, "mail_started", nil
		}
		return nil, "", nil
	case "ack":
		ack, err := read[wire.Ack](frame)
		if err != nil {
			return nil, "", err
		}
		n.mailMu.Lock()
		defer n.mailMu.Unlock()
		if !s.unacked[ack.Msg] {
			return nil, "", nil
		}
		n.counters.add("mail.received", 1)
		if err := n.store.ackMail(s.key, ack.Msg); err != nil {
			s.cancel(err) // it comes again on the next connection
			return nil, "", nil
		}
		delete(s.unacked, ack.Msg)
		n.pushMail(s)
		return nil, "", nil
	}
	return nil, "", &wire.Error{Code: codeUnsupported, Text: "unknown message type"}
}

func (n *Node) attach(s *session, frame wire.Frame) (network.Signed, error) {
	body, err := read[wire.Attach](frame)
	if err != nil {
		return network.Signed{}, err
	}
	conn, ok := s.conn.(interface{ Binding() []byte })
	if !ok || !network.CheckAccountProof(body.Account, n.id, s.key, conn.Binding(), body.Sig) {
		return network.Signed{}, &wire.Error{Code: codeRefused, Text: "wrong account signature"}
	}
	ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
	defer cancel()
	exists, banned, err := n.account(ctx, body.Account)
	if err != nil {
		log.Printf("network: cannot check an account: %v", err)
		return network.Signed{}, &wire.Error{Code: wire.CodeUnavailable, Text: "the account was not checked"}
	}
	if !exists {
		return network.Signed{}, &wire.Error{Code: wire.CodeNoAccount, Text: "there is no such account on this server"}
	}
	err = n.changeUser(s.key, func(h *hosted) error {
		// A ban does not cut off those who are attached: that is for the owner
		// to decide apart from the voice space.
		if n.isBlocked(BlockedUser, s.key) || n.isBlocked(BlockedAccount, body.Account) {
			return &wire.Error{Code: wire.CodeBanned, Text: "the owner of the server has blocked you"}
		}
		if banned && h.account != body.Account {
			return &wire.Error{Code: wire.CodeBanned, Text: "the account is banned"}
		}
		h.account = body.Account
		return nil
	})
	if err != nil {
		return network.Signed{}, err
	}
	now := time.Now()
	return network.SignTicket(n.key, network.Ticket{User: s.key, Issued: now.UnixMilli(), Expires: now.Add(network.TicketTTL).UnixMilli()}, now)
}

// filesFor lets the user keep files for friends on this server.
func (n *Node) filesFor(s *session) (wire.Files, error) {
	if err := limited(s.limits.resolves); err != nil {
		return wire.Files{}, err
	}
	var files wire.Files
	if n.files != nil {
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Second)
		defer cancel()
		var err error
		if files, err = n.files(ctx, n.user(s.key).account); err != nil {
			log.Printf("network: cannot open the files to a user: %v", err)
			return wire.Files{}, &wire.Error{Code: wire.CodeUnavailable, Text: "the files are not available"}
		}
	}
	if files.Port == 0 {
		return wire.Files{}, &wire.Error{Code: wire.CodeNoFiles, Text: "this server keeps no files"}
	}
	return files, nil
}

func limited(limiter *rate.Limiter) error {
	if limiter.Allow() {
		return nil
	}
	return &wire.Error{Code: codeRate, Text: "too many requests", RetryAfter: int(1/float64(limiter.Limit())) + 1}
}

func (n *Node) resolveFor(s *session, frame wire.Frame) error {
	body, err := read[wire.Resolve](frame)
	if err != nil {
		return err
	}
	if err := limited(s.limits.resolves); err != nil {
		return err
	}
	n.work(func() { // it takes seconds; other commands must not wait
		ctx, cancel := context.WithTimeout(s.ctx, resolveTimeout)
		defer cancel()
		found, err := n.Resolve(ctx, body.Key, body.Fresh)
		if err != nil {
			s.refuse(frame.Request(), wire.CodeNotFound, err.Error())
			return
		}
		s.post("resolved", frame.Request(), wire.Resolved{User: found.Signed})
	})
	return nil
}

func (n *Node) sendFor(s *session, frame wire.Frame) (wire.Status, error) {
	body, err := read[wire.Send](frame)
	if err != nil {
		return wire.Status{}, err
	}
	limiter := s.limits.sends
	if body.Receipt {
		limiter = s.limits.receipts
	}
	if err := limited(limiter); err != nil {
		return wire.Status{}, err
	}
	now := time.Now()
	if body.To.IsZero() || network.CheckCiphertext(body.Ciphertext) != nil || body.Expires <= now.UnixMilli() {
		return wire.Status{}, &wire.Error{Code: codeRefused, Text: "wrong message"}
	}
	m := outgoing{
		sender: s.key, to: body.To, msg: network.MessageID(body.Ciphertext), ciphertext: body.Ciphertext,
		expires: min(body.Expires, now.Add(network.MessageTTL).UnixMilli()),
	}
	state, err := n.store.queue(m, now)
	if errors.Is(err, errQueueFull) {
		return wire.Status{}, &wire.Error{Code: wire.CodeFull, Text: err.Error()}
	}
	if err != nil {
		log.Printf("network: cannot queue a message: %v", err)
		return wire.Status{}, &wire.Error{Code: wire.CodeUnavailable, Text: "the message was not saved"}
	}
	n.counters.add("mail.accepted", 1)
	n.wakeQueue()
	return wire.Status{Msg: m.msg, State: state}, nil
}

func (n *Node) notify(key network.ID, status wire.Status) {
	for _, s := range n.devices(key) {
		s.post("status", wire.NewRequestID(), status)
	}
}

func (n *Node) openMailbox(s *session, frame wire.Frame) (wire.MailboxOpened, error) {
	body, err := read[wire.MailboxOpen](frame)
	if err != nil {
		return wire.MailboxOpened{}, err
	}
	now := time.Now()
	ticket, err := network.OpenTicket(body.Ticket, now)
	if errors.Is(err, network.ErrExpired) {
		return wire.MailboxOpened{}, &wire.Error{Code: wire.CodeTicketExpired, Text: "the ticket has expired"}
	}
	if err != nil || ticket.User != s.key {
		return wire.MailboxOpened{}, &wire.Error{Code: codeRefused, Text: "wrong ticket"}
	}
	err = n.changeUser(s.key, func(h *hosted) error {
		if n.isBlocked(BlockedUser, s.key) || n.isBlocked(BlockedServer, ticket.Discovery) {
			return &wire.Error{Code: wire.CodeBanned, Text: "the owner of the server has blocked you or your server"}
		}
		if !h.hasMailbox(now) {
			all, same := 0, 0
			n.mu.Lock()
			for _, other := range n.hosted {
				if other.hasMailbox(now) {
					all++
					if other.discovery == ticket.Discovery {
						same++
					}
				}
			}
			n.mu.Unlock()
			if all >= maxHosted || ticket.Discovery != n.id && same >= maxPerDiscovery {
				return &wire.Error{Code: wire.CodeFull, Text: "no room for a mailbox"}
			}
		}
		h.discovery, h.mailboxUntil = ticket.Discovery, max(h.mailboxUntil, ticket.Expires)
		return nil
	})
	return wire.MailboxOpened{Quota: maxMail, Expires: ticket.Expires}, err
}

func (n *Node) publish(s *session, frame wire.Frame) error {
	body, err := read[wire.Publish](frame)
	if err != nil {
		return err
	}
	record, err := network.OpenUser(body.User, time.Now())
	if err != nil || record.Key != s.key {
		return &wire.Error{Code: codeRefused, Text: "wrong user record"}
	}
	changed := false
	err = n.changeUser(s.key, func(h *hosted) error {
		if !h.attached() && h.mailboxUntil == 0 {
			return &wire.Error{Code: wire.CodeNotAttached, Text: "attach or open a mailbox first"}
		}
		if record.Version < h.record.Version || record.Version == h.record.Version && !slices.Equal(body.User.Body, h.signed.Body) {
			return &wire.Error{Code: wire.CodeOldRecord, Text: "a newer record is known", Record: &h.signed}
		}
		changed = h.record.Version != record.Version
		h.signed, h.record = body.User, record
		return nil
	})
	if err == nil && changed {
		for _, other := range n.devices(s.key) {
			if other != s && other.device != (network.NoteID{}) {
				other.post("own_record", wire.NewRequestID(), body.User)
			}
		}
	}
	return err
}

// keepMail puts a message into a mailbox of this server. An error means that
// nothing certain can be answered.
func (n *Node) keepMail(put network.Put, ciphertext []byte, source network.ID) (network.ReplyCode, error) {
	if n.store == nil {
		return network.ReplyNotHere, nil
	}
	n.mailMu.Lock()
	defer n.mailMu.Unlock()
	had, err := n.store.hasMail(put.To, put.Msg)
	if err != nil || had {
		return network.ReplyStored, err
	}
	h := n.user(put.To)
	// The old mailbox of a user who has moved gives out what it has, but
	// takes nothing new.
	if !n.mailbox || !h.hasMailbox(time.Now()) || !slices.Contains(h.record.Mailbox, n.id) {
		return network.ReplyNotHere, nil
	}
	saved, err := n.store.saveMail(put, ciphertext, source)
	if err != nil {
		return "", err
	}
	if !saved {
		return network.ReplyFull, nil
	}
	for _, s := range n.devices(put.To) {
		n.pushMail(s)
	}
	return network.ReplyStored, nil
}

// pushMail runs under mailMu. Reserve the live deliveries before another
// device can clear the mailbox. Only the session owns its pending ciphertext.
func (n *Node) pushMail(s *session) {
	if !s.mail {
		return
	}
	limit := mailWindow - len(s.unacked) - len(s.pending)
	if len(n.devices(s.key)) > 1 {
		limit = maxMail + 1 - len(s.pending)
	}
	var messages []mail
	var err error
	if limit > 0 {
		messages, err = n.store.mailAfter(s.key, s.last, limit)
	}
	if err != nil {
		log.Printf("network: cannot read a mailbox: %v", err)
		s.cancel(err)
		return
	}
	if len(s.pending)+len(messages) > maxMail {
		s.cancel(errors.New("device is too slow to read its mail"))
		return
	}
	if len(messages) > 0 {
		s.last = messages[len(messages)-1].seq
		s.pending = append(s.pending, messages...)
	}
	for len(s.pending) > 0 && len(s.unacked) < mailWindow {
		m := s.pending[0]
		s.pending[0] = mail{}
		s.pending = s.pending[1:]
		s.unacked[m.Msg] = true
		s.post("message", wire.NewRequestID(), m.Mail)
	}
}

func (n *Node) usersStatus() string {
	if n.store == nil {
		return ""
	}
	attached, mailboxes, now := 0, 0, time.Now()
	for _, h := range n.hosted {
		if h.attached() {
			attached++
		}
		if h.hasMailbox(now) {
			mailboxes++
		}
	}
	return fmt.Sprintf("attached users: %d, mailboxes: %d, online: %d\n", attached, mailboxes, len(n.sessions))
}

func (n *Node) mailStatus() string {
	if n.store == nil {
		return ""
	}
	mail, queued, err := n.store.counts()
	if err != nil {
		return "mail: " + err.Error() + "\n"
	}
	late, size, err := n.store.details()
	if err != nil {
		return "mail: " + err.Error() + "\n"
	}
	return fmt.Sprintf("messages in mailboxes: %d\nwaiting to be sent: %d, after several attempts: %d\ndatabase: %.1f MB\n", mail, queued, late, float64(size)/(1<<20))
}
