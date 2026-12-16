package wailsui

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"uniclog.io/sonoryx/sdk"
)

func TestViewDTOKeepsUint64IdentifiersExact(t *testing.T) {
	view := sdk.State{
		Status:    sdk.StatusConnected,
		Revision:  math.MaxUint64,
		SessionID: math.MaxUint64,
		ChannelID: uint64(1) << 53,
		Channels: []sdk.Channel{{
			ID:       math.MaxUint64,
			ParentID: uint64(1) << 53,
		}},
		Participants: []sdk.Participant{{
			SessionID: math.MaxUint64,
			Name:      "alice",
			ChannelID: math.MaxUint64,
			Self:      true,
			Speaking:  true,
		}},
	}

	dto := viewDTO(view, "")
	if dto.Revision != "18446744073709551615" || dto.SessionID != "18446744073709551615" {
		t.Fatalf("top-level identifiers lost precision: %#v", dto)
	}
	if dto.ChannelID != "9007199254740992" || dto.Channels[0].ID != "18446744073709551615" {
		t.Fatalf("channel identifiers lost precision: %#v", dto.Channels[0])
	}
	view.Audio.Muted = true
	view.Audio.Deafened = true
	view.Audio.CaptureAvailable = false
	dto = viewDTO(view, "")
	if !dto.Participants[0].Speaking || !dto.Participants[0].Local || !dto.Participants[0].Muted || !dto.Participants[0].Deafened || dto.Audio.CaptureAvailable {
		t.Fatalf("participant flags = %#v, audio = %#v", dto.Participants[0], dto.Audio)
	}
}

func TestViewDTOUsesNonNilArrays(t *testing.T) {
	dto := viewDTO(sdk.State{}, "")
	if dto.Channels == nil || dto.Participants == nil {
		t.Fatalf("nil arrays in DTO: %#v", dto)
	}
}

func TestViewDTOExposesOnlyChannelAccessNotLevels(t *testing.T) {
	view := sdk.State{JoinLevel: 24, Channels: []sdk.Channel{
		{ID: 1, Name: "default"},
		{ID: 2, Name: "private", MinJoinLevel: 25},
	}}
	dto := viewDTO(view, "")
	if !dto.Channels[0].CanJoin || dto.Channels[1].CanJoin {
		t.Fatalf("channel access flags = %+v", dto.Channels)
	}
	encoded, err := json.Marshal(dto)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte("joinLevel")) || bytes.Contains(encoded, []byte("minJoinLevel")) {
		t.Fatalf("UI response leaked numeric levels: %s", encoded)
	}
}

func TestParseUint64RejectsMalformedAndZeroIdentifiers(t *testing.T) {
	for _, value := range []string{"", "0", "-1", "1.5", "18446744073709551616"} {
		if _, err := parseUint64(value, "channelId", false); err == nil {
			t.Fatalf("accepted channel ID %q", value)
		}
	}
	if got, err := parseUint64("18446744073709551615", "channelId", false); err != nil || got != math.MaxUint64 {
		t.Fatalf("max uint64 = %d, %v", got, err)
	}
}
