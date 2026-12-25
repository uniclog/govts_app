package client

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// maxSending is how many people get their messages at the same time: a search
// for one of them must not hold up the others.
const maxSending = 8

// rest is a pause after an error with one person.
type rest struct {
	until time.Time
	pause time.Duration
}

func (c *Client) handleStatus(status wire.Status) {
	if err := c.saveState(status.Msg, status.State); err != nil {
		c.config.Log(fmt.Sprintf("a status was not saved: %v", err))
	}
}

func (c *Client) saveState(msg network.MsgID, state wire.SendState) error {
	var note *Note
	var err error
	switch state {
	case wire.StateStored:
		note, err = c.store.storedAt(msg, time.Now().Add(c.config.Repeat))
	case wire.StateFailed:
		note, err = c.store.failed(msg)
	}
	if err == nil && note != nil {
		c.tellStatus(*note)
	}
	return err
}

func (c *Client) runSender() {
	var sending sync.WaitGroup
	defer sending.Wait()
	for {
		next, err := c.sendDue(&sending)
		if err != nil {
			c.config.Log(fmt.Sprintf("the queue cannot be read: %v", err))
			next = time.Now().Add(10 * c.config.Pause)
		}
		if !c.sleep(time.Until(next), c.sending) {
			return
		}
	}
}

// sendDue starts sending what can be sent now and returns when to look again.
func (c *Client) sendDue(sending *sync.WaitGroup) (time.Time, error) {
	now := time.Now()
	expired, err := c.store.failExpired(now)
	if err != nil {
		return now, err
	}
	c.tellStatus(expired...)
	queue, next, err := c.store.unsent(now)
	if err != nil {
		return now, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	home := c.homeConn()
	// Only queued, unconfirmed messages need a connection marker.
	if len(c.accepted) > 0 {
		accepted := make(map[int64]*Conn)
		for _, o := range queue {
			if home != nil && !o.stored && c.accepted[o.seq] == home {
				accepted[o.seq] = home
			}
		}
		c.accepted = accepted
	}
	if home == nil {
		return next, nil // a new connection wakes us
	}
	later := func(t time.Time) bool {
		if !now.Before(t) {
			return false
		}
		if t.Before(next) {
			next = t
		}
		return true
	}
	var order []network.ID
	due := map[network.ID][]outgoing{}
	for _, o := range queue {
		// After a new connection a message that was only accepted is sent
		// again, because its status could be lost.
		if c.busy[o.peer] || !o.stored && c.accepted[o.seq] == home || later(c.resting[o.peer].until) || later(c.limited[o.receipt]) {
			continue
		}
		if due[o.peer] == nil {
			if len(c.busy)+len(order) >= maxSending {
				continue // whoever finishes wakes us
			}
			order = append(order, o.peer)
		}
		due[o.peer] = append(due[o.peer], o)
	}
	for _, peer := range order {
		c.busy[peer] = true
		sending.Go(func() {
			c.sendTo(home, peer, due[peer])
			c.mu.Lock()
			delete(c.busy, peer)
			c.mu.Unlock()
			wake(c.sending)
		})
	}
	return next, nil
}

// sendTo sends messages to one person, in turn.
func (c *Client) sendTo(home *Conn, peer network.ID, messages []outgoing) {
	repeated := false
	for _, o := range messages {
		repeated = repeated || o.stored
	}
	user, err := c.resolve(home, peer, repeated)
	for _, o := range messages {
		if err != nil {
			break
		}
		c.mu.Lock()
		wait := time.Now().Before(c.limited[o.receipt])
		c.mu.Unlock()
		if wait {
			continue
		}
		err = c.sendOne(home, user, o)
		var refused *wire.Error
		if errors.As(err, &refused) && refused.Code == wire.CodeRate {
			c.mu.Lock()
			c.limited[o.receipt] = time.Now().Add(time.Duration(max(refused.RetryAfter, 1)) * time.Second)
			c.mu.Unlock()
			err = nil // the others may still go: receipts have their own limit
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		delete(c.resting, peer)
		return
	}
	if c.ctx.Err() != nil || home.ctx.Err() != nil {
		return // a new connection starts anew
	}
	pause := min(max(2*c.resting[peer].pause, 10*c.config.Pause), 600*c.config.Pause)
	c.resting[peer] = rest{time.Now().Add(pause), pause}
	c.config.Log(fmt.Sprintf("messages wait: %v", err))
	if IsCode(err, wire.CodeNotAttached) {
		home.cancel(err) // the next connection attaches again
	}
}

func (c *Client) sendOne(home *Conn, user network.User, o outgoing) error {
	if o.stored {
		if err := c.store.unseal(o, c.config.Repeat); err != nil {
			return err
		}
	}
	send, ok, err := c.store.seal(o, c.keys, user)
	if err != nil || !ok {
		return err
	}
	ctx, cancel := context.WithTimeout(c.ctx, answerTimeout)
	defer cancel()
	state, err := home.Send(ctx, send)
	if err != nil {
		if ctx.Err() != nil {
			c.isSlow(home)
		}
		return err
	}
	if !o.stored && state == wire.StateQueued {
		c.mu.Lock()
		c.accepted[o.seq] = home
		c.mu.Unlock()
	}
	if o.stored { // it was sent again; the status does not change
		return c.store.postpone(o.seq, time.Now().Add(c.config.Repeat))
	}
	return c.saveState(network.MessageID(send.Ciphertext), state)
}

// resolve returns a person's record: the saved one, or a new one when
// messages are not confirmed for long and the person may have moved.
func (c *Client) resolve(home *Conn, key network.ID, fresh bool) (network.User, error) {
	saved, ok := c.store.record(key, time.Now())
	if ok && !fresh {
		return saved, nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, answerTimeout)
	defer cancel()
	user, signed, err := home.Resolve(ctx, key, fresh)
	if err != nil {
		if ctx.Err() != nil {
			c.isSlow(home)
		}
		if ok {
			return saved, nil
		}
		return network.User{}, err
	}
	if ok && user.Version < saved.Version {
		return saved, nil
	}
	return user, c.store.saveRecord(key, signed)
}
