package client

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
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
	// lostFailures is how many attempts in a row must fail before a mailbox
	// can be lost: after a long break the first ones prove nothing.
	lostFailures = 6
)

// link is the work with one server for as long as the user needs it.
type link struct {
	id     network.ID
	ctx    context.Context
	cancel context.CancelFunc
	woken  chan struct{}

	// These are guarded by Client.mu.
	conn      *Conn // set while the server works
	problem   string
	published int64     // the version of the record that the server has
	slow      time.Time // when the server last failed to answer in time
	failures  int       // attempts to connect that failed in a row while another server worked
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
	wake(c.spare)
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

// visit waits until this client has no other connection to the server: a
// second one would look like another device. It returns nil when ctx ends.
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
		conn, err := Dial(l.ctx, s.Relay, c.keys, c.version(), Events{Mail: c.handleMail, Status: c.handleStatus})
		if err == nil {
			if err = c.tend(l, conn, true); err == nil {
				pause = c.config.Pause
				err = c.stay(l, conn)
			}
			c.mu.Lock()
			worked := l.conn != nil
			l.conn = nil
			c.mu.Unlock()
			conn.Close()
			if worked && c.ctx.Err() == nil {
				_ = c.changeServer(l.id, func(s *server) { s.seen = time.Now().UnixMilli() })
			}
		}
		if l.ctx.Err() != nil {
			return
		}
		if IsCode(err, wire.CodeReplaced) {
			c.stopReplaced()
			return
		}
		c.config.Log(fmt.Sprintf("server %s: %v", s.Addr, err))
		c.setProblem(l, problemOf(err))
		c.countFailure(l)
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

func (c *Client) countFailure(l *link) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.homeConn() == nil {
		return // it may be the user's own connection
	}
	if l.failures++; l.failures == lostFailures {
		wake(c.spare)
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
	l.conn, l.problem, l.failures = conn, "", 0
	if c.servers[l.id].home > 0 {
		clear(c.resting) // another connection may find those who were not found
	}
	if l.published != c.record.Version {
		wake(l.woken) // the record changed in the meantime
	}
	c.mu.Unlock()
	c.tell(Event{Kind: EventState})
	wake(c.sending)
	wake(c.spare)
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
		if s, wanted := c.server(l.id); !wanted {
			// Nothing leads here any more: the server may forget the user.
			ctx, cancel := context.WithTimeout(l.ctx, requestTimeout)
			if len(s.ticket.Body) > 0 {
				_ = conn.Detach(ctx)
			}
			_ = conn.CloseMailbox(ctx)
			cancel()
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
	if attach {
		c.learnRecord(conn.Ready.Record)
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
	if attach {
		if err := c.changeServer(l.id, func(s *server) { s.seen = time.Now().UnixMilli() }); err != nil {
			return err
		}
	}
	if err := c.updateRecord(); err != nil {
		return err
	}
	if err := c.publish(ctx, l, conn); err != nil {
		return err
	}
	if s, _ = c.server(l.id); attach && (s.mailbox || s.until > time.Now().UnixMilli()) || s.mailbox {
		return conn.StartMail()
	}
	return nil
}

// tendMailbox opens the mailbox on a server that should have one. The user's
// own servers come first: they take the free places.
func (c *Client) tendMailbox(ctx context.Context, l *link, conn *Conn, renew bool) error {
	s, _ := c.server(l.id)
	hasRole := conn.Server.Has(network.RoleMailbox)
	wants := s.mailbox || s.home > 0 && hasRole && c.freeMailboxes() > 0
	if !wants || s.mailbox && !renew && s.until > time.Now().UnixMilli() {
		return nil
	}
	ticket := c.ticket(l.id)
	if len(ticket.Body) == 0 {
		return nil // the old one still holds, if there was any
	}
	opened, err := conn.OpenMailbox(ctx, ticket)
	if err == nil {
		return c.changeServers(func(servers map[network.ID]server) error {
			s, ok := servers[l.id]
			// A pending reply must not restore a mailbox removed during the request.
			if ok && (s.mailbox || s.home > 0 && countMailboxes(servers) < network.MaxUserMailbox) {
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
	c.mu.Lock()
	c.avoided[l.id] = time.Now().Add(time.Hour)
	c.mu.Unlock()
	return c.changeServer(l.id, func(s *server) { s.mailbox = false })
}

func (c *Client) freeMailboxes() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return network.MaxUserMailbox - countMailboxes(c.servers)
}

func countMailboxes(servers map[network.ID]server) (count int) {
	for _, s := range servers {
		count += boolInt(s.mailbox)
	}
	return count
}

// ticket returns a valid ticket, the server's own one if there is.
func (c *Client) ticket(id network.ID) network.Signed {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().UnixMilli()
	if s := c.servers[id]; s.ticketUntil > now {
		return s.ticket
	}
	for _, s := range sortedServers(c.servers) {
		if s.home > 0 && s.ticketUntil > now {
			return s.ticket
		}
	}
	return network.Signed{}
}

// learnRecord takes over the record that a server keeps when this device has
// none, as after a restored copy.
func (c *Client) learnRecord(signed *network.Signed) {
	if signed == nil {
		return
	}
	known, err := network.OpenUser(*signed, time.Now())
	if err != nil || known.Key != c.ID() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.signed.Body) == 0 && known.Version > c.record.Version {
		c.record.Version, c.former = known.Version, known.Mailbox
	}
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
		if s.mailbox && s.until > 0 {
			next.Mailbox = append(next.Mailbox, s.ID)
		}
	}
	replaced := c.replaced
	c.mu.Unlock()
	if replaced || len(next.Discovery) == 0 || len(next.Mailbox) == 0 {
		return nil // the old record is better than none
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
		return fmt.Errorf("own record: %w", err)
	}
	// It is saved before a server sees it: a version that this device does not
	// remember would look like another device.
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
	signed, version, published := c.signed, c.record.Version, l.published
	fresh := l.conn == conn
	c.mu.Unlock()
	if len(signed.Body) == 0 || fresh && published == version {
		return nil
	}
	err := conn.Publish(ctx, signed)
	var refused *wire.Error
	if errors.As(err, &refused) && refused.Code == wire.CodeOldRecord {
		// The server let us in, so another device has published just now.
		return &wire.Error{Code: wire.CodeReplaced, Text: "another device has published a record"}
	}
	if IsCode(err, wire.CodeNotAttached) {
		return nil // a former server that has already forgotten the user
	}
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	c.mu.Lock()
	l.published = version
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

// runSpare looks for mailboxes when there are not enough and replaces the one
// that has not answered for long.
func (c *Client) runSpare() {
	pause := 5 * c.config.Pause
	for {
		found, need := c.findMailbox()
		wait := time.Hour
		switch {
		case found:
			pause, wait = 5*c.config.Pause, 0
		case need:
			wait = pause
			pause = min(pause*2, time.Hour)
		}
		if !c.sleep(max(wait, c.config.Pause), c.spare) {
			return
		}
	}
}

func (c *Client) findMailbox() (found, need bool) {
	c.mu.Lock()
	home, now := c.homeConn(), time.Now()
	former, offline := c.former, map[network.ID]string{}
	var lost network.ID
	var used []netip.Addr
	mailboxes, waiting := 0, false
	for id, s := range c.servers {
		l := c.links[id]
		online := l != nil && l.conn != nil
		if !online && s.home == 0 && l != nil && l.failures > 0 {
			offline[id] = s.Addr
		}
		if s.mailbox {
			mailboxes++
			if !online && l != nil && l.failures >= lostFailures && now.Sub(time.UnixMilli(s.seen)) > c.config.Lost {
				lost = id
			} else if addr, err := netip.ParseAddrPort(s.Addr); err == nil {
				used = append(used, addr.Addr())
			}
		}
		// The user's own server may still take the place.
		waiting = waiting || s.home > 0 && !s.mailbox && !online && l != nil && l.problem == ""
	}
	c.mu.Unlock()
	enough := mailboxes >= network.MaxUserMailbox && lost.IsZero()
	if home == nil || waiting || enough && len(offline) == 0 {
		return false, home == nil || waiting
	}
	ctx, cancel := context.WithTimeout(c.ctx, 4*requestTimeout)
	defer cancel()
	servers, err := home.Servers(ctx)
	if err != nil {
		return false, true
	}
	for _, candidate := range servers {
		if addr, ok := offline[candidate.ID]; ok && addr != candidate.Addrs[0].String() {
			// The server has moved; the user's record names only its key.
			if err := c.changeServer(candidate.ID, func(s *server) { s.Addr = candidate.Addrs[0].String() }); err != nil {
				return false, true
			}
			return false, true
		}
	}
	if enough {
		return false, false
	}
	used = append(used, home.ws.Remote().Addr())
	rand.Shuffle(len(servers), func(i, j int) { servers[i], servers[j] = servers[j], servers[i] })
	slices.SortStableFunc(servers, func(a, b network.Server) int { // there may be mail in the former ones
		return boolInt(slices.Contains(former, b.ID)) - boolInt(slices.Contains(former, a.ID))
	})
	for _, candidate := range servers {
		addr := candidate.Addrs[0]
		if !c.config.AllowLocal && (!network.IsPublic(addr.Addr()) || slices.ContainsFunc(used, func(other netip.Addr) bool { return sameSubnet(addr.Addr(), other) })) {
			continue
		}
		if c.openMailboxOn(ctx, network.Relay{Addr: addr.String(), ID: candidate.ID}, lost) {
			if err := c.updateRecord(); err != nil {
				c.config.Log(fmt.Sprintf("cannot save a mailbox: %v", err))
			}
			return true, false
		}
	}
	return false, true
}

// openMailboxOn opens a mailbox on a server of the network and keeps it, in
// place of the lost one if there is one.
func (c *Client) openMailboxOn(ctx context.Context, relay network.Relay, lost network.ID) bool {
	c.mu.Lock()
	known, linked, avoid := c.servers[relay.ID], c.links[relay.ID] != nil, c.avoided[relay.ID]
	c.mu.Unlock()
	if known.mailbox || known.home > 0 || time.Now().Before(avoid) {
		return false
	}
	until := known.until
	if !linked { // otherwise the link has opened it before
		visiting, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		leave := c.visit(visiting, relay.ID)
		if leave == nil {
			return false // the user has just added this server
		}
		defer leave()
		conn, err := Dial(ctx, relay, c.keys, c.version(), Events{})
		if err != nil {
			return false
		}
		opened, err := conn.OpenMailbox(ctx, c.ticket(relay.ID))
		conn.Close()
		if err != nil {
			return false
		}
		until = opened.Expires
	}
	err := c.changeServers(func(servers map[network.ID]server) error {
		if old, ok := servers[lost]; ok {
			old.mailbox = false
			servers[lost] = old
		}
		s := servers[relay.ID]
		if s.home > 0 || countMailboxes(servers) >= network.MaxUserMailbox {
			return errors.New("the place is taken")
		}
		s.Relay, s.mailbox, s.until, s.seen = relay, true, until, time.Now().UnixMilli()
		servers[relay.ID] = s
		return nil
	})
	return err == nil
}

func sameSubnet(a, b netip.Addr) bool {
	bits := 64
	if a.Is4() {
		bits = 24
	}
	prefix, err := a.Prefix(bits)
	return err == nil && prefix.Contains(b)
}
