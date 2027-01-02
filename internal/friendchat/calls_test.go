package friendchat

import (
	"context"
	"testing"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/network/friends"
)

func TestCallViewIdentifiesInvitation(t *testing.T) {
	voice, err := sdk.New(sdk.Config{DataDir: t.TempDir(), Audio: sdk.NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	defer voice.Close(context.Background())
	chat := &Chat{call: &activeCall{contact: "friend"}}
	if view := chat.CallView(voice); view.Phase != "connecting" || view.MessageID != "" {
		t.Fatalf("before reservation: %+v", view)
	}
	chat.call.number = 9007199254740993
	if view := chat.CallView(voice); view.MessageID != "9007199254740993" {
		t.Fatalf("invitation ID: %q", view.MessageID)
	}
}

func TestCallFailureSurvivesRemoteCancellation(t *testing.T) {
	for _, state := range []string{"failed", "cancelled", "declined", "missed", "ended"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			chat := &Chat{call: &activeCall{number: 12, cancel: cancel}}
			chat.event(friends.Event{Kind: friends.EventStatus, Message: &friends.Message{
				Number: 12, Call: &friends.Call{State: state},
			}})
			if ctx.Err() == nil {
				t.Fatal("terminal update did not stop the call")
			}
			chat.call = nil
			if got := chat.CallView(nil).Error; got != (state == "failed") {
				t.Fatalf("failure notice for %q: %v", state, got)
			}
			if chat.CallView(nil).Error {
				t.Fatal("failure notice was repeated")
			}
		})
	}
}
