package sdk

import (
	"context"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/internal/sdktest"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()
	client, err := New(Config{DataDir: t.TempDir(), Audio: NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close(context.Background()) })
	return client
}

// waitState waits until ok accepts the client's state.
func waitState(ctx context.Context, t *testing.T, client *Client, ok func(State) bool) State {
	t.Helper()
	changes, unsubscribe := client.Subscribe(ctx)
	defer unsubscribe()
	for {
		state := client.State()
		if ok(state) {
			return state
		}
		select {
		case _, open := <-changes:
			if !open {
				t.Fatalf("subscription ended; last state %s, error %q", state.Status, client.LastError())
			}
		case <-ctx.Done():
			t.Fatalf("state not reached: status %s, error %q", state.Status, client.LastError())
		}
	}
}

func connected(state State) bool { return state.Status == StatusConnected && state.ChannelID != 0 }

func TestClientsConnectChatAndRoam(t *testing.T) {
	server := sdktest.StartServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	alice, bob := newTestClient(t), newTestClient(t)
	if err := alice.Connect(ConnectOptions{Name: "Alice", Server: server}); err != nil {
		t.Fatal(err)
	}
	if err := bob.Connect(ConnectOptions{Name: "Bob", Server: server}); err != nil {
		t.Fatal(err)
	}
	aliceState := waitState(ctx, t, alice, connected)
	waitState(ctx, t, bob, func(s State) bool { return connected(s) && len(s.Participants) == 2 })
	aliceState = waitState(ctx, t, alice, func(s State) bool { return len(s.Participants) == 2 })

	var self, other int
	for _, p := range aliceState.Participants {
		if p.Self {
			self++
		} else if p.Name == "Bob" {
			other++
		}
	}
	if self != 1 || other != 1 {
		t.Fatalf("participants = %+v", aliceState.Participants)
	}
	if len(aliceState.Channels) == 0 || aliceState.Server.Version == "" {
		t.Fatalf("state misses server data: %+v", aliceState)
	}

	channel := chat.Target{Kind: chat.Channel, ID: int64(aliceState.ChannelID)}
	if _, err := alice.Chat().Send(ctx, channel, "hello from the SDK"); err != nil {
		t.Fatal(err)
	}
	page, err := bob.Chat().History(ctx, channel, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Text != "hello from the SDK" || page.Messages[0].SenderName != "Alice" {
		t.Fatalf("history = %+v", page.Messages)
	}

	if err := bob.Voice().SetMuted(true); err != nil {
		t.Fatal(err)
	}
	waitState(ctx, t, alice, func(s State) bool {
		for _, p := range s.Participants {
			if p.Name == "Bob" {
				return p.Muted
			}
		}
		return false
	})

	before := alice.State().SessionID
	if err := alice.NetworkChanged(ctx); err != nil {
		t.Fatal(err)
	}
	after := waitState(ctx, t, alice, func(s State) bool { return connected(s) && s.SessionID != before })
	if after.ChannelID != aliceState.ChannelID {
		t.Fatalf("channel after roaming = %d, want %d", after.ChannelID, aliceState.ChannelID)
	}
	if _, err := alice.Chat().Send(ctx, channel, "still here"); err != nil {
		t.Fatalf("chat after roaming: %v", err)
	}
}
