package sdk

import (
	"maps"
	"strconv"

	"uniclog.io/sonoryx/internal/clientcore"
)

func statusFrom(status clientcore.ConnectionStatus) ConnectionStatus {
	switch status {
	case clientcore.ConnectionConnecting:
		return StatusConnecting
	case clientcore.ConnectionConnected:
		return StatusConnected
	case clientcore.ConnectionReconnecting:
		return StatusReconnecting
	default:
		return StatusDisconnected
	}
}

func (c *Client) stateFrom(view clientcore.ClientViewState) State {
	state := State{
		Status: statusFrom(view.ConnectionStatus),
		Server: ServerInfo{
			Name:             view.ServerInfo.Name,
			Version:          view.ServerInfo.Version,
			DefaultChannelID: uint64(view.ServerInfo.DefaultChannelID),
		},
		Revision:      uint64(view.Revision),
		SessionID:     view.SessionID,
		UserID:        view.UserID,
		ChannelID:     uint64(view.ChannelID),
		JoinLevel:     view.JoinLevel,
		Permissions:   view.Permissions,
		ChatRevision:  view.ChatRevision,
		Channels:      make([]Channel, 0, len(view.Channels)),
		Participants:  make([]Participant, 0, len(view.Participants)),
		ScreenStreams: make([]ScreenStream, 0, len(view.ScreenStreams)),
		Audio: AudioState{
			Muted:            view.Muted,
			Deafened:         view.Deafened,
			CaptureAvailable: view.CaptureAvailable,
			NoiseSuppression: view.RNNoiseEnabled,
			NoiseStrength:    view.RNNoiseSensitivity,
			MicrophoneGain:   view.MicrophoneGain,
			VADEnabled:       view.VADEnabled,
			VADMode:          view.VADMode,
			VADSensitivity:   view.VADSensitivity,
			VADOpen:          view.VADOpen,
			SoundPack:        view.SoundPack,
			SoundVolume:      view.SoundVolume,
			SoundCues:        maps.Clone(view.SoundCues),
			MuteOnAway:       view.MuteOnAway,
			DeafenOnAway:     view.DeafenOnAway,
		},
	}
	for _, ch := range view.Channels {
		state.Channels = append(state.Channels, Channel{
			ID: uint64(ch.ID), ParentID: uint64(ch.ParentID), Name: ch.Name, Topic: ch.Topic,
			Description: ch.Description, Position: ch.Position, MaxUsers: ch.MaxUsers, MinJoinLevel: ch.MinJoinLevel,
		})
	}
	for _, p := range view.Participants {
		self := p.SessionID == view.SessionID
		volume := float32(1)
		if !self {
			volume = c.core.ParticipantVolume(p.SessionID)
		}
		state.Participants = append(state.Participants, Participant{
			SessionID: p.SessionID, UserID: p.UserID, Name: p.DisplayName, ChannelID: uint64(p.ChannelID),
			Self: self, Muted: p.Muted, Deafened: p.Deafened, Away: p.Away,
			Speaking: view.Speaking[p.SessionID], Volume: volume,
		})
	}
	for _, s := range view.ScreenStreams {
		state.ScreenStreams = append(state.ScreenStreams, ScreenStream{ID: uint64(s.ID), OwnerSessionID: s.OwnerSessionID, ChannelID: uint64(s.ChannelID)})
	}
	return state
}

func formatID(id uint64) string { return strconv.FormatUint(id, 10) }

func parseID(value string) (uint64, error) { return strconv.ParseUint(value, 10, 64) }
