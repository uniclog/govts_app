package sdk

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
	Status   ConnectionStatus `json:"status"`
	Server   ServerInfo       `json:"server"`
	Revision uint64           `json:"revision,string"`
	// Fresh: the server's full state arrived after the last (re)connect;
	// until then the lists may be the ones kept from before.
	Fresh     bool   `json:"fresh"`
	SessionID uint64 `json:"sessionId,string"`
	UserID    int64  `json:"userId,string"`
	ChannelID uint64 `json:"channelId,string"`
	JoinLevel uint16 `json:"joinLevel"`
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
	// Audio is the voice format the channel uses.
	Audio ChannelAudio `json:"audio"`
}

// ChannelAudio is a channel's voice format. Codec is "opus" or "unknown";
// Application is "voip", "audio" or "unknown".
type ChannelAudio struct {
	Codec           string `json:"codec"`
	SampleRate      uint32 `json:"sampleRate"`
	Channels        uint8  `json:"channels"`
	FrameDurationMS uint16 `json:"frameDurationMs"`
	Bitrate         uint32 `json:"bitrate"`
	Application     string `json:"application"`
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
	Muted                     bool    `json:"muted"`
	Deafened                  bool    `json:"deafened"`
	CaptureAvailable          bool    `json:"captureAvailable"`
	NoiseSuppression          bool    `json:"noiseSuppression"`
	NoiseSuppressor           string  `json:"noiseSuppressor"`
	EchoCancellation          bool    `json:"echoCancellation"`
	LocalVQEAvailable         bool    `json:"localVQEAvailable"`
	EchoCancellationAvailable bool    `json:"echoCancellationAvailable"`
	ProcessingLoading         bool    `json:"processingLoading"`
	ProcessingFailed          bool    `json:"processingFailed"`
	NoiseStrength             float32 `json:"noiseStrength"`
	MicrophoneGain            float32 `json:"microphoneGain"`
	VADEnabled                bool    `json:"vadEnabled"`
	VADMode                   string  `json:"vadMode"`
	VADSensitivity            float32 `json:"vadSensitivity"`
	// VADOpen: the voice gate currently lets the microphone through.
	VADOpen      bool            `json:"vadOpen"`
	SoundPack    string          `json:"soundPack"`
	SoundVolume  float32         `json:"soundVolume"`
	SoundCues    map[string]bool `json:"soundCues"`
	MuteOnAway   bool            `json:"muteOnAway"`
	DeafenOnAway bool            `json:"deafenOnAway"`
}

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
