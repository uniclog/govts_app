package voice

import (
	"context"
	"log"
	"net"
	"time"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/sdk/subscribe"
)

const EventOutboxCapacity = 256

// Called under h.mu. Drop newest on overflow: revision checks recover the gap.
func (h *Hub) emitLocked(e domain.StateEvent) {
	e.Revision = h.revision
	h.invalidateVoiceStatesLocked(e)
	h.publishModuleEventLocked(e)
	if len(h.outbox) < EventOutboxCapacity {
		h.outbox = append(h.outbox, e)
	}
	select {
	case h.eventReady <- struct{}{}:
	default:
	}
}

// Events exposes only subscription access to trusted in-process consumers.
// The module host must enforce permissions before exposing this source.
func (h *Hub) Events() subscribe.Source { return &h.events }

// CloseEvents releases subscriptions at server shutdown.
func (h *Hub) CloseEvents() { h.events.Close() }

// Publish before the lossy UDP outbox, under h.mu to retain revision order.
// The bus only performs bounded channel sends, never consumer callbacks.
func (h *Hub) publishModuleEventLocked(e domain.StateEvent) {
	var kind subscribe.Kind
	switch e.Kind {
	case domain.ParticipantJoined:
		kind = subscribe.ParticipantJoined
	case domain.ParticipantLeft:
		kind = subscribe.ParticipantLeft
	case domain.ParticipantMoved:
		kind = subscribe.ParticipantMoved
	case domain.ParticipantAudio:
		kind = subscribe.ParticipantAudio
	case domain.ParticipantPresence:
		kind = subscribe.ParticipantPresence
	case domain.ScreenStreamStarted:
		kind = subscribe.ScreenStreamStarted
	case domain.ScreenStreamStopped:
		kind = subscribe.ScreenStreamStopped
	case domain.ChannelUpdated:
		kind = subscribe.ChannelUpdated
	case domain.ChannelDeleted:
		kind = subscribe.ChannelDeleted
	default:
		return
	}
	p, c, a, stream := e.Participant, e.Channel, e.Channel.Audio, e.ScreenStream
	h.events.Publish(subscribe.Event{
		Kind: kind, Revision: uint64(e.Revision), At: time.Now().UTC(), ServerName: h.serverInfo.Name,
		Participant: subscribe.Participant{SessionID: p.SessionID, UserID: p.UserID, DisplayName: p.DisplayName,
			ChannelID: uint64(p.ChannelID), Muted: p.Muted, Deafened: p.Deafened, Away: p.Away},
		SessionID: e.SessionID, ChannelID: uint64(e.ChannelID), Muted: e.Muted, Deafened: e.Deafened, Away: e.Away,
		ScreenStream: subscribe.ScreenStream{ID: uint64(stream.ID), OwnerSessionID: stream.OwnerSessionID, ChannelID: uint64(stream.ChannelID)},
		Channel: subscribe.Channel{ID: uint64(c.ID), ParentID: uint64(c.ParentID), Name: c.Name, Topic: c.Topic,
			Description: c.Description, Position: c.Position, MaxUsers: c.MaxUsers, MinJoinLevel: c.MinJoinLevel, Type: uint8(c.Type),
			Audio: subscribe.AudioProfile{Codec: uint8(a.Codec), SampleRate: a.SampleRate, Channels: a.Channels,
				FrameDurationMS: a.FrameDurationMS, Bitrate: a.Bitrate, Application: uint8(a.Application)}},
	})
}

func (h *Hub) takeEvents() []domain.StateEvent {
	h.mu.Lock()
	defer h.mu.Unlock()
	events := h.outbox
	h.outbox = nil
	return events
}

type EventWriter interface {
	WritePacket(uint64, *net.UDPAddr, protocol.VoicePacket) error
}

// One dispatcher per server. Socket writes have bounded deadlines in transport.
func DispatchEvents(ctx context.Context, hub *Hub, writer EventWriter) error {
	voiceTicker := time.NewTicker(50 * time.Millisecond)
	defer voiceTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-voiceTicker.C:
			deliveries := hub.DueVoiceStates(now)
			deliveries = append(deliveries, hub.DueVoiceTelemetry(now)...)
			for _, delivery := range deliveries {
				for _, packet := range delivery.Packets {
					if err := ctx.Err(); err != nil {
						return err
					}
					if err := writer.WritePacket(delivery.Session.ID, delivery.Session.Addr, packet); err != nil {
						log.Printf("voice state delivery: session_id=%d error=%v", delivery.Session.ID, err)
						break
					}
				}
			}
		case <-hub.eventReady:
			for _, e := range hub.takeEvents() {
				payload, err := protocol.EncodeStateEvent(e)
				if err != nil {
					return err
				}
				for _, session := range hub.Inspect().Sessions {
					if err := ctx.Err(); err != nil {
						return err
					}
					p := protocol.VoicePacket{Type: protocol.PacketStateEvent, SessionID: session.ID, Payload: payload}
					if err := writer.WritePacket(session.ID, session.Addr, p); err != nil {
						log.Printf("state event delivery: %v", err)
					}
				}
			}
		}
	}
}
