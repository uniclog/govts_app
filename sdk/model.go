package sdk

import "uniclog.io/sonoryx/internal/clientcore"

// 64-bit identifiers are encoded as JSON strings: session IDs use the whole
// unsigned range, which neither JavaScript numbers nor Java's signed long hold.

// ConnectionStatus is the state of the connection to the server.
type ConnectionStatus string

const (
	StatusDisconnected ConnectionStatus = "disconnected"
	StatusConnecting   ConnectionStatus = "connecting"
	StatusConnected    ConnectionStatus = "connected"
	// StatusReconnecting: the session was lost and the client is trying to
	// restore it on its own; the UI keeps the last state on screen.
	StatusReconnecting ConnectionStatus = "reconnecting"
)

// State is a consistent view of the client at one moment.
type State struct {
	Status    ConnectionStatus `json:"status"`
	Server    ServerInfo       `json:"server"`
	Revision  uint64           `json:"revision,string"`
	SessionID uint64           `json:"sessionId,string"`
	UserID    int64            `json:"userId,string"`
	ChannelID uint64           `json:"channelId,string"`
	JoinLevel uint16           `json:"joinLevel"`
	// Permissions is a set of admin.Permission* bits.
	Permissions   uint8          `json:"permissions"`
	ChatRevision  uint64         `json:"chatRevision,string"`
	Channels      []Channel      `json:"channels"`
	Participants  []Participant  `json:"participants"`
	ScreenStreams []ScreenStream `json:"screenStreams"`
	Audio         AudioState     `json:"audio"`
}

type ServerInfo struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	DefaultChannelID uint64 `json:"defaultChannelId,string"`
}

type Channel struct {
	ID           uint64 `json:"id,string"`
	ParentID     uint64 `json:"parentId,string"`
	Name         string `json:"name"`
	Topic        string `json:"topic"`
	Description  string `json:"description"`
	Position     uint32 `json:"position"`
	MaxUsers     uint32 `json:"maxUsers"`
	MinJoinLevel uint16 `json:"minJoinLevel"`
}

type Participant struct {
	SessionID uint64 `json:"sessionId,string"`
	UserID    int64  `json:"userId,string"`
	Name      string `json:"name"`
	ChannelID uint64 `json:"channelId,string"`
	Self      bool   `json:"self"`
	Muted     bool   `json:"muted"`
	Deafened  bool   `json:"deafened"`
	Away      bool   `json:"away"`
	Speaking  bool   `json:"speaking"`
	// Volume is the local playback volume of this participant (1 = as sent).
	Volume float32 `json:"volume"`
}

type ScreenStream struct {
	ID             uint64 `json:"id,string"`
	OwnerSessionID uint64 `json:"ownerSessionId,string"`
	ChannelID      uint64 `json:"channelId,string"`
}

// AudioState holds the local audio switches and processing settings.
type AudioState struct {
	Muted            bool    `json:"muted"`
	Deafened         bool    `json:"deafened"`
	CaptureAvailable bool    `json:"captureAvailable"`
	NoiseSuppression bool    `json:"noiseSuppression"`
	NoiseStrength    float32 `json:"noiseStrength"`
	MicrophoneGain   float32 `json:"microphoneGain"`
	VADEnabled       bool    `json:"vadEnabled"`
	VADMode          string  `json:"vadMode"`
	VADSensitivity   float32 `json:"vadSensitivity"`
	// VADOpen: the voice gate currently lets the microphone through.
	VADOpen      bool            `json:"vadOpen"`
	SoundPack    string          `json:"soundPack"`
	SoundVolume  float32         `json:"soundVolume"`
	SoundCues    map[string]bool `json:"soundCues"`
	MuteOnAway   bool            `json:"muteOnAway"`
	DeafenOnAway bool            `json:"deafenOnAway"`
}

// ConnectionStats are the measured network figures of the current session.
// Loss values are shares from 0 to 1.
type ConnectionStats struct {
	PingMS          float64 `json:"pingMs"`
	PingVariationMS float64 `json:"pingVariationMs"`
	PingAvailable   bool    `json:"pingAvailable"`
	IncomingLoss    float64 `json:"incomingLoss"`
	IncomingKnown   bool    `json:"incomingKnown"`
	OutgoingLoss    float64 `json:"outgoingLoss"`
	OutgoingKnown   bool    `json:"outgoingKnown"`
	// RecoveredLoss: incoming frames restored from a redundant copy.
	RecoveredLoss float64 `json:"recoveredLoss"`
	// ConcealedLoss: incoming frames replaced by packet loss concealment.
	ConcealedLoss float64 `json:"concealedLoss"`
}

// AudioMeter holds microphone levels from 0 to 1: as captured, after
// processing, and as sent.
type AudioMeter struct {
	Input       float32 `json:"input"`
	Processed   float32 `json:"processed"`
	Transmitted float32 `json:"transmitted"`
}

// Event is an entry of the client's event log: connection changes, errors,
// server notices. Code and Params are for the client to translate or react
// to (see the Event* constants); Message is the core's own Russian text.
type Event struct {
	Sequence uint64            `json:"sequence,string"`
	TimeMS   int64             `json:"timeMs"`
	Kind     string            `json:"kind"`
	Code     string            `json:"code"`
	Params   map[string]string `json:"params,omitempty"`
	Message  string            `json:"message"`
	Revision uint64            `json:"revision,string"`
}

// Event codes; the params each one carries follow it.
const (
	EventConnecting        = clientcore.EventConnecting        // server
	EventConnected         = clientcore.EventConnected         //
	EventRestored          = clientcore.EventRestored          //
	EventDisconnected      = clientcore.EventDisconnected      //
	EventFailed            = clientcore.EventFailed            // error
	EventServerUnreachable = clientcore.EventServerUnreachable // delay_ms
	EventConnectionLost    = clientcore.EventConnectionLost    // error, delay_ms
	EventServerKeyChanged  = clientcore.EventServerKeyChanged  // endpoint
	EventServerKeyTrusted  = clientcore.EventServerKeyTrusted  // endpoint
	EventChannelDenied     = clientcore.EventChannelDenied     // channel
	EventChannelJoinFailed = clientcore.EventChannelJoinFailed // channel, error
	EventAudioDevice       = clientcore.EventAudioDevice       //
	EventParticipantNotice = clientcore.EventParticipantNotice // text
	EventChannelNotice     = clientcore.EventChannelNotice     // text
	EventServerNotice      = clientcore.EventServerNotice      // text
)

// MemberEventKind names what happened to another member of the local channel.
type MemberEventKind string

const MemberJoined MemberEventKind = "joined"

type MemberEvent struct {
	Kind      MemberEventKind `json:"kind"`
	SessionID uint64          `json:"sessionId,string"`
	Name      string          `json:"name"`
	ChannelID uint64          `json:"channelId,string"`
}

// ServerKeyChange is a server whose identity key differs from the pinned one.
// The connection waits until the user trusts the new key or disconnects.
type ServerKeyChange struct {
	Endpoint            string `json:"endpoint"`
	PreviousFingerprint string `json:"previousFingerprint"`
	NewFingerprint      string `json:"newFingerprint"`
}
