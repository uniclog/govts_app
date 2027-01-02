package client

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

func voiceAddress(server network.Server, now time.Time) string {
	if len(server.Voice) == 0 || server.Expires <= now.UnixMilli() {
		return ""
	}
	return server.Voice[0].String()
}

// Obtain the current signed record, since the connection may predate an
// address check. Older nodes only supply the record at login.
func (c *Client) VoiceAddress(ctx context.Context, id network.ID) (string, error) {
	c.mu.Lock()
	var conn *Conn
	if link := c.links[id]; link != nil && c.servers[id].home > 0 && !c.replaced {
		conn = link.conn
	}
	c.mu.Unlock()
	if conn == nil {
		return "", ErrOffline
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	signed, err := request[network.Signed](ctx, conn, "voice_address", struct{}{}, "voice_address")
	if err != nil {
		var refusal *wire.Error
		if errors.As(err, &refusal) && refusal.Code == "unsupported" {
			return voiceAddress(conn.Server, time.Now()), nil
		}
		return "", err
	}
	record, err := network.OpenServer(signed, time.Now())
	if err != nil || record.ID != id {
		return "", errors.New("invalid call server record")
	}
	return voiceAddress(record, time.Now()), nil
}

func (c *Client) InviteCall(peer network.ID, call network.Call) (Note, error) {
	text, err := json.Marshal(call)
	if err != nil {
		return Note{}, err
	}
	if _, err := network.ParseCall(string(text)); err != nil {
		return Note{}, err
	}
	var note Note
	err = c.store.tx(func(tx *sql.Tx) error {
		note, err = c.store.addMessage(tx, peer, network.MessageCall, SendRequest{Text: string(text)}, nil, time.Now())
		return err
	})
	if err == nil {
		c.tell(Event{Kind: EventMessage, Peer: peer, Note: &note})
		wake(c.sending)
	}
	return note, err
}

// Persist the local card and queue its update in the same transaction.
func (c *Client) UpdateCall(number int64, state string) error {
	var changed *Note
	var update network.CallUpdate
	err := c.store.tx(func(tx *sql.Tx) error {
		note, err := c.store.note(tx, `number=? AND type='call'`, number)
		if err != nil {
			return err
		}
		call, err := network.ParseCall(note.Text)
		if err != nil {
			return err
		}
		// A losing accept attempt must not cancel the conversation that
		// another device has already joined.
		if call.State == "answeredElsewhere" || state == "answeredElsewhere" && note.Mine {
			return nil
		}
		update = network.CallUpdate{ID: note.ID, Caller: note.Mine, State: state}
		changed, err = c.store.applyCallUpdate(tx, note.Peer, update, note.Mine)
		if err != nil || changed == nil || state == "answeredElsewhere" {
			return err
		}
		text, err := json.Marshal(update)
		if err != nil {
			return err
		}
		_, err = c.store.addMessage(tx, note.Peer, network.MessageCallState, SendRequest{Text: string(text)}, nil, time.Now())
		return err
	})
	if err == nil && changed != nil {
		c.tell(Event{Kind: EventStatus, Peer: changed.Peer, Note: changed})
		if state != "answeredElsewhere" {
			wake(c.sending)
		}
		if !changed.Mine && (state == "accepted" || state == "declined") {
			c.notifyDevices(update)
		}
	}
	return err
}

// Seal the decision to our own account. The node only forwards it to live
// connections and cannot change the call ID or the decision.
func (c *Client) notifyDevices(update network.CallUpdate) {
	text, err := json.Marshal(update)
	if err != nil {
		return
	}
	self := network.User{Key: c.ID(), Enc: c.keys.EncKey()}
	ct, err := network.Seal(c.keys, self, network.Message{
		Type: network.MessageCallState, ID: network.NewNoteID(), Sent: time.Now().UnixMilli(), Text: string(text),
	})
	if err != nil {
		return
	}
	c.mu.Lock()
	var connections []*Conn
	for _, l := range c.links {
		if l.conn != nil && l.conn.device != (network.NoteID{}) {
			connections = append(connections, l.conn)
		}
	}
	c.mu.Unlock()
	for _, conn := range connections {
		if err := conn.post("device_call", wire.NewRequestID(), wire.Mail{Ciphertext: ct}); err != nil {
			c.config.Log("cannot send live call update: " + err.Error())
		}
	}
}

type deviceDecision struct {
	update  network.CallUpdate
	expires time.Time
}

func (c *Client) handleDeviceCall(mail wire.Mail) {
	message, err := network.Open(c.keys, mail.Ciphertext)
	if err != nil || message.From != c.ID() || message.Type != network.MessageCallState {
		return
	}
	update, err := network.ParseCallUpdate(message.Text)
	if err != nil || update.Caller || (update.State != "accepted" && update.State != "declined") {
		return
	}
	if update.State == "accepted" {
		update.State = "answeredElsewhere"
	}
	c.mailMu.Lock()
	defer c.mailMu.Unlock()
	now := time.Now()
	if c.decisions == nil {
		c.decisions = make(map[network.NoteID]deviceDecision)
	}
	for id, decision := range c.decisions {
		if !now.Before(decision.expires) {
			delete(c.decisions, id)
		}
	}
	// A full mail window can delay the invitation behind the live decision.
	var note Note
	err = c.store.tx(func(tx *sql.Tx) error {
		var err error
		note, err = c.store.note(tx, `mine=0 AND id=? AND type='call'`, update.ID[:])
		if err != nil {
			return err
		}
		return c.store.applyDeviceDecision(tx, &note, update)
	})
	if errors.Is(err, ErrNoMessage) {
		if len(c.decisions) < 64 {
			c.decisions[update.ID] = deviceDecision{update, now.Add(network.CallLifetime)}
		}
		return
	}
	if err != nil {
		c.config.Log("cannot apply live call update: " + err.Error())
	} else {
		c.tell(Event{Kind: EventStatus, Peer: note.Peer, Note: &note})
	}
}

func (s *store) applyDeviceDecision(tx *sql.Tx, note *Note, update network.CallUpdate) error {
	call, err := network.ParseCall(note.Text)
	if err != nil || call.State != "ringing" {
		return err
	}
	changed, err := s.applyCallUpdate(tx, note.Peer, update, false)
	if changed != nil {
		*note = *changed
	}
	return err
}

func (s *store) applyCallUpdate(tx *sql.Tx, peer network.ID, update network.CallUpdate, mine bool) (*Note, error) {
	note, err := s.note(tx, `peer=? AND mine=? AND id=? AND type='call'`, peer[:], mine, update.ID[:])
	if errors.Is(err, ErrNoMessage) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	call, err := network.ParseCall(note.Text)
	if err != nil {
		return nil, err
	}
	// A reply from the guest proves delivery even if the separate receipt
	// was lost. The caller can also observe the guest joining the room first.
	confirmed := mine && (!update.Caller || update.State == "accepted" || update.State == "ended") && note.Status != Delivered
	if confirmed {
		if err := markDelivered(tx, &note); err != nil {
			return nil, err
		}
	}
	if !call.Apply(update.State) {
		if confirmed {
			return &note, nil
		}
		return nil, nil
	}
	text, err := json.Marshal(call)
	if err != nil {
		return nil, err
	}
	note.Text = string(text)
	_, err = tx.Exec(`UPDATE messages SET text=? WHERE number=?`, note.Text, note.Number)
	return &note, err
}

// A mailbox can deliver a cancellation before the invitation.
func (s *store) applyEarlierUpdates(tx *sql.Tx, note *Note) error {
	id, err := note.ID.MarshalText()
	if err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT text FROM messages WHERE peer=? AND mine=0 AND type='call-state' AND deleted=0 AND json_extract(text,'$.id')=? ORDER BY number`, note.Peer[:], string(id))
	if err != nil {
		return err
	}
	var updates []network.CallUpdate
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			rows.Close()
			return err
		}
		update, err := network.ParseCallUpdate(text)
		if err == nil && update.Caller {
			updates = append(updates, update)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, update := range updates {
		changed, err := s.applyCallUpdate(tx, note.Peer, update, false)
		if err != nil {
			return err
		}
		if changed != nil {
			*note = *changed
		}
	}
	return nil
}
