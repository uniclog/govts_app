package client

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

func TestDeviceDecisionBeforeInvitation(t *testing.T) {
	store := testStore(t)
	now := time.Now()
	keys := testKeys(t, 1)
	peer := testKeys(t, 2).ID()
	must(t, store.addFriend(peer, "friend", now))
	c := &Client{store: store, keys: keys}
	id := network.NewNoteID()
	text, err := json.Marshal(network.CallUpdate{ID: id, State: "accepted"})
	must(t, err)
	ct, err := network.Seal(keys, network.User{Key: keys.ID(), Enc: keys.EncKey()}, network.Message{
		ID: network.NewNoteID(), Type: network.MessageCallState, Text: string(text), Sent: now.UnixMilli(),
	})
	must(t, err)
	c.handleDeviceCall(wire.Mail{Ciphertext: ct})
	call := network.Call{ID: id, Server: testKeys(t, 3).ID(), Address: "127.0.0.1:9000", Expires: now.Add(network.CallLifetime).UnixMilli(), State: "ringing"}
	text, err = json.Marshal(call)
	must(t, err)
	got, err := c.receiveMessage(network.Message{ID: id, From: peer, Type: network.MessageCall, Text: string(text), Sent: now.UnixMilli()}, now)
	must(t, err)
	state, err := network.ParseCall(got.note.Text)
	must(t, err)
	if state.State != "answeredElsewhere" || len(c.decisions) != 0 || !got.answer {
		t.Fatal("late invitation started ringing")
	}
}

func TestCallConflictingFinalStates(t *testing.T) {
	for _, states := range [][2]string{{"cancelled", "declined"}, {"declined", "cancelled"}} {
		call := network.Call{State: "ringing"}
		for _, state := range states {
			call.Apply(state)
		}
		if call.State != "cancelled" || call.Apply("accepted") {
			t.Fatalf("conflicting states %v resolved to %q", states, call.State)
		}
	}
}

func TestCallAnswerConfirmsDeliveryWithoutReceipt(t *testing.T) {
	for _, state := range []string{"accepted", "declined"} {
		t.Run(state, func(t *testing.T) {
			store := testStore(t)
			now := time.Now()
			peer := testKeys(t, 2).ID()
			must(t, store.addFriend(peer, "friend", now))
			c := &Client{store: store, sending: make(chan struct{}, 1)}
			call := network.Call{ID: network.NewNoteID(), Server: testKeys(t, 3).ID(), Address: "127.0.0.1:9000", Expires: now.Add(network.CallLifetime).UnixMilli(), State: "ringing"}
			note, err := c.InviteCall(peer, call)
			must(t, err)
			text, err := json.Marshal(network.CallUpdate{ID: call.ID, State: state})
			must(t, err)
			got, err := store.receive(network.Message{ID: network.NewNoteID(), From: peer, Type: network.MessageCallState, Text: string(text), Sent: now.UnixMilli()}, now)
			must(t, err)
			if got.reacted == nil || got.reacted.Status != Delivered {
				t.Fatal("the answer did not confirm delivery")
			}
			expired, err := store.failExpired(time.UnixMilli(call.Expires))
			must(t, err)
			if len(expired) != 0 {
				t.Fatalf("answered invitation expired: %+v", expired)
			}
			saved, err := store.note(store.db, "number=?", note.Number)
			must(t, err)
			card, err := network.ParseCall(saved.Text)
			must(t, err)
			if saved.Status != Delivered || card.State != state {
				t.Fatalf("delivery: %s, call: %s", saved.Status, card.State)
			}
		})
	}
}

func TestCallInvitationExpiresInOutbox(t *testing.T) {
	store := testStore(t)
	now := time.Now()
	peer := testKeys(t, 2).ID()
	must(t, store.addFriend(peer, "friend", now))
	c := &Client{store: store, sending: make(chan struct{}, 1)}
	call := network.Call{ID: network.NewNoteID(), Server: testKeys(t, 3).ID(), Address: "127.0.0.1:9000", Expires: now.Add(network.CallLifetime).UnixMilli(), State: "ringing"}
	note, err := c.InviteCall(peer, call)
	must(t, err)
	expired, err := store.failExpired(time.UnixMilli(call.Expires))
	must(t, err)
	if len(expired) != 1 {
		t.Fatalf("expired messages: %d", len(expired))
	}
	card, err := network.ParseCall(expired[0].Text)
	must(t, err)
	if card.State != "missed" {
		t.Fatalf("expired state: %s", card.State)
	}
	if _, err := store.again(note.Number, time.Now()); !errors.Is(err, ErrNoMessage) {
		t.Fatalf("expired call was eligible for resend: %v", err)
	}
}

func TestCallCancellationBeforeInvitation(t *testing.T) {
	store := testStore(t)
	now := time.Now()
	peer := testKeys(t, 2).ID()
	must(t, store.addFriend(peer, "friend", now))
	call := network.Call{ID: network.NewNoteID(), Server: testKeys(t, 3).ID(), Address: "127.0.0.1:9000", Expires: now.Add(network.CallLifetime).UnixMilli(), State: "ringing"}
	notice, err := json.Marshal(network.CallUpdate{ID: call.ID, Caller: true, State: "cancelled"})
	must(t, err)
	_, err = store.receive(network.Message{ID: network.NewNoteID(), From: peer, Type: network.MessageCallState, Text: string(notice), Sent: now.UnixMilli()}, now)
	must(t, err)
	text, err := json.Marshal(call)
	must(t, err)
	invite := network.Message{ID: call.ID, From: peer, Type: network.MessageCall, Text: string(text), Sent: now.UnixMilli()}
	for range 2 {
		_, err = store.receive(invite, now)
		must(t, err)
	}
	history, err := store.history(peer, 0, 10)
	must(t, err)
	if len(history) != 1 {
		t.Fatalf("history length: %d", len(history))
	}
	stored, err := network.ParseCall(history[0].Text)
	must(t, err)
	if stored.State != "cancelled" {
		t.Fatalf("state: %s", stored.State)
	}
}
