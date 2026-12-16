// Package diag reads what a client measures and logs about itself: network
// and voice statistics, microphone levels and the event log. Reach it
// through sdk.Client.Diag.
package diag

import (
	"context"
	"maps"

	"uniclog.io/sonoryx/internal/clientcore"
)

// Client reads the diagnostics of one sdk.Client.
type Client struct{ core *clientcore.App }

// New is called by package sdk.
func New(core *clientcore.App) *Client { return &Client{core: core} }

// Stats are the measured network and voice figures of the current session.
// Loss values are shares from 0 to 1. 64-bit identifiers are JSON strings.
type Stats struct {
	// Status is "disconnected", "connecting", "connected" or "reconnecting".
	Status     string `json:"status"`
	SessionID  uint64 `json:"sessionId,string"`
	Generation uint64 `json:"generation,string"`

	PingMS                 float64 `json:"pingMs"`
	PingVariationMS        float64 `json:"pingVariationMs"`
	PingAvailable          bool    `json:"pingAvailable"`
	PingVariationAvailable bool    `json:"pingVariationAvailable"`
	PingSampleAtMS         int64   `json:"pingSampleAtMs"`
	IncomingLoss           float64 `json:"incomingLoss"`
	IncomingKnown          bool    `json:"incomingKnown"`
	IncomingSampleAtMS     int64   `json:"incomingSampleAtMs"`
	OutgoingLoss           float64 `json:"outgoingLoss"`
	OutgoingKnown          bool    `json:"outgoingKnown"`
	// RecoveredLoss: incoming frames restored from a redundant copy.
	RecoveredLoss float64 `json:"recoveredLoss"`
	// ConcealedLoss: incoming frames replaced by packet loss concealment.
	ConcealedLoss float64 `json:"concealedLoss"`
	// Loss bursts of one, two and three or more frames in a row.
	LossBurstsSingle int `json:"lossBurstsSingle"`
	LossBurstsDouble int `json:"lossBurstsDouble"`
	LossBurstsLong   int `json:"lossBurstsLong"`

	Voice VoiceStats `json:"voice"`
}

// VoiceStats describe the voice stream: how many frames each packet carries
// in each direction and why packets were dropped.
type VoiceStats struct {
	ReceivedCopies uint64         `json:"receivedCopies"`
	Incoming       VoiceDirection `json:"incoming"`
	Outgoing       VoiceDirection `json:"outgoing"`
	Drops          VoiceDrops     `json:"drops"`
}

// VoiceDirection is one direction of the voice stream. Desired, Allowed and
// Actual are frames per packet; Reason is the protocol's restriction code.
type VoiceDirection struct {
	Known    bool   `json:"known"`
	Desired  byte   `json:"desired"`
	Allowed  byte   `json:"allowed"`
	Actual   byte   `json:"actual"`
	Reason   byte   `json:"reason"`
	Limited  bool   `json:"limited"`
	Restored uint64 `json:"restored"`
	Late     uint64 `json:"late"`
	// PLC counts concealed frames; incoming only.
	PLC uint64 `json:"plc"`
}

// VoiceDrops count voice packets dropped, by cause.
type VoiceDrops struct {
	Size         uint64 `json:"size"`
	Protocol     uint64 `json:"protocol"`
	Budget       uint64 `json:"budget"`
	RepairBudget uint64 `json:"repairBudget"`
	Queue        uint64 `json:"queue"`
	Write        uint64 `json:"write"`
}

// Stats returns the figures of the current session.
func (c *Client) Stats() Stats {
	s := c.core.ConnectionStats()
	v := s.Voice
	status := statusName(s.Status)
	return Stats{
		Status: status, SessionID: s.SessionID, Generation: s.Generation,
		PingMS: s.PingMS, PingVariationMS: s.PingVariationMS, PingAvailable: s.PingAvailable,
		PingVariationAvailable: s.PingVariationAvailable, PingSampleAtMS: s.PingSampleAtMS,
		IncomingLoss: s.IncomingLoss, IncomingKnown: s.IncomingKnown, IncomingSampleAtMS: s.IncomingSampleAtMS,
		OutgoingLoss: s.OutgoingLoss, OutgoingKnown: s.OutgoingKnown,
		RecoveredLoss: s.RecoveredLoss, ConcealedLoss: s.ConcealedLoss,
		LossBurstsSingle: s.LossBurstsSingle, LossBurstsDouble: s.LossBurstsDouble, LossBurstsLong: s.LossBurstsLong,
		Voice: VoiceStats{
			ReceivedCopies: v.ReceivedCopies,
			Incoming: VoiceDirection{
				Known: v.RemoteKnown, Desired: v.Remote.DesiredFrames, Allowed: v.Remote.AllowedFrames, Actual: v.RemoteActual,
				Reason: v.Remote.Reason, Limited: v.RemoteLimited, Restored: v.Incoming.Restored, Late: v.Incoming.Late, PLC: v.Incoming.PLC,
			},
			Outgoing: VoiceDirection{
				Known: status == "connected", Desired: v.Local.DesiredFrames, Allowed: v.Local.AllowedFrames, Actual: v.Actual,
				Reason: v.Local.Reason, Limited: v.Limited, Restored: v.Outgoing.Restored, Late: v.Outgoing.Late,
			},
			Drops: VoiceDrops{
				Size: v.Drops.Size, Protocol: v.Drops.Protocol, Budget: v.Drops.Budget,
				RepairBudget: v.Drops.RepairBudget, Queue: v.Drops.Queue, Write: v.Drops.Write,
			},
		},
	}
}

func statusName(status clientcore.ConnectionStatus) string {
	switch status {
	case clientcore.ConnectionConnecting:
		return "connecting"
	case clientcore.ConnectionConnected:
		return "connected"
	case clientcore.ConnectionReconnecting:
		return "reconnecting"
	default:
		return "disconnected"
	}
}

// AudioMeter holds microphone levels from 0 to 1: as captured, after
// processing, and as sent. Sequence grows with every new sample, so a poller
// can skip samples it has seen.
type AudioMeter struct {
	Input       float32 `json:"input"`
	Processed   float32 `json:"processed"`
	Transmitted float32 `json:"transmitted"`
	Sequence    uint64  `json:"sequence,string"`
}

// AudioMeter returns the latest microphone levels.
func (c *Client) AudioMeter() AudioMeter {
	m := c.core.AudioMeterSnapshot()
	return AudioMeter{Input: m.Input, Processed: m.Processed, Transmitted: m.Transmitted, Sequence: m.Sequence}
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

// Events returns log entries with a sequence greater than after.
func (c *Client) Events(after uint64) []Event {
	entries := c.core.EventsAfter(after)
	result := make([]Event, 0, len(entries))
	for _, e := range entries {
		result = append(result, Event{Sequence: e.Sequence, TimeMS: e.Time.UnixMilli(), Kind: e.Kind, Code: e.Code, Params: maps.Clone(e.Params), Message: e.Message, Revision: e.Revision})
	}
	return result
}

// SubscribeEvents signals when the event log grows; read Events after each.
func (c *Client) SubscribeEvents(ctx context.Context) (<-chan struct{}, func()) {
	return c.core.SubscribeEvents(ctx)
}
