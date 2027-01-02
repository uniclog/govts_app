// Package subscribe defines the local server event API for trusted modules.
// It does not connect to a remote server or grant permissions. A module host
// supplies a Source after checking the module's permissions.
//
// Subscriptions receive future events only, in publication order. Delivery is
// in memory, without replay or persistence. A slow consumer is disconnected
// with ErrOverflow rather than blocking the server or silently losing events.
package subscribe

import (
	"context"
	"errors"
	"time"
)

type Kind string

const (
	ParticipantJoined   Kind = "participant.joined"
	ParticipantLeft     Kind = "participant.left"
	ParticipantMoved    Kind = "participant.moved"
	ParticipantAudio    Kind = "participant.audio"
	ParticipantPresence Kind = "participant.presence"
	ScreenStreamStarted Kind = "screen.started"
	ScreenStreamStopped Kind = "screen.stopped"
	ChannelUpdated      Kind = "channel.updated"
	ChannelDeleted      Kind = "channel.deleted"
)

var (
	ErrOverflow = errors.New("server event subscription overflow")
	ErrClosed   = errors.New("server event source closed")
)

// Options selects event kinds and a queue size. Empty Kinds means all kinds;
// Buffer zero selects 256. The maximum buffer is 4096.
type Options struct {
	Kinds  []Kind
	Buffer int
}

type Source interface {
	Subscribe(context.Context, Options) (Subscription, error)
}

// Subscription owns an independent queue. Close is safe to call repeatedly.
// After Events closes, Err reports overflow, source shutdown, or cancellation;
// explicit Close leaves Err nil unless the subscription already ended with an
// error. Buffered events can still be drained on close.
type Subscription interface {
	Events() <-chan Event
	Err() error
	Close()
}

// Event is a value snapshot with no transport credentials or network addresses.
// Revision is the server state revision, not a per-subscription sequence.
// Left/Moved use SessionID; Joined carries Participant. Other payload fields
// correspond to Kind. At is the UTC publication time; ServerName is captured
// at publication. Names are user input and must be escaped before formatting.
type Event struct {
	Kind         Kind
	Revision     uint64
	At           time.Time
	ServerName   string
	Participant  Participant
	SessionID    uint64
	ChannelID    uint64
	ScreenStream ScreenStream
	Muted        bool
	Deafened     bool
	Away         bool
	Channel      Channel
}

type Participant struct {
	SessionID   uint64
	UserID      int64
	DisplayName string
	ChannelID   uint64
	Muted       bool
	Deafened    bool
	Away        bool
}

type ScreenStream struct {
	ID             uint64
	OwnerSessionID uint64
	ChannelID      uint64
}

type Channel struct {
	ID           uint64
	ParentID     uint64
	Name         string
	Topic        string
	Description  string
	Position     uint32
	MaxUsers     uint32
	MinJoinLevel uint16
	Type         uint8
	Audio        AudioProfile
}

type AudioProfile struct {
	Codec           uint8
	SampleRate      uint32
	Channels        uint8
	FrameDurationMS uint16
	Bitrate         uint32
	Application     uint8
}
