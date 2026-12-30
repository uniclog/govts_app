package wailsui

import (
	"strconv"
	"time"

	"uniclog.io/sonoryx/apps/desktop/internal/hotkeys"
	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/diag"
	"uniclog.io/sonoryx/sdk/voice"
)

type ServerDTO struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	// DefaultChannelID is the channel new sessions join; it stays unrestricted.
	DefaultChannelID string `json:"defaultChannelId,omitempty"`
}

type AudioProfileDTO struct {
	Codec           string `json:"codec"`
	SampleRate      uint32 `json:"sampleRate"`
	Channels        uint8  `json:"channels"`
	FrameDurationMS uint16 `json:"frameDurationMs"`
	Bitrate         uint32 `json:"bitrate"`
	Application     string `json:"application"`
}

type ChannelDTO struct {
	ID           string          `json:"id"`
	ParentID     string          `json:"parentId"`
	Name         string          `json:"name"`
	Topic        string          `json:"topic"`
	Description  string          `json:"description"`
	Position     uint32          `json:"position"`
	MaxUsers     uint32          `json:"maxUsers"`
	MinJoinLevel uint16          `json:"minJoinLevel,omitempty"` // administrators only
	CanJoin      bool            `json:"canJoin"`
	Audio        AudioProfileDTO `json:"audio"`
}

type ParticipantDTO struct {
	SessionID   string `json:"sessionId"`
	UserID      string `json:"userId,omitempty"`
	DisplayName string `json:"displayName"`
	ChannelID   string `json:"channelId"`
	Speaking    bool   `json:"speaking"`
	Muted       bool   `json:"muted"`
	Deafened    bool   `json:"deafened"`
	Away        bool   `json:"away"`
	Local       bool   `json:"local"`
}

type ScreenStreamDTO struct {
	ID             string `json:"id"`
	OwnerSessionID string `json:"ownerSessionId"`
	ChannelID      string `json:"channelId"`
}

type AudioStateDTO struct {
	Muted                     bool    `json:"muted"`
	Deafened                  bool    `json:"deafened"`
	CaptureAvailable          bool    `json:"captureAvailable"`
	RNNoiseAvailable          bool    `json:"rnnoiseAvailable"`
	RNNoiseEnabled            bool    `json:"rnnoiseEnabled"`
	NoiseSuppressor           string  `json:"noiseSuppressor"`
	EchoCancellation          bool    `json:"echoCancellation"`
	LocalVQEAvailable         bool    `json:"localVQEAvailable"`
	LocalVQEDownloadable      bool    `json:"localVQEDownloadable"`
	LocalVQEDownload          string  `json:"localVQEDownload"`
	LocalVQEProgress          int     `json:"localVQEProgress"`
	EchoCancellationAvailable bool    `json:"echoCancellationAvailable"`
	ProcessingLoading         bool    `json:"processingLoading"`
	ProcessingFailed          bool    `json:"processingFailed"`
	RNNoiseSensitivity        float32 `json:"rnnoiseSensitivity"`
	MicrophoneGain            float32 `json:"microphoneGain"`
	VADEnabled                bool    `json:"vadEnabled"`
	WebRTCVADAvailable        bool    `json:"webRTCVADAvailable"`
	VADMode                   string  `json:"vadMode"`
	VADSensitivity            float32 `json:"vadSensitivity"`
	VADOpen                   bool    `json:"vadOpen"`
}

type AudioDeviceDTO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	IsDefault bool   `json:"isDefault"`
}

type AudioDevicesDTO struct {
	Capture          []AudioDeviceDTO `json:"capture"`
	Playback         []AudioDeviceDTO `json:"playback"`
	SelectedCapture  string           `json:"selectedCapture"`
	SelectedPlayback string           `json:"selectedPlayback"`
}

type AudioMeterDTO struct {
	Input       float32 `json:"input"`
	Processed   float32 `json:"processed"`
	Transmitted float32 `json:"transmitted"`
}

type ConnectionStatsDTO struct {
	Voice                  VoiceStatsDTO `json:"voice"`
	SessionID              string        `json:"sessionId"`
	Generation             string        `json:"generation"`
	Status                 string        `json:"status"`
	PingMS                 float64       `json:"pingMs"`
	PingVariationMS        float64       `json:"pingVariationMs"`
	PingAvailable          bool          `json:"pingAvailable"`
	PingVariationAvailable bool          `json:"pingVariationAvailable"`
	PingSampleAtMS         int64         `json:"pingSampleAtMs"`
	IncomingLoss           float64       `json:"incomingLoss"`
	IncomingKnown          bool          `json:"incomingKnown"`
	IncomingSampleAtMS     int64         `json:"incomingSampleAtMs"`
	OutgoingLoss           float64       `json:"outgoingLoss"`
	OutgoingKnown          bool          `json:"outgoingKnown"`
	RecoveredLoss          float64       `json:"recoveredLoss"`
	ConcealedLoss          float64       `json:"concealedLoss"`
	LossBurstsSingle       int           `json:"lossBurstsSingle"`
	LossBurstsDouble       int           `json:"lossBurstsDouble"`
	LossBurstsLong         int           `json:"lossBurstsLong"`
}

type VoiceDirectionDTO struct {
	Known    bool   `json:"known"`
	Desired  byte   `json:"desired"`
	Allowed  byte   `json:"allowed"`
	Actual   byte   `json:"actual"`
	Reason   byte   `json:"reason"`
	Limited  bool   `json:"limited"`
	Restored uint64 `json:"restored"`
	Late     uint64 `json:"late"`
	PLC      uint64 `json:"plc"`
}
type VoiceStatsDTO struct {
	ReceivedCopies    uint64            `json:"receivedCopies"`
	SizeDrops         uint64            `json:"sizeDrops"`
	ProtocolDrops     uint64            `json:"protocolDrops"`
	Incoming          VoiceDirectionDTO `json:"incoming"`
	Outgoing          VoiceDirectionDTO `json:"outgoing"`
	BudgetDrops       uint64            `json:"budgetDrops"`
	RepairBudgetDrops uint64            `json:"repairBudgetDrops"`
	QueueDrops        uint64            `json:"queueDrops"`
	WriteFailures     uint64            `json:"writeFailures"`
}

type ClientViewDTO struct {
	ChatContext      string            `json:"chatContext"`
	UserID           string            `json:"userId"`
	ChatRevision     string            `json:"chatRevision"`
	ConnectionStatus string            `json:"connectionStatus"`
	LastError        string            `json:"lastError,omitempty"`
	Server           ServerDTO         `json:"server"`
	Revision         string            `json:"revision"`
	SessionID        string            `json:"sessionId"`
	ChannelID        string            `json:"channelId"`
	CanKick          bool              `json:"canKick"`
	CanBan           bool              `json:"canBan"`
	CanDrag          bool              `json:"canDrag"`
	CanAdmin         bool              `json:"canAdmin"`
	IsOwner          bool              `json:"isOwner"`
	JoinLevel        uint16            `json:"joinLevel,omitempty"` // administrators only
	SnapshotFresh    bool              `json:"snapshotFresh"`
	HotkeysAvailable bool              `json:"hotkeysAvailable"`
	Channels         []ChannelDTO      `json:"channels"`
	Participants     []ParticipantDTO  `json:"participants"`
	ScreenStreams    []ScreenStreamDTO `json:"screenStreams"`
	Audio            AudioStateDTO     `json:"audio"`
	SoundPack        string            `json:"soundPack"`
	SoundVolume      float32           `json:"soundVolume"`
	MuteOnAway       bool              `json:"muteOnAway"`
	DeafenOnAway     bool              `json:"deafenOnAway"`
	SoundCues        map[string]bool   `json:"soundCues"`
	Announcements    AnnouncementsDTO  `json:"announcements"`

	ServerIdentityChange *sdk.ServerKeyChange `json:"serverIdentityChange,omitempty"`
}

type ClientEventDTO struct {
	Sequence string `json:"sequence"`
	Time     string `json:"time"`
	Kind     string `json:"kind"`
	Message  string `json:"message"`
	Revision string `json:"revision,omitempty"`
}

func viewDTO(state sdk.State, lastError string) ClientViewDTO {
	// Numeric access levels reach the UI only for administrators; everyone
	// else sees just whether a channel can be joined.
	admin := state.Permissions&(protocol.PrivilegeAdmin|protocol.PrivilegeOwner) != 0
	levelFor := func(level uint16) uint16 {
		if admin {
			return level
		}
		return 0
	}
	channels := make([]ChannelDTO, 0, len(state.Channels))
	for _, channel := range state.Channels {
		channels = append(channels, ChannelDTO{
			ID:           formatUint64(channel.ID),
			ParentID:     formatUint64(channel.ParentID),
			Name:         channel.Name,
			Topic:        channel.Topic,
			Description:  channel.Description,
			Position:     channel.Position,
			MaxUsers:     channel.MaxUsers,
			MinJoinLevel: levelFor(channel.MinJoinLevel),
			CanJoin:      state.JoinLevel >= channel.MinJoinLevel,
			Audio:        AudioProfileDTO(channel.Audio),
		})
	}
	participants := make([]ParticipantDTO, 0, len(state.Participants))
	for _, participant := range state.Participants {
		muted := participant.Muted
		deafened := participant.Deafened
		if participant.Self {
			muted = state.Audio.Muted
			deafened = state.Audio.Deafened
		}
		participants = append(participants, ParticipantDTO{
			SessionID:   formatUint64(participant.SessionID),
			UserID:      strconv.FormatInt(participant.UserID, 10),
			DisplayName: participant.Name,
			ChannelID:   formatUint64(participant.ChannelID),
			Speaking:    participant.Speaking,
			Muted:       muted,
			Deafened:    deafened,
			Away:        participant.Away,
			Local:       participant.Self,
		})
	}
	streams := make([]ScreenStreamDTO, 0, len(state.ScreenStreams))
	for _, stream := range state.ScreenStreams {
		streams = append(streams, ScreenStreamDTO{ID: formatUint64(stream.ID), OwnerSessionID: formatUint64(stream.OwnerSessionID), ChannelID: formatUint64(stream.ChannelID)})
	}
	audio := state.Audio
	return ClientViewDTO{
		UserID:           strconv.FormatInt(state.UserID, 10),
		ChatRevision:     formatUint64(state.ChatRevision),
		ConnectionStatus: string(state.Status),
		LastError:        lastError,
		Server:           ServerDTO{Name: state.Server.Name, Version: state.Server.Version, DefaultChannelID: defaultChannelID(state.Server.DefaultChannelID)},
		Revision:         formatUint64(state.Revision),
		SessionID:        formatUint64(state.SessionID),
		ChannelID:        formatUint64(state.ChannelID),
		CanKick:          state.Permissions&protocol.PrivilegeKick != 0,
		CanBan:           state.Permissions&protocol.PrivilegeBan != 0,
		CanDrag:          state.Permissions&protocol.PrivilegeDrag != 0,
		CanAdmin:         admin,
		IsOwner:          state.Permissions&protocol.PrivilegeOwner != 0,
		JoinLevel:        levelFor(state.JoinLevel),
		SnapshotFresh:    state.Fresh,
		HotkeysAvailable: hotkeys.Available,
		Channels:         channels,
		Participants:     participants,
		ScreenStreams:    streams,
		Audio: AudioStateDTO{
			Muted:                     audio.Muted,
			Deafened:                  audio.Deafened,
			CaptureAvailable:          audio.CaptureAvailable,
			RNNoiseAvailable:          voice.NoiseSuppressionAvailable(),
			RNNoiseEnabled:            audio.NoiseSuppression && audio.NoiseSuppressor == "rnnoise",
			NoiseSuppressor:           audio.NoiseSuppressor,
			EchoCancellation:          audio.EchoCancellation,
			LocalVQEAvailable:         audio.LocalVQEAvailable,
			EchoCancellationAvailable: audio.EchoCancellationAvailable,
			ProcessingLoading:         audio.ProcessingLoading,
			ProcessingFailed:          audio.ProcessingFailed,
			RNNoiseSensitivity:        audio.NoiseStrength,
			MicrophoneGain:            audio.MicrophoneGain,
			VADEnabled:                audio.VADEnabled,
			WebRTCVADAvailable:        voice.WebRTCVADAvailable(),
			VADMode:                   audio.VADMode,
			VADSensitivity:            audio.VADSensitivity,
			VADOpen:                   audio.VADOpen,
		},
		SoundPack:    audio.SoundPack,
		SoundVolume:  audio.SoundVolume,
		MuteOnAway:   audio.MuteOnAway,
		DeafenOnAway: audio.DeafenOnAway,
		SoundCues:    audio.SoundCues,
	}
}

func eventDTO(event diag.Event) ClientEventDTO {
	dto := ClientEventDTO{
		Sequence: formatUint64(event.Sequence),
		Time:     time.UnixMilli(event.TimeMS).UTC().Format(time.RFC3339Nano),
		Kind:     event.Kind,
		Message:  event.Message,
	}
	if event.Revision != 0 {
		dto.Revision = formatUint64(event.Revision)
	}
	return dto
}

func audioDeviceDTOs(devices []audio.DeviceInfo) []AudioDeviceDTO {
	result := make([]AudioDeviceDTO, 0, len(devices))
	for _, device := range devices {
		result = append(result, AudioDeviceDTO{ID: device.ID, Name: device.Name, IsDefault: device.IsDefault})
	}
	return result
}

func formatUint64(value uint64) string { return strconv.FormatUint(value, 10) }

func parseUint64(value, field string, allowZero bool) (uint64, error) {
	if value == "" {
		if allowZero {
			return 0, nil
		}
		return 0, &validationError{Field: field, Message: "значение обязательно"}
	}
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil || (!allowZero && parsed == 0) {
		return 0, &validationError{Field: field, Message: "некорректное значение"}
	}
	return parsed, nil
}

func defaultChannelID(id uint64) string {
	if id == 0 {
		return ""
	}
	return formatUint64(id)
}
