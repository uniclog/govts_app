package clientcore

import (
	"context"

	client "uniclog.io/sonoryx/internal/clientcore/internal/live"
)

type ClientViewState = client.ClientViewState
type ServerRequestError = client.ServerRequestError
type ConnectionStats = client.ConnectionStats
type ConnectionStatus = client.ConnectionStatus
type AudioMeterSample = client.AudioMeterSample
type NotificationSoundKind = client.NotificationSoundKind

const (
	ConnectionConnected        = client.ConnectionConnected
	ConnectionConnecting       = client.ConnectionConnecting
	ConnectionDisconnected     = client.ConnectionDisconnected
	ConnectionReconnecting     = client.ConnectionReconnecting
	DefaultParticipantVolume   = client.DefaultParticipantVolume
	MaxParticipantVolume       = client.MaxParticipantVolume
	MaxMicrophoneGain          = client.MaxMicrophoneGain
	NotificationMicMuted       = client.NotificationMicMuted
	NotificationMicUnmuted     = client.NotificationMicUnmuted
	NotificationSpeakerMuted   = client.NotificationSpeakerMuted
	NotificationSpeakerUnmuted = client.NotificationSpeakerUnmuted
)

// MemberEvent is another participant entering the local channel (see
// client.MemberEvent). Clients show it; they do not detect it themselves.
type MemberEvent = client.MemberEvent
type MemberEventKind = client.MemberEventKind

const MemberJoined = client.MemberJoined

// SubscribeMembers streams events about other members of the local channel
// until ctx ends or the returned function is called. Each subscriber has a
// buffer of 32 events; when a subscriber falls behind and its buffer is full,
// the event that has waited longest is dropped. The core never waits for a
// subscriber.
func (a *App) SubscribeMembers(ctx context.Context) (<-chan MemberEvent, func()) {
	return a.state.SubscribeMembers(ctx)
}
