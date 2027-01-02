package client

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	requestTimeout = 15 * time.Second
	// answerTimeout is how long a Discovery server may think before the client
	// tries another one. A search takes the server up to ten seconds.
	answerTimeout = 12 * time.Second
	// renewAfter is when to get a new ticket and extend the mailboxes.
	renewAfter = 24 * time.Hour
	// recordRenewAfter is when to sign the same record again.
	recordRenewAfter = 7 * 24 * time.Hour
	// longestPauses bounds the pause between attempts to connect: with the
	// first one of a second it is five minutes.
	longestPauses = 300
)

var errRegistrationChanged = errors.New("the registration changed")

const ProblemRecordTooLarge = "record_too_large"

var errRecordTooLarge = errors.New(ProblemRecordTooLarge)

// link is the work with one server for as long as the user needs it.
type link struct {
	id     network.ID
	ctx    context.Context
	cancel context.CancelFunc
	woken  chan struct{}

	// These are guarded by Client.mu.
	conn      *Conn // set while the server works
	problem   string
	published []byte    // the signed body acknowledged by this server
	slow      time.Time // when the server last failed to answer in time
}

// readRecord reads the user's own record. It may have expired, but its
// version is still needed.
func readRecord(signed network.Signed) (record network.User, err error) {
	if len(signed.Body) > 0 {
		err = json.Unmarshal(signed.Body, &record)
	}
	return record, err
}

// changeServers changes the user's servers in the database and in memory, and
// connects to what is new.
func (c *Client) changeServers(change func(map[network.ID]server) error) error {
	c.recordMu.Lock()
	err := func() error {
		c.mu.Lock()
		next := map[network.ID]server{}
		for id, s := range c.servers {
			next[id] = s
		}
		err := change(next)
		c.mu.Unlock()
		if err != nil {
			return err
		}
		err = c.store.tx(func(tx *sql.Tx) error {
			for id, s := range next {
				if err := saveServer(tx, s); err != nil {
					return fmt.Errorf("save server %s: %w", id, err)
				}
			}
			for id := range c.servers {
				if _, ok := next[id]; !ok {
					if _, err := tx.Exec(`DELETE FROM servers WHERE id=?`, id[:]); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.servers = next
		c.mu.Unlock()
		return nil
	}()
	c.recordMu.Unlock()
	if err != nil {
		return err
	}
	c.reconcile()
	c.tell(Event{Kind: EventState})
	return nil
}

// changeServer changes one server that is still needed.
func (c *Client) changeServer(id network.ID, change func(*server)) error {
	return c.changeServers(func(servers map[network.ID]server) error {
		if s, ok := servers[id]; ok {
			change(&s)
			servers[id] = s
		}
		return nil
	})
}

func (c *Client) server(id network.ID) (server, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.servers[id]
	return s, ok && !c.replaced && s.wanted(time.Now())
}

// reconcile starts and stops the work with servers.
func (c *Client) reconcile() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for id, l := range c.links {
		if s, ok := c.servers[id]; !ok || c.replaced || !s.wanted(now) {
			l.cancel()
			delete(c.links, id)
		}
	}
	if c.replaced || c.ctx.Err() != nil {
		return
	}
	for id, s := range c.servers {
		if c.links[id] != nil || !s.wanted(now) {
			continue
		}
		l := &link{id: id, woken: make(chan struct{}, 1)}
		l.ctx, l.cancel = context.WithCancel(c.ctx)
		c.links[id] = l
		c.all.Go(func() { c.keep(l) })
	}
}

// visit serializes reconnects for this device. It returns nil when ctx ends.
func (c *Client) visit(ctx context.Context, id network.ID) (leave func()) {
	c.mu.Lock()
	place := c.visits[id]
	if place == nil {
		place = make(chan struct{}, 1)
		c.visits[id] = place
	}
	c.mu.Unlock()
	select {
	case place <- struct{}{}:
		return func() { <-place }
	case <-ctx.Done():
		return nil
	}
}

func (c *Client) version() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.signed.Body) == 0 {
		return 0 // the version was only learnt from a server
	}
	return c.record.Version
}

// keep holds a connection to a server and restores it after a break.
func (c *Client) keep(l *link) {
	defer l.cancel()
	leave := c.visit(l.ctx, l.id)
	if leave == nil {
		return
	}
	defer leave()
	pause := c.config.Pause
	for l.ctx.Err() == nil {
		s, wanted := c.server(l.id)
		if !wanted {
			c.forget(l.id)
			return
		}
		conn, err := dial(l.ctx, s.Relay, c.keys, c.version(), c.device, Events{
			Mail: c.handleMail, Status: c.handleStatus, DeviceCall: c.handleDeviceCall,
			OwnRecord: func(record network.Signed) {
				if err := c.learnRecord(&record, true); err != nil {
					c.config.Log("cannot save account record: " + err.Error())
				}
			},
		})
		if err == nil {
			if err = c.tend(l, conn, true); err == nil {
				pause = c.config.Pause
				err = c.stay(l, conn)
			}
			c.mu.Lock()
			l.conn = nil
			c.mu.Unlock()
			conn.Close()
		}
		if l.ctx.Err() != nil {
			return
		}
		if errors.Is(err, errRegistrationChanged) {
			// A new registration needs a fresh attachment, not an error report.
			continue
		}
		if IsCode(err, wire.CodeReplaced) {
			if s.retiring {
				// A newer device may have taken this server back.
				return
			}
			c.stopReplaced()
			return
		}
		c.config.Log(fmt.Sprintf("server %s: %v", s.Addr, err))
		c.setProblem(l, problemOf(err))
		if IsCode(err, wire.CodeNoAccount) || IsCode(err, wire.CodeBanned) {
			pause = longestPauses * c.config.Pause // it will not pass by itself
		}
		timer := time.NewTimer(pause + rand.N(pause/5+1))
		pause = min(pause*2, longestPauses*c.config.Pause)
		select {
		case <-timer.C:
		case <-l.woken:
			pause = c.config.Pause
		case <-l.ctx.Done():
		}
		timer.Stop()
	}
}

func problemOf(err error) string {
	var refused *wire.Error
	if errors.As(err, &refused) {
		return refused.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func (c *Client) setProblem(l *link, problem string) {
	c.mu.Lock()
	same := l.problem == problem
	l.problem = problem
	c.mu.Unlock()
	if !same {
		c.tell(Event{Kind: EventState})
	}
}

// stay looks after a working connection until it ends.
func (c *Client) stay(l *link, conn *Conn) error {
	c.mu.Lock()
	l.conn, l.problem = conn, ""
	if c.servers[l.id].home > 0 {
		clear(c.resting) // another connection may find those who were not found
	}
	if !slices.Equal(l.published, c.signed.Body) {
		wake(l.woken) // the record changed in the meantime
	}
	c.mu.Unlock()
	c.tell(Event{Kind: EventState})
	wake(c.sending)
	renew := time.NewTicker(renewAfter)
	defer renew.Stop()
	defer c.tell(Event{Kind: EventState})
	for {
		attach := false
		select {
		case <-conn.Done():
			return conn.Err()
		case <-l.ctx.Done():
			return l.ctx.Err()
		case <-renew.C:
			attach = true
		case <-l.woken:
		}
		if _, wanted := c.server(l.id); !wanted {
			return errors.New("the server is not needed any more")
		}
		if err := c.tend(l, conn, attach); err != nil {
			return err
		}
	}
}

func (c *Client) forget(id network.ID) {
	err := c.changeServers(func(servers map[network.ID]server) error {
		if !servers[id].wanted(time.Now()) {
			delete(servers, id)
		}
		return nil
	})
	if err != nil {
		c.config.Log(fmt.Sprintf("cannot forget a server: %v", err))
	}
}

// tend does what a server needs: attaches the user, opens the mailbox,
// publishes the record and asks for mail. All of it may be repeated.
func (c *Client) tend(l *link, conn *Conn, attach bool) error {
	ctx, cancel := context.WithTimeout(l.ctx, 3*requestTimeout)
	defer cancel()
	s, _ := c.server(l.id)
	if s.retiring || s.home == 0 && conn.shared.Load() {
		if err := conn.retire(ctx); err != nil {
			return fmt.Errorf("retire: %w", err)
		}
		if err := c.changeServers(func(servers map[network.ID]server) error {
			if servers[l.id].home == 0 {
				delete(servers, l.id)
			}
			return nil
		}); err != nil {
			return err
		}
		return errRegistrationChanged
	}
	if attach {
		if err := c.learnRecord(conn.Ready.Record, conn.device != (network.NoteID{})); err != nil {
			return err
		}
	}
	if s.home == 0 && len(s.ticket.Body) > 0 {
		// Stop the registration but keep reading messages sent to the old address.
		if err := conn.Detach(ctx); err != nil && !IsCode(err, wire.CodeNotAttached) {
			return fmt.Errorf("detach: %w", err)
		}
		if err := c.changeServer(l.id, func(s *server) {
			if s.home == 0 {
				s.ticket, s.ticketUntil = network.Signed{}, 0
			}
		}); err != nil {
			return err
		}
	}
	if s.home > 0 && (attach || !s.attached()) {
		ticket, err := conn.Attach(ctx, c.config.Account)
		if err != nil {
			return fmt.Errorf("attach: %w", err)
		}
		opened, err := network.OpenTicket(ticket, time.Now())
		if err != nil {
			return fmt.Errorf("ticket: %w", err)
		}
		if err := c.changeServer(l.id, func(s *server) { s.ticket, s.ticketUntil = ticket, opened.Expires }); err != nil {
			return err
		}
	}
	if err := c.tendMailbox(ctx, l, conn, attach); err != nil {
		return err
	}
	if err := c.updateRecord(); err != nil {
		// A full account record must not disconnect already published homes.
		// Only the extra registration fails, so Register can withdraw it.
		c.mu.Lock()
		published := slices.Contains(c.record.Discovery, l.id) && (!c.servers[l.id].mailbox || slices.Contains(c.record.Mailbox, l.id))
		c.mu.Unlock()
		if !errors.Is(err, errRecordTooLarge) || !published {
			return err
		}
	}
	if err := c.publish(ctx, l, conn); err != nil {
		return err
	}
	if s, _ = c.server(l.id); !s.retiring && (s.mailbox || attach && s.home == 0 && s.until > time.Now().UnixMilli()) {
		if conn.device != (network.NoteID{}) {
			_, err := request[struct{}](ctx, conn, "mail_start", struct{}{}, "mail_started")
			return err
		}
		return conn.StartMail()
	}
	return nil
}

// tendMailbox opens the mailbox on a server that should have one.
func (c *Client) tendMailbox(ctx context.Context, l *link, conn *Conn, renew bool) error {
	s, _ := c.server(l.id)
	hasRole := conn.Server.Has(network.RoleMailbox)
	wants := s.mailbox || s.home > 0 && hasRole
	if !wants || s.mailbox && !renew && s.until > time.Now().UnixMilli() {
		return nil
	}
	ticket := s.ticket
	if len(ticket.Body) == 0 {
		return nil // the old one still holds, if there was any
	}
	opened, err := conn.OpenMailbox(ctx, ticket)
	if err == nil {
		return c.changeServers(func(servers map[network.ID]server) error {
			s, ok := servers[l.id]
			// A pending reply must not restore a mailbox removed during the request.
			if ok && s.home > 0 {
				s.mailbox, s.until = true, max(s.until, opened.Expires)
				servers[l.id] = s
			}
			return nil
		})
	}
	var refused *wire.Error
	if !errors.As(err, &refused) {
		return fmt.Errorf("mailbox: %w", err)
	}
	c.config.Log(fmt.Sprintf("server %s cannot keep the mail: %v", s.Addr, err))
	return c.changeServer(l.id, func(s *server) { s.mailbox = false })
}

// A local unlink must not remove a server another live device is using.
// The caller holds c.mu.
func (c *Client) keepRegistration(id network.ID) bool {
	s, local := c.servers[id]
	if !local || s.home > 0 {
		return true
	}
	l := c.links[id]
	return l != nil && l.conn != nil && l.conn.shared.Load()
}

// A newer signed address belongs to the account, not to one installation.
// Keep the legacy takeover behavior only on nodes without device support.
func (c *Client) learnRecord(signed *network.Signed, shared bool) error {
	if signed == nil {
		return nil
	}
	known, err := network.OpenUser(*signed, time.Now())
	if errors.Is(err, network.ErrExpired) {
		return nil
	}
	if err != nil || known.Key != c.ID() {
		return errors.New("invalid own record")
	}
	c.recordMu.Lock()
	defer c.recordMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !shared {
		if len(c.signed.Body) == 0 && known.Version > c.record.Version {
			c.record.Version = known.Version
		}
		return nil
	}
	if known.Version < c.record.Version || slices.Equal(c.signed.Body, signed.Body) {
		return nil
	}
	if err := c.store.saveOwnRecord(*signed); err != nil {
		return err
	}
	c.record, c.signed = known, *signed
	for _, l := range c.links {
		if l.conn != nil {
			wake(l.woken)
		}
	}
	return nil
}

func sameServers(a, b []network.ID) bool {
	if len(a) != len(b) {
		return false
	}
	for _, id := range a {
		if !slices.Contains(b, id) {
			return false
		}
	}
	return true
}

// updateRecord signs a new record when the servers have changed or the old one
// is not fresh, and has it published everywhere.
func (c *Client) updateRecord() error {
	c.recordMu.Lock()
	defer c.recordMu.Unlock()
	c.mu.Lock()
	old := c.record
	next := network.User{}
	for _, s := range sortedServers(c.servers) {
		if s.attached() {
			next.Discovery = append(next.Discovery, s.ID)
		}
		if s.home > 0 && s.mailbox && s.until > 0 {
			next.Mailbox = append(next.Mailbox, s.ID)
		}
	}
	// A restored copy can have a subset of the account's selected servers.
	// Keep remote registrations, but never resurrect a locally removed one.
	if old.Expires > time.Now().UnixMilli() {
		for _, id := range old.Discovery {
			if c.keepRegistration(id) && !slices.Contains(next.Discovery, id) {
				next.Discovery = append(next.Discovery, id)
			}
		}
		for _, id := range old.Mailbox {
			if slices.Contains(next.Discovery, id) && !slices.Contains(next.Mailbox, id) {
				next.Mailbox = append(next.Mailbox, id)
			}
		}
	}
	replaced := c.replaced
	c.mu.Unlock()
	if replaced || len(next.Discovery) == 0 || len(next.Mailbox) == 0 {
		return nil // the old record is better than none
	}
	// A different local server order alone must not trigger a publication.
	if sameServers(next.Discovery, old.Discovery) && sameServers(next.Mailbox, old.Mailbox) {
		next.Discovery, next.Mailbox = old.Discovery, old.Mailbox
	}
	now := time.Now()
	same := slices.Equal(old.Discovery, next.Discovery) && slices.Equal(old.Mailbox, next.Mailbox)
	if same && now.Sub(time.UnixMilli(old.Issued)) < recordRenewAfter {
		return nil
	}
	next.Version, next.Since = max(now.UnixMilli(), old.Version+1), now.UnixMilli()
	next.Issued, next.Expires = now.UnixMilli(), now.Add(network.UserTTL).UnixMilli()
	if same {
		next.Since = old.Since
	}
	signed, err := network.SignUser(c.keys, next, now)
	if err != nil {
		if errors.Is(err, network.ErrRecordTooLarge) {
			return errRecordTooLarge
		}
		return fmt.Errorf("cannot sign the account record: %w", err)
	}
	// Persist the signed version before a server sees it.
	if err := c.store.saveOwnRecord(signed); err != nil {
		return err
	}
	c.mu.Lock()
	c.record, c.signed = next, signed
	for _, l := range c.links {
		if l.conn != nil {
			wake(l.woken)
		}
	}
	c.mu.Unlock()
	c.tell(Event{Kind: EventState})
	return nil
}

// publish gives the record to a server that does not have it yet.
func (c *Client) publish(ctx context.Context, l *link, conn *Conn) error {
	c.mu.Lock()
	signed, published := c.signed, l.published
	fresh := l.conn == conn
	c.mu.Unlock()
	if len(signed.Body) == 0 || fresh && slices.Equal(published, signed.Body) {
		return nil
	}
	err := conn.Publish(ctx, signed)
	var refused *wire.Error
	if errors.As(err, &refused) && refused.Code == wire.CodeOldRecord {
		if conn.device != (network.NoteID{}) && refused.Record != nil {
			if err := c.learnRecord(refused.Record, true); err != nil {
				return err
			}
			wake(l.woken)
			return nil
		}
		return &wire.Error{Code: wire.CodeReplaced, Text: "another device has published a record"}
	}
	if IsCode(err, wire.CodeNotAttached) {
		return nil // a former server that has already forgotten the user
	}
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	c.mu.Lock()
	l.published = signed.Body
	c.mu.Unlock()
	return nil
}

// homeConn returns the connection that messages leave by. The caller holds mu.
func (c *Client) homeConn() *Conn {
	var slow *Conn
	for _, s := range sortedServers(c.servers) {
		l := c.links[s.ID]
		if s.home == 0 || l == nil || l.conn == nil {
			continue
		}
		if time.Since(l.slow) > time.Minute {
			return l.conn
		}
		if slow == nil {
			slow = l.conn
		}
	}
	return slow
}

func (c *Client) isSlow(conn *Conn) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.links[conn.Server.ID]; l != nil && l.conn == conn {
		l.slow = time.Now()
	}
}
