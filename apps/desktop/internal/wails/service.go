package wailsui

import (
	"context"
	"log"
	"sync"
	"time"

	"uniclog.io/sonoryx/apps/desktop/internal/hotkeys"
	"uniclog.io/sonoryx/apps/desktop/internal/nativeaudio"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/internal/serverstatus"
	"uniclog.io/sonoryx/sdk"
)

const operationTimeout = 10 * time.Second

type validationError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

func (e *validationError) Error() string { return e.Field + ": " + e.Message }

type Service struct {
	audio    *nativeaudio.Controller
	localVQE localVQEState
	preferences
	connectionState
	friends     friendchat.Chat
	callWindows callWindows
	// audioSwitchMu orders microphone and speaker clicks with their cues.
	audioSwitchMu     sync.Mutex
	hotkeyKeys        map[string]string
	hotkeyMu          sync.Mutex
	hotkeyApplyMu     sync.Mutex
	hotkeyLifecycleMu sync.Mutex
	hotkeys           *hotkeys.Manager
	hotkeyErrors      map[string]error
	// Hotkey preferences and capture state are guarded by settingsMu.
	hotkeysStopped bool
	// hotkeyNotifier, hotkeyNotices and popupLook are guarded by hotkeyMu.
	hotkeyNotifications   bool
	hotkeysEnabled        bool
	hotkeyCapture         uint32
	hotkeyCaptureSeq      uint32
	hotkeyCaptureDeadline time.Time
	hotkeyCaptureTimer    *time.Timer
	hotkeyWindowInactive  bool
	hotkeyNotifier        *hotkeyNotifier
	hotkeyNotices         map[string]string
	popupLook             map[string]string
	messagePopup          func(group, title, body string) error // guarded by hotkeyMu
}

func NewService(client *sdk.Client) *Service {
	return &Service{preferences: preferences{sdk: client}, connectionState: connectionState{serverStatus: serverstatus.NewCache()}, hotkeyKeys: clientsettings.NormalizeHotkeys(nil), hotkeyNotifications: true}
}

// LogDiagnostic receives infrequent browser-side lifecycle events. It accepts
// bounded text only; callers must not pass SDP, credentials or media content.
func (s *Service) LogDiagnostic(operation, message string) {
	if len(operation) > 128 {
		operation = operation[:128]
	}
	if len(message) > 2048 {
		message = message[:2048]
	}
	log.Printf("frontend diagnostic: operation=%q message=%q", operation, message)
}

func (s *Service) ParticipantVolume(sessionID string) (float32, error) {
	id, err := parseUint64(sessionID, "sessionId", false)
	if err != nil {
		return 0, err
	}
	return s.sdk.Voice().ParticipantVolume(id), nil
}

func (s *Service) SetParticipantVolume(sessionID string, value float32) error {
	id, err := parseUint64(sessionID, "sessionId", false)
	if err != nil {
		return err
	}
	return s.sdk.Voice().SetParticipantVolume(id, value)
}

func (s *Service) JoinChannel(channelID string) error {
	id, err := parseUint64(channelID, "channelId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.JoinChannel(ctx, id)
}

func (s *Service) Kick(sessionID string) error {
	id, err := parseUint64(sessionID, "sessionId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Admin().Kick(ctx, id)
}

func (s *Service) Ban(sessionID string) error {
	id, err := parseUint64(sessionID, "sessionId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Admin().Ban(ctx, id)
}

func (s *Service) Drag(sessionID, channelID string) error {
	id, err := parseUint64(sessionID, "sessionId", false)
	if err != nil {
		return err
	}
	channel, err := parseUint64(channelID, "channelId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Admin().Move(ctx, id, channel)
}

func (s *Service) Snapshot() ClientViewDTO {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	s.localVQE.mu.Lock()
	dto := viewDTO(s.sdk.State(), s.sdk.LastError())
	s.localVQE.snapshot(&dto.Audio)
	s.localVQE.mu.Unlock()
	dto.ServerIdentityChange = s.sdk.PendingServerKey()
	dto.ChatContext = s.sdk.Chat().Context()
	dto.Announcements = announcementsDTO(s.sdk.Sound().Announcements())
	return dto
}

func (s *Service) ConnectionStats() ConnectionStatsDTO {
	stats := s.sdk.Diag().Stats()
	voice := stats.Voice
	return ConnectionStatsDTO{
		Voice: VoiceStatsDTO{ReceivedCopies: voice.ReceivedCopies, SizeDrops: voice.Drops.Size, ProtocolDrops: voice.Drops.Protocol,
			Incoming:    VoiceDirectionDTO(voice.Incoming),
			Outgoing:    VoiceDirectionDTO(voice.Outgoing),
			BudgetDrops: voice.Drops.Budget, RepairBudgetDrops: voice.Drops.RepairBudget, QueueDrops: voice.Drops.Queue, WriteFailures: voice.Drops.Write,
		},
		SessionID:              formatUint64(stats.SessionID),
		Generation:             formatUint64(stats.Generation),
		Status:                 stats.Status,
		PingMS:                 stats.PingMS,
		PingVariationMS:        stats.PingVariationMS,
		PingAvailable:          stats.PingAvailable,
		PingVariationAvailable: stats.PingVariationAvailable,
		PingSampleAtMS:         stats.PingSampleAtMS,
		IncomingLoss:           stats.IncomingLoss,
		IncomingKnown:          stats.IncomingKnown,
		IncomingSampleAtMS:     stats.IncomingSampleAtMS,
		OutgoingLoss:           stats.OutgoingLoss,
		OutgoingKnown:          stats.OutgoingKnown,
		RecoveredLoss:          stats.RecoveredLoss,
		ConcealedLoss:          stats.ConcealedLoss,
		LossBurstsSingle:       stats.LossBurstsSingle,
		LossBurstsDouble:       stats.LossBurstsDouble,
		LossBurstsLong:         stats.LossBurstsLong,
	}
}

func (s *Service) EventsAfter(sequence string) ([]ClientEventDTO, error) {
	after, err := parseUint64(sequence, "sequence", true)
	if err != nil {
		return nil, err
	}
	events := s.sdk.Diag().Events(after)
	result := make([]ClientEventDTO, 0, len(events))
	for _, event := range events {
		result = append(result, eventDTO(event))
	}
	return result, nil
}
