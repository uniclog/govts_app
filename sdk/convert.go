package sdk

import (
	"maps"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/rnnoise"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/domain"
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

func channelAudio(profile domain.AudioProfile) ChannelAudio {
	codec := "unknown"
	if profile.Codec == domain.AudioCodecOpus {
		codec = "opus"
	}
	application := "unknown"
	switch profile.Application {
	case domain.OpusApplicationAudio:
		application = "audio"
	case domain.OpusApplicationVoIP:
		application = "voip"
	}
	return ChannelAudio{
		Codec: codec, SampleRate: profile.SampleRate, Channels: profile.Channels,
		FrameDurationMS: profile.FrameDurationMS, Bitrate: profile.Bitrate, Application: application,
	}
}

func (c *Client) stateFrom(view clientcore.ClientViewState) State {
	localVQE := c.core.LocalVQEAvailable()
	noiseEnabled := view.RNNoiseEnabled && rnnoise.Available ||
		view.NoiseSuppressor == audio.NoiseGTCRN && localVQE && !view.ProcessingLoading && !view.ProcessingFailed
	state := State{
		Status: statusFrom(view.ConnectionStatus),
		Server: ServerInfo{
			Name:             view.ServerInfo.Name,
			Version:          view.ServerInfo.Version,
			DefaultChannelID: uint64(view.ServerInfo.DefaultChannelID),
		},
		Revision:      uint64(view.Revision),
		Fresh:         view.SnapshotFresh,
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
			Muted:                     view.Muted,
			Deafened:                  view.Deafened,
			CaptureAvailable:          view.CaptureAvailable,
			NoiseSuppression:          noiseEnabled,
			NoiseSuppressor:           view.NoiseSuppressor,
			EchoCancellation:          view.EchoCancellation,
			LocalVQEAvailable:         localVQE,
			EchoCancellationAvailable: c.core.EchoCancellationAvailable(),
			ProcessingLoading:         view.ProcessingLoading,
			ProcessingFailed:          view.ProcessingFailed,
			NoiseStrength:             view.RNNoiseSensitivity,
			MicrophoneGain:            view.MicrophoneGain,
			VADEnabled:                view.VADEnabled,
			VADMode:                   view.VADMode,
			VADSensitivity:            view.VADSensitivity,
			VADOpen:                   view.VADOpen,
			SoundPack:                 view.SoundPack,
			SoundVolume:               view.SoundVolume,
			SoundCues:                 maps.Clone(view.SoundCues),
			MuteOnAway:                view.MuteOnAway,
			DeafenOnAway:              view.DeafenOnAway,
		},
	}
	for _, ch := range view.Channels {
		state.Channels = append(state.Channels, Channel{
			ID: uint64(ch.ID), ParentID: uint64(ch.ParentID), Name: ch.Name, Topic: ch.Topic,
			Description: ch.Description, Position: ch.Position, MaxUsers: ch.MaxUsers, MinJoinLevel: ch.MinJoinLevel,
			Audio: channelAudio(ch.Audio),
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
