package wailsui

import (
	"context"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/sdk"
)

func StartEventBridge(ctx context.Context, app *application.App, client *sdk.Client) func() {
	bridgeCtx, cancel := context.WithCancel(ctx)
	stateChanges, unsubscribeState := client.Subscribe(bridgeCtx)
	eventChanges, unsubscribeEvents := client.Diag().SubscribeEvents(bridgeCtx)
	members, unsubscribeMembers := client.SubscribeMembers(bridgeCtx)
	go func() {
		for range stateChanges {
			app.Event.Emit("client-state-changed", true)
		}
	}()
	go func() {
		ticker := time.NewTicker(time.Second / 30)
		defer ticker.Stop()
		var lastSequence uint64
		for {
			select {
			case <-bridgeCtx.Done():
				return
			case <-ticker.C:
				sample := client.Diag().AudioMeter()
				if sample.Sequence == lastSequence {
					continue
				}
				lastSequence = sample.Sequence
				app.Event.Emit("audio-meter", AudioMeterDTO{Input: sample.Input, Processed: sample.Processed, Transmitted: sample.Transmitted})
			}
		}
	}()
	go func() {
		for range eventChanges {
			app.Event.Emit("client-event-log-changed", true)
			app.Event.Emit("client-state-changed", true)
		}
	}()
	// The core decides who entered the channel; the window only shows it.
	go func() {
		for event := range members {
			if event.Kind == sdk.MemberJoined {
				app.Event.Emit("member-joined", MemberJoinedDTO{SessionID: formatUint64(event.SessionID), Name: event.Name, ChannelID: formatUint64(event.ChannelID)})
			}
		}
	}()
	return func() {
		cancel()
		unsubscribeState()
		unsubscribeEvents()
		unsubscribeMembers()
	}
}

// MemberJoinedDTO is someone else entering the local channel.
type MemberJoinedDTO struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	ChannelID string `json:"channelId"`
}
