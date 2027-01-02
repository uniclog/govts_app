package voice

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"uniclog.io/sonoryx/apps/server/internal/eventbus"
	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/voiceflow"
)

var (
	ErrSessionNotFound       = errors.New("session not found")
	ErrSessionNotInChannel   = errors.New("session has not joined a channel")
	ErrChannelNotFound       = errors.New("channel not found")
	ErrChannelFull           = errors.New("channel is full")
	ErrChannelForbidden      = errors.New("channel join level is too low")
	ErrChannelNameTaken      = errors.New("channel name is already in use")
	ErrInvalidChannel        = errors.New("invalid channel")
	ErrInvalidServerInfo     = errors.New("invalid server info")
	ErrScreenStreamExists    = errors.New("session already has an active screen stream")
	ErrScreenStreamNotFound  = errors.New("screen stream not found")
	ErrScreenStreamForbidden = errors.New("screen stream is not owned by session")
	ErrServerFull            = errors.New("server is full")
	ErrAccountSessionLimit   = errors.New("too many sessions for this account")
	ErrDisplayNameTaken      = errors.New("display name is already in use")
)

const (
	DefaultChannelID   domain.ChannelID = 1
	DefaultChannelName                  = "default"
	DefaultServerName                   = "ReCon Server"
	// DefaultMaxSessions bounds online sessions unless SetMaxSessions changes it.
	DefaultMaxSessions = 1000
	// MaxSessionsPerAccount bounds the sessions one account holds at once.
	MaxSessionsPerAccount = 4
)

type sessionIDGenerator func() (uint64, error)

type Hub struct {
	events                                        eventbus.Bus
	filePort                                      uint16
	fileFingerprint                               string
	voiceStateRecipientRate, voiceStateGlobalRate int
	voiceStateDeferrals                           uint64
	voiceReserve                                  int
	voicePool                                     *voiceflow.Pool
	mu                                            sync.RWMutex
	sessions                                      map[uint64]*Session
	calls                                         map[[16]byte]*directCall
	screenStreams                                 map[domain.StreamID]domain.ScreenStream
	streamByOwner                                 map[uint64]domain.StreamID
	channels                                      map[domain.ChannelID]*domain.Channel
	newSessionID                                  sessionIDGenerator
	nextChannelID                                 domain.ChannelID
	revision                                      domain.StateRevision
	serverInfo                                    domain.ServerInfo
	serverVersion                                 appversion.Number
	voiceBundles                                  bool
	voiceUplink                                   bool
	voiceStateBudget                              voiceStateByteBudget
	voiceStateCursor                              uint64
	publicStatus                                  bool
	maxSessions                                   int
	outbox                                        []domain.StateEvent
	eventReady                                    chan struct{}
}

// OperationalSnapshot is a point-in-time copy for local server diagnostics.
// Unlike the future client state snapshot, it intentionally contains runtime
// session data such as UDP endpoints and LastSeen.
type OperationalSnapshot struct {
	VoiceControlBudgetDeferrals uint64
	Revision                    domain.StateRevision
	ServerInfo                  domain.ServerInfo
	Channels                    []domain.Channel
	Sessions                    []Session
}

func NewHub() *Hub {
	hub, err := newHubWithServerInfo(randomSessionID, domain.ServerInfo{Name: DefaultServerName}, true)
	if err != nil {
		panic(err)
	}
	return hub
}

// NewEmptyHubWithServerInfo creates a hub whose complete channel tree will be
// supplied by an external bootstrap source.
func NewEmptyHubWithServerInfo(info domain.ServerInfo) (*Hub, error) {
	return newHubWithServerInfo(randomSessionID, info, false)
}

func newHubWithServerInfo(newSessionID sessionIDGenerator, info domain.ServerInfo, includeDefault bool) (*Hub, error) {
	if newSessionID == nil {
		panic("session ID generator is required")
	}
	if !utf8.ValidString(info.Name) || info.Name == "" || len(info.Name) > domain.MaxServerNameBytes || strings.TrimSpace(info.Name) != info.Name {
		return nil, fmt.Errorf("%w: server name must be valid UTF-8, trimmed, and 1..%d bytes", ErrInvalidServerInfo, domain.MaxServerNameBytes)
	}
	if hasNameControlCharacters(info.Name) {
		return nil, fmt.Errorf("%w: server name contains control characters", ErrInvalidServerInfo)
	}

	hub := &Hub{
		sessions:      make(map[uint64]*Session),
		calls:         make(map[[16]byte]*directCall),
		screenStreams: make(map[domain.StreamID]domain.ScreenStream),
		streamByOwner: make(map[uint64]domain.StreamID),
		channels:      make(map[domain.ChannelID]*domain.Channel),
		newSessionID:  newSessionID,
		nextChannelID: DefaultChannelID,
		serverInfo:    info,
		serverVersion: 1 << 16, // 0.1.0 for in-process test hubs
		maxSessions:   DefaultMaxSessions,
		eventReady:    make(chan struct{}, 1),
	}
	if includeDefault {
		defaultChannel := domain.Channel{
			ID:    DefaultChannelID,
			Name:  DefaultChannelName,
			Type:  domain.ChannelTypePermanent,
			Audio: domain.DefaultAudioProfile(),
		}
		hub.channels[DefaultChannelID] = &defaultChannel
		hub.serverInfo.DefaultChannelID = DefaultChannelID
		hub.nextChannelID = DefaultChannelID + 1
		hub.revision = 1
	}
	return hub, nil
}

// SetDefaultChannel selects the unrestricted channel used for every new connection.
func (h *Hub) SetDefaultChannel(id domain.ChannelID) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	channel := h.channels[id]
	if channel == nil || channel.MinJoinLevel != 0 || channel.MaxUsers != 0 {
		return fmt.Errorf("%w: default channel must exist, have join level 0 and no user limit", ErrInvalidChannel)
	}
	h.serverInfo.DefaultChannelID = id
	return nil
}

func (h *Hub) SetServerVersion(version appversion.Number) {
	h.mu.Lock()
	h.serverVersion = version
	h.mu.Unlock()
}

func (h *Hub) ServerVersion() appversion.Number {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.serverVersion
}

func (h *Hub) Add(s *Session) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.sessions[s.ID] = cloneSession(s)
	h.revision++
}

func (h *Hub) Remove(id uint64) (Session, bool) {
	session, _, ok := h.removeSession(id)
	return session, ok
}

func (h *Hub) removeSession(id uint64) (Session, *Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	session, ok := h.sessions[id]
	if !ok {
		return Session{}, nil, false
	}
	if session.call != nil {
		var peer *Session
		for _, other := range session.call.sessions {
			if other != id {
				peer = cloneSession(h.sessions[other])
			}
		}
		h.endCallLocked(session.call)
		return *cloneSession(session), peer, true
	}
	delete(h.sessions, id)
	h.stopScreenShareByOwnerLocked(id)
	h.revision++
	h.emitLocked(domain.StateEvent{Kind: domain.ParticipantLeft, SessionID: id})
	log.Printf("session removed: id=%d name=%q addr=%v reason=explicit_removal", id, session.Name, session.Addr)
	return *cloneSession(session), nil, true
}

func (h *Hub) Get(id uint64) (Session, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	s, ok := h.sessions[id]
	if !ok {
		return Session{}, false
	}
	return *cloneSession(s), true
}

// SetMaxSessions bounds online sessions; values below 1 keep the current limit.
func (h *Hub) SetMaxSessions(limit int) {
	if limit < 1 {
		return
	}
	h.mu.Lock()
	h.maxSessions = limit
	h.mu.Unlock()
}

func (h *Hub) JoinChannel(id uint64, channelID domain.ChannelID) error {
	_, err := h.JoinChannelWithRevision(id, channelID)
	return err
}

func (h *Hub) JoinChannelWithRevision(id uint64, channelID domain.ChannelID) (domain.StateRevision, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if err := h.joinChannelLocked(id, channelID); err != nil {
		return 0, err
	}
	return h.sessionRevisionLocked(h.sessions[id]), nil
}

func (h *Hub) joinChannelLocked(id uint64, channelID domain.ChannelID) error {
	session, ok := h.sessions[id]
	if !ok {
		return ErrSessionNotFound
	}
	if session.call != nil {
		if session.ChannelID != channelID {
			return ErrChannelForbidden
		}
		return nil
	}
	channel, ok := h.channels[channelID]
	if !ok {
		return fmt.Errorf("%w: %d", ErrChannelNotFound, channelID)
	}
	if session.ChannelID == channelID {
		return nil
	}
	if session.JoinLevel < channel.MinJoinLevel {
		return ErrChannelForbidden
	}
	if channel.MaxUsers > 0 && h.channelMemberCountLocked(channelID) >= channel.MaxUsers {
		return fmt.Errorf("%w: %q", ErrChannelFull, channel.Name)
	}
	if h.channelMemberCountLocked(channelID) >= protocol.MaxVoiceSources {
		return fmt.Errorf("%w: voice source limit %d", ErrChannelFull, protocol.MaxVoiceSources)
	}
	if err := h.advanceVoiceIdentityLocked(session, true, true); err != nil {
		return err
	}

	h.stopScreenShareByOwnerLocked(id)
	session.ChannelID = channelID
	h.revision++
	if session.voiceControl != nil {
		session.voiceControl.profileRevision = uint64(h.revision)
	}
	h.emitLocked(domain.StateEvent{Kind: domain.ParticipantMoved, SessionID: id, ChannelID: channelID})
	return nil
}

func (h *Hub) Rename(id uint64, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	session, ok := h.sessions[id]
	if !ok {
		return ErrSessionNotFound
	}
	if session.Name == name {
		return nil
	}
	if err := validateParticipantName(name); err != nil {
		return err
	}
	session.Name = name
	h.revision++
	return nil
}

func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()

	return h.publicCountLocked()
}

func (h *Hub) Revision() domain.StateRevision {
	h.mu.RLock()
	defer h.mu.RUnlock()

	return h.revision
}

// SetMediaPort publishes the HTTPS signaling port in the initial snapshot.
// It is intended for server startup, before accepting clients.
func (h *Hub) SetMediaPort(port uint16) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.serverInfo.MediaPort == port {
		return
	}
	h.serverInfo.MediaPort = port
	h.revision++
}

func (h *Hub) Inspect() OperationalSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()

	sessions := make([]Session, 0, len(h.sessions))
	for _, session := range h.sessions {
		if session.call != nil {
			continue
		}
		sessions = append(sessions, *cloneSession(session))
	}
	sortSessionsByID(sessions)

	return OperationalSnapshot{VoiceControlBudgetDeferrals: h.voiceStateDeferrals,
		Revision:   h.revision,
		ServerInfo: h.serverInfo,
		Channels:   h.channelsSnapshotLocked(),
		Sessions:   sessions,
	}
}

func (h *Hub) ClientSnapshot() domain.ServerSnapshot {
	return h.clientSnapshotFor(0)
}

func (h *Hub) clientSnapshotFor(id uint64) domain.ServerSnapshot {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if s := h.sessions[id]; s != nil && s.call != nil {
		return h.callSnapshotLocked(s.call)
	}
	participants := make([]domain.Participant, 0, len(h.sessions))
	for _, session := range h.sessions {
		if session.call != nil {
			continue
		}
		participants = append(participants, participantFromSession(session))
	}
	sort.Slice(participants, func(i, j int) bool { return participants[i].SessionID < participants[j].SessionID })
	streams := h.screenStreamsSnapshotLocked()
	return domain.ServerSnapshot{Revision: h.revision, Info: h.serverInfo, Channels: h.channelsSnapshotLocked(), Participants: participants, ScreenStreams: streams}
}

func (h *Hub) Participants() []domain.Participant {
	h.mu.RLock()
	defer h.mu.RUnlock()

	participants := make([]domain.Participant, 0, len(h.sessions))
	for _, session := range h.sessions {
		if session.call != nil {
			continue
		}
		participants = append(participants, participantFromSession(session))
	}
	sort.Slice(participants, func(i int, j int) bool {
		return participants[i].SessionID < participants[j].SessionID
	})
	return participants
}

func (h *Hub) Members(channelID domain.ChannelID) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	members := make([]string, 0)
	for _, session := range h.sessions {
		if session.ChannelID == channelID {
			members = append(members, session.Name)
		}
	}
	sort.Strings(members)
	return members
}

func (h *Hub) SessionsInChannel(channelID domain.ChannelID) []Session {
	h.mu.RLock()
	defer h.mu.RUnlock()

	sessions := make([]Session, 0)
	for _, session := range h.sessions {
		if session.ChannelID == channelID {
			sessions = append(sessions, *cloneSession(session))
		}
	}
	sortSessionsByID(sessions)
	return sessions
}

func (h *Hub) Recipients(channelID domain.ChannelID, senderID uint64) []Session {
	h.mu.RLock()
	defer h.mu.RUnlock()

	sessions := make([]Session, 0)
	for _, session := range h.sessions {
		if session.ChannelID == channelID && session.ID != senderID {
			sessions = append(sessions, *cloneSession(session))
		}
	}
	sortSessionsByID(sessions)
	return sessions
}

func (h *Hub) RecipientsFor(senderID uint64) ([]Session, error) {
	h.mu.RLock()
	defer h.mu.RUnlock()

	sender, ok := h.sessions[senderID]
	if !ok {
		return nil, fmt.Errorf("session %d not found", senderID)
	}
	if sender.ChannelID == 0 {
		return nil, fmt.Errorf("session %d: %w", senderID, ErrSessionNotInChannel)
	}

	recipients := make([]Session, 0)
	for _, session := range h.sessions {
		if session.ChannelID == sender.ChannelID && session.ID != senderID {
			recipients = append(recipients, *cloneSession(session))
		}
	}
	sortSessionsByID(recipients)
	return recipients, nil
}
