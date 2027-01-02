package voice

import (
	"errors"
	"net"
	"sort"
	"time"

	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/protocol"
)

const (
	callReconnectTimeout = 30 * time.Second
)

var errCallUnavailable = errors.New("call unavailable")
var errCallEnded = errors.New("call ended")

// The two seats are fixed for the lifetime of the call. A session ID can
// change on reconnect. All room state is protected by Hub.mu.
type directCall struct {
	id       [16]byte
	users    [2][32]byte
	sessions [2]uint64
	previous [2]uint64
	// resumed is the ID the client named in its last reconnect. It stays valid
	// until the new session sends a packet: the client may have missed the
	// acknowledgement and still know only the old ID.
	resumed  [2]uint64
	channel  domain.ChannelID
	revision domain.StateRevision
	deadline time.Time
	answered bool
}

func (h *Hub) publicCountLocked() int {
	count := 0
	for _, s := range h.sessions {
		if s.call == nil {
			count++
		}
	}
	return count
}

func (h *Hub) reservedSeatsLocked() int {
	count := 0
	for _, call := range h.calls {
		for _, id := range call.sessions {
			if id == 0 {
				count++
			}
		}
	}
	return count
}

func (h *Hub) connectCall(user [32]byte, request auth.Call, name string, addr *net.UDPAddr, now time.Time) (Session, []uint64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	seat := 0
	if request.Guest {
		seat = 1
	}
	call := h.calls[request.ID]
	if call == nil {
		if request.Previous != 0 {
			return Session{}, nil, errCallEnded
		}
		if seat != 0 || request.ID == ([16]byte{}) || request.Peer == user {
			return Session{}, nil, errCallUnavailable
		}
		if len(h.sessions)+h.reservedSeatsLocked()+2 > h.maxSessions {
			return Session{}, nil, ErrServerFull
		}
		for _, active := range h.calls {
			if active.users[0] == user || active.users[1] == user && active.answered {
				return Session{}, nil, errCallUnavailable
			}
		}
		channel, err := h.nextChannelIDLocked()
		if err != nil {
			return Session{}, nil, err
		}
		call = &directCall{
			id: request.ID, users: [2][32]byte{user, request.Peer},
			channel: channel, deadline: now.Add(network.CallLifetime),
		}
	}
	if call.users[seat] != user || call.users[1-seat] != request.Peer ||
		!call.deadline.IsZero() && !now.Before(call.deadline) ||
		seat == 1 && !call.answered && call.sessions[0] == 0 {
		return Session{}, nil, errCallUnavailable
	}
	previous := call.sessions[seat]
	if request.Previous != call.previous[seat] && (request.Previous == 0 || request.Previous != call.resumed[seat]) {
		if request.Guest && request.Previous == 0 && call.answered {
			return Session{}, nil, errors.Join(errCallUnavailable, auth.ErrCallTaken)
		}
		return Session{}, nil, errCallUnavailable
	}
	for id, current := range h.sessions {
		if id != previous && sameUDPAddr(current.Addr, addr) {
			return Session{}, nil, errCallUnavailable
		}
		if current.call != nil && current.call != call && (current.call.users[0] == user || current.call.users[1] == user && current.call.answered) {
			return Session{}, nil, errCallUnavailable
		}
	}
	id, err := h.availableSessionID()
	if err != nil {
		return Session{}, nil, err
	}
	var replaced []uint64
	if previous != 0 {
		delete(h.sessions, previous)
		replaced = append(replaced, previous)
		h.invalidateVoiceStatesLocked(domain.StateEvent{Kind: domain.ParticipantLeft, SessionID: previous})
	}
	s := &Session{ID: id, Name: name, Addr: cloneUDPAddr(addr), LastSeen: now, ChannelID: call.channel, call: call}
	ensureVoiceIdentity(s)
	h.sessions[id] = s
	h.calls[call.id] = call
	call.sessions[seat] = id
	call.previous[seat], call.resumed[seat] = id, request.Previous
	call.revision++
	if call.sessions[0] != 0 && call.sessions[1] != 0 {
		call.answered = true
		call.deadline = time.Time{}
	}
	h.invalidateVoiceStatesLocked(domain.StateEvent{Kind: domain.ParticipantJoined, Participant: participantFromSession(s)})
	return *cloneSession(s), replaced, nil
}

// confirmCallSession runs after a packet protected by the session's key: the
// client knows its new ID, so the one before it is no longer accepted.
func (h *Hub) confirmCallSession(id uint64) {
	h.mu.RLock()
	s := h.sessions[id]
	inCall := s != nil && s.call != nil
	h.mu.RUnlock()
	if !inCall {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s = h.sessions[id]; s == nil || s.call == nil {
		return
	}
	for seat, current := range s.call.sessions {
		if current == id {
			s.call.resumed[seat] = 0
		}
	}
}

// writeCallEnded repeats the notice because a datagram can be lost. A client
// that misses all copies learns the outcome when it authenticates again.
func writeCallEnded(writer EventWriter, s *Session) {
	for range 3 {
		_ = writer.WritePacket(s.ID, s.Addr, protocol.VoicePacket{Type: protocol.PacketCallEnded, SessionID: s.ID})
	}
}

// NotifyExpiredCall tells a participant that RemoveInactive has closed the
// room. Call it before removing the session's transport key.
func NotifyExpiredCall(writer EventWriter, s Session) {
	if s.callExpired {
		writeCallEnded(writer, &s)
	}
}

func (h *Hub) detachCallLocked(s *Session, now time.Time) {
	call := s.call
	delete(h.sessions, s.ID)
	for seat, id := range call.sessions {
		if id == s.ID {
			call.sessions[seat] = 0
		}
	}
	if call.deadline.IsZero() {
		call.deadline = now.Add(callReconnectTimeout)
	}
	call.revision++
	h.invalidateVoiceStatesLocked(domain.StateEvent{Kind: domain.ParticipantLeft, SessionID: s.ID})
}

func (h *Hub) endCallLocked(call *directCall) {
	delete(h.calls, call.id)
	for _, id := range call.sessions {
		delete(h.sessions, id)
	}
}

func (h *Hub) sessionRevisionLocked(s *Session) domain.StateRevision {
	if s.call != nil {
		return s.call.revision
	}
	return h.revision
}

// Only participants see this projection. The regular client can use the
// same snapshot, channel profile and voice state pipeline as a space.
func (h *Hub) callSnapshotLocked(call *directCall) domain.ServerSnapshot {
	info := h.serverInfo
	info.DefaultChannelID = call.channel
	info.MediaPort = 0
	channel := domain.Channel{ID: call.channel, Name: "Call", Type: domain.ChannelTypePermanent, Audio: domain.DefaultAudioProfile()}
	snapshot := domain.ServerSnapshot{Info: info, Revision: call.revision, Channels: []domain.Channel{channel}}
	for _, id := range call.sessions {
		if s := h.sessions[id]; s != nil {
			snapshot.Participants = append(snapshot.Participants, participantFromSession(s))
		}
	}
	sort.Slice(snapshot.Participants, func(i, j int) bool {
		return snapshot.Participants[i].SessionID < snapshot.Participants[j].SessionID
	})
	return snapshot
}

func (h *Hub) privatePacketForbidden(packet protocol.VoicePacket) bool {
	switch packet.Type {
	case protocol.PacketAuthInit, protocol.PacketAuthFinish, protocol.PacketVoiceBundleV2,
		protocol.PacketVoiceSummary, protocol.PacketVoiceReport, protocol.PacketVoiceStateRequest,
		protocol.PacketVoiceStateAck, protocol.PacketHeartbeat, protocol.PacketDisconnect,
		protocol.PacketJoinChannel, protocol.PacketStateSnapshotRequest, protocol.PacketAudioState:
		return false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	s := h.sessions[packet.SessionID]
	return s != nil && s.call != nil
}
