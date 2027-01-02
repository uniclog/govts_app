package voice

import (
	"context"
	"net"
	"testing"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/sdk/subscribe"
)

func TestModuleEventsIndependentOfUDPOutbox(t *testing.T) {
	hub := NewHub()
	defer hub.CloseEvents()
	sub, err := hub.Events().Subscribe(context.Background(), subscribe.Options{Buffer: EventOutboxCapacity + 2})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	for i := 0; i < EventOutboxCapacity+1; i++ {
		hub.mu.Lock()
		hub.revision++
		hub.emitLocked(domain.StateEvent{Kind: domain.ParticipantLeft, SessionID: uint64(i + 1)})
		hub.mu.Unlock()
	}
	if len(hub.takeEvents()) != EventOutboxCapacity {
		t.Fatal("UDP overflow behavior changed")
	}
	for i := 0; i < EventOutboxCapacity+1; i++ {
		select {
		case e := <-sub.Events():
			if e.SessionID != uint64(i+1) || e.Revision != uint64(i+2) {
				t.Fatalf("event order: %+v", e)
			}
		default:
			t.Fatalf("module lost event %d", i)
		}
	}
}

func TestAuthenticatedJoinModuleEvent(t *testing.T) {
	hub := NewHub()
	defer hub.CloseEvents()
	sub, err := hub.Events().Subscribe(context.Background(), subscribe.Options{Kinds: []subscribe.Kind{subscribe.ParticipantJoined}})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	addr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9001}
	if _, _, err := hub.CreateAuthenticatedSession("Alice", addr, 0, 0, 0, false); err == nil {
		t.Fatal("invalid account accepted")
	}
	select {
	case e := <-sub.Events():
		t.Fatalf("rejected join emitted %+v", e)
	default:
	}
	session, _, err := hub.CreateAuthenticatedSession("Alice", addr, 42, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-sub.Events():
		if e.Kind != subscribe.ParticipantJoined || e.Participant.UserID != 42 || e.Participant.SessionID != session.ID || e.Participant.DisplayName != "Alice" || e.ServerName != DefaultServerName || e.At.IsZero() {
			t.Fatalf("join payload: %+v", e)
		}
	default:
		t.Fatal("join event missing")
	}
}

func TestModuleEventKindsAndPayload(t *testing.T) {
	hub := NewHub()
	defer hub.CloseEvents()
	sub, err := hub.Events().Subscribe(context.Background(), subscribe.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	kinds := []struct {
		internal domain.StateEventKind
		public   subscribe.Kind
	}{
		{domain.ParticipantJoined, subscribe.ParticipantJoined},
		{domain.ParticipantLeft, subscribe.ParticipantLeft},
		{domain.ParticipantMoved, subscribe.ParticipantMoved},
		{domain.ParticipantAudio, subscribe.ParticipantAudio},
		{domain.ParticipantPresence, subscribe.ParticipantPresence},
		{domain.ScreenStreamStarted, subscribe.ScreenStreamStarted},
		{domain.ScreenStreamStopped, subscribe.ScreenStreamStopped},
		{domain.ChannelUpdated, subscribe.ChannelUpdated},
		{domain.ChannelDeleted, subscribe.ChannelDeleted},
	}
	for _, kind := range kinds {
		hub.mu.Lock()
		hub.publishModuleEventLocked(domain.StateEvent{Kind: kind.internal, Revision: 17})
		hub.mu.Unlock()
		select {
		case e := <-sub.Events():
			if e.Kind != kind.public || e.Revision != 17 {
				t.Fatalf("mapping: %+v", e)
			}
		default:
			t.Fatalf("missing kind %v", kind.internal)
		}
	}
	hub.mu.Lock()
	hub.publishModuleEventLocked(domain.StateEvent{Kind: domain.ChannelUpdated, Channel: domain.Channel{
		ID: 8, ParentID: 2, Name: "channel", Topic: "topic", Description: "description",
		Position: 4, MaxUsers: 12, MinJoinLevel: 3, Type: domain.ChannelTypePermanent, Audio: domain.DefaultAudioProfile(),
	}})
	hub.mu.Unlock()
	e := <-sub.Events()
	if e.Channel != (subscribe.Channel{ID: 8, ParentID: 2, Name: "channel", Topic: "topic", Description: "description",
		Position: 4, MaxUsers: 12, MinJoinLevel: 3, Type: 1,
		Audio: subscribe.AudioProfile{Codec: uint8(domain.AudioCodecOpus), SampleRate: 48000, Channels: 1, FrameDurationMS: 20, Bitrate: 24000, Application: uint8(domain.OpusApplicationVoIP)}}) {
		t.Fatalf("channel payload: %+v", e.Channel)
	}
}
