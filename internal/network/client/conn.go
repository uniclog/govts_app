// Package client is the user's side of the Sonoryx network.
package client

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	handshakeTimeout = 10 * time.Second
	pingInterval     = 30 * time.Second
	sendTimeout      = 30 * time.Second
)

// Events are called one after another from one goroutine, so they may use the
// connection.
type Events struct {
	Mail       func(*Conn, wire.Mail)
	Status     func(wire.Status)
	DeviceCall func(wire.Mail)
	OwnRecord  func(network.Signed)
}

// Conn is a connection to one server on which both sides proved their keys.
type Conn struct {
	Server network.Server
	Ready  wire.ClientReady
	device network.NoteID // zero for a legacy connection
	shared atomic.Bool

	ws     *wire.Conn
	user   network.ID
	ctx    context.Context
	cancel context.CancelCauseFunc

	host    string // what the user has connected to
	filesMu sync.Mutex
	files   wire.Files
	filesAt time.Time

	mu      sync.Mutex
	waiting map[wire.RequestID]chan wire.Frame
	pending []wire.Frame // events not handled yet
	arrived chan struct{}
}

// Dial connects to a server and shows it the user's key once the server has
// proved its own. Direct callers use the original single-session protocol.
func Dial(ctx context.Context, relay network.Relay, keys *network.ChatKeys, version int64, events Events) (*Conn, error) {
	return dial(ctx, relay, keys, version, network.NoteID{}, events)
}

func dial(ctx context.Context, relay network.Relay, keys *network.ChatKeys, version int64, device network.NoteID, events Events) (*Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	ws, err := wire.Dial(ctx, relay.Addr, wire.ClientPath)
	if err != nil {
		return nil, err
	}
	host, _, err := net.SplitHostPort(relay.Addr)
	if err != nil {
		ws.Drop()
		return nil, err
	}
	c := &Conn{ws: ws, host: host, user: keys.ID(), waiting: map[wire.RequestID]chan wire.Frame{}, arrived: make(chan struct{}, 1)}
	if err := c.greet(ctx, relay.ID, keys, version, device); err != nil {
		ws.Drop()
		return nil, err
	}
	c.ctx, c.cancel = context.WithCancelCause(context.Background())
	go c.read()
	go c.handle(events)
	go c.keepAlive()
	return c, nil
}

func (c *Conn) greet(ctx context.Context, server network.ID, keys *network.ChatKeys, version int64, device network.NoteID) error {
	id := wire.NewRequestID()
	if err := c.ws.Send(ctx, "hello", id, wire.ClientHello{Versions: []int{1}}); err != nil {
		return err
	}
	welcome, err := receive[wire.ClientWelcome](ctx, c.ws, "hello", id)
	if err != nil {
		return err
	}
	if !network.CheckServerProof(server, c.ws.Binding(), welcome.Sig) {
		return errors.New("the server did not prove its key")
	}
	if c.Server, err = network.OpenServer(welcome.Record, time.Now()); err != nil {
		return fmt.Errorf("server record: %w", err)
	}
	if c.Server.ID != server || welcome.Version != 1 {
		return errors.New("wrong server record or version")
	}
	auth := wire.ClientAuth{Key: keys.ID(), Sig: keys.ClientProof(server, c.ws.Binding()), Version: version}
	if welcome.MultiDevice && device != (network.NoteID{}) {
		c.device = device
		auth.Device = &c.device
	}
	if err := c.ws.Send(ctx, "auth", id, auth); err != nil {
		return err
	}
	c.Ready, err = receive[wire.ClientReady](ctx, c.ws, "ready", id)
	c.shared.Store(c.Ready.Shared)
	return err
}

func receive[T any](ctx context.Context, ws *wire.Conn, kind string, id wire.RequestID) (T, error) {
	var body T
	frame, err := ws.Receive(ctx)
	if err != nil {
		return body, err
	}
	if frame.Request() != id {
		return body, errors.New("an answer to another request")
	}
	return decode[T](frame, kind)
}

func decode[T any](frame wire.Frame, kind string) (T, error) {
	var body T
	if frame.Type == "error" {
		problem := &wire.Error{}
		if err := json.Unmarshal(frame.Body, problem); err != nil {
			return body, err
		}
		return body, problem
	}
	if frame.Type != kind {
		return body, fmt.Errorf("expected %s, got %.32q", kind, frame.Type)
	}
	return body, json.Unmarshal(frame.Body, &body)
}

func (c *Conn) read() {
	for {
		frame, err := c.ws.Receive(c.ctx)
		if err != nil {
			c.cancel(err)
			c.ws.Drop()
			return
		}
		c.mu.Lock()
		waiting := c.waiting[frame.Request()]
		delete(c.waiting, frame.Request())
		if waiting == nil {
			c.pending = append(c.pending, frame)
		}
		c.mu.Unlock()
		if waiting != nil {
			waiting <- frame // it has room for one
			continue
		}
		select {
		case c.arrived <- struct{}{}:
		default:
		}
	}
}

func (c *Conn) handle(events Events) {
	for {
		c.mu.Lock()
		pending := c.pending
		c.pending = nil
		c.mu.Unlock()
		for _, frame := range pending {
			switch frame.Type {
			case "shared":
				if shared, err := decode[bool](frame, "shared"); err == nil {
					c.shared.Store(shared)
				}
			case "own_record":
				if record, err := decode[network.Signed](frame, "own_record"); err == nil && events.OwnRecord != nil {
					events.OwnRecord(record)
				}
			case "device_call":
				if mail, err := decode[wire.Mail](frame, "device_call"); err == nil && events.DeviceCall != nil {
					events.DeviceCall(mail)
				}
			case "message":
				if mail, err := decode[wire.Mail](frame, "message"); err == nil && events.Mail != nil {
					events.Mail(c, mail)
				}
			case "status":
				if status, err := decode[wire.Status](frame, "status"); err == nil && events.Status != nil {
					events.Status(status)
				}
			case "error":
				if _, err := decode[struct{}](frame, ""); IsCode(err, wire.CodeReplaced) {
					c.cancel(err)
				}
			}
		}
		select {
		case <-c.arrived:
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *Conn) keepAlive() {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
		case <-c.ctx.Done():
			return
		}
		ctx, cancel := context.WithTimeout(c.ctx, pingInterval)
		err := c.ws.Ping(ctx)
		cancel()
		if err != nil {
			c.cancel(err)
			c.ws.Drop()
			return
		}
	}
}

// Done is closed when the connection is gone; Err then tells why.
func (c *Conn) Done() <-chan struct{} { return c.ctx.Done() }

func (c *Conn) Err() error { return context.Cause(c.ctx) }

func (c *Conn) Close() {
	c.cancel(errors.New("closed"))
	c.ws.Close("")
}

// IsCode reports whether a server refused with this code.
func IsCode(err error, code string) bool {
	var refused *wire.Error
	return errors.As(err, &refused) && refused.Code == code
}

func (c *Conn) post(kind string, id wire.RequestID, body any) error {
	ctx, cancel := context.WithTimeout(c.ctx, sendTimeout)
	defer cancel()
	return c.ws.Send(ctx, kind, id, body)
}

func request[T any](ctx context.Context, c *Conn, kind string, body any, answer string) (T, error) {
	var none T
	id, waiting := wire.NewRequestID(), make(chan wire.Frame, 1)
	c.mu.Lock()
	c.waiting[id] = waiting
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}()
	if err := c.post(kind, id, body); err != nil {
		return none, err
	}
	select {
	case frame := <-waiting:
		return decode[T](frame, answer)
	case <-ctx.Done():
		return none, ctx.Err()
	case <-c.ctx.Done():
		return none, c.Err()
	}
}

// Attach ties the user to an account on the server and returns a ticket for
// mailboxes.
func (c *Conn) Attach(ctx context.Context, account ed25519.PrivateKey) (network.Signed, error) {
	body := wire.Attach{Account: network.PublicID(account), Sig: network.AccountProof(account, c.Server.ID, c.user, c.ws.Binding())}
	attached, err := request[wire.Attached](ctx, c, "attach", body, "attached")
	return attached.Ticket, err
}

func (c *Conn) Detach(ctx context.Context) error {
	_, err := request[struct{}](ctx, c, "detach", struct{}{}, "detached")
	return err
}

func (c *Conn) retire(ctx context.Context) error {
	_, err := request[struct{}](ctx, c, "retire", struct{}{}, "retired")
	if IsCode(err, "unsupported") {
		// Older nodes only support detach. mailbox_close would delete queued mail.
		if !c.Server.Has(network.RoleDiscovery) {
			return nil
		}
		err = c.Detach(ctx)
		if IsCode(err, wire.CodeNotAttached) {
			return nil
		}
	}
	return err
}

// Servers returns other servers that can keep the user's mail.
func (c *Conn) Servers(ctx context.Context) ([]network.Server, error) {
	list, err := request[wire.ServersList](ctx, c, "servers", struct{}{}, "servers_list")
	var servers []network.Server
	for _, signed := range list.Servers {
		if server, err := network.OpenServer(signed, time.Now()); err == nil && server.Reachable() && server.Has(network.RoleMailbox) {
			servers = append(servers, server)
		}
	}
	return servers, err
}

// Resolve finds a user and checks the user's signature.
func (c *Conn) Resolve(ctx context.Context, key network.ID, fresh bool) (network.User, network.Signed, error) {
	resolved, err := request[wire.Resolved](ctx, c, "resolve", wire.Resolve{Key: key, Fresh: fresh}, "resolved")
	if err != nil {
		return network.User{}, network.Signed{}, err
	}
	user, err := network.OpenUser(resolved.User, time.Now())
	if err == nil && user.Key != key {
		err = errors.New("the server returned another user")
	}
	return user, resolved.User, err
}

// Send hands a message to the server. From then on the server repeats it. The
// same message may be sent again to learn its state.
func (c *Conn) Send(ctx context.Context, message wire.Send) (wire.SendState, error) {
	status, err := request[wire.Status](ctx, c, "send", message, "accepted")
	if err == nil && status.Msg != network.MessageID(message.Ciphertext) {
		err = errors.New("the server accepted another message")
	}
	return status.State, err
}

func (c *Conn) OpenMailbox(ctx context.Context, ticket network.Signed) (wire.MailboxOpened, error) {
	return request[wire.MailboxOpened](ctx, c, "mailbox_open", wire.MailboxOpen{Ticket: ticket}, "mailbox_opened")
}

func (c *Conn) CloseMailbox(ctx context.Context) error {
	_, err := request[struct{}](ctx, c, "mailbox_close", struct{}{}, "mailbox_closed")
	return err
}

func (c *Conn) Publish(ctx context.Context, user network.Signed) error {
	_, err := request[struct{}](ctx, c, "publish", wire.Publish{User: user}, "published")
	return err
}

// StartMail asks for the mail. Each message must be confirmed with Ack.
func (c *Conn) StartMail() error { return c.post("mail_start", wire.NewRequestID(), struct{}{}) }

// Ack lets the server delete a message. Save the message first.
func (c *Conn) Ack(msg network.MsgID) error {
	return c.post("ack", wire.NewRequestID(), wire.Ack{Msg: msg})
}
