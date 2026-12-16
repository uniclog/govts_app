//go:build !ios

package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/internal/sdktest"
)

func newClient(t *testing.T) *sdk.Client {
	t.Helper()
	client, err := sdk.New(sdk.Config{DataDir: t.TempDir(), Audio: sdk.NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close(context.Background()) })
	return client
}

// waitFor waits until ok accepts the client's state.
func waitFor(ctx context.Context, t *testing.T, client *sdk.Client, what string, ok func(sdk.State) bool) sdk.State {
	t.Helper()
	changes, unsubscribe := client.Subscribe(ctx)
	defer unsubscribe()
	for {
		if state := client.State(); ok(state) {
			return state
		}
		select {
		case <-changes:
		case <-ctx.Done():
			t.Fatalf("%s: %v (last error %q)", what, ctx.Err(), client.LastError())
		}
	}
}

// waitMessage polls target until a message with text arrives.
func waitMessage(ctx context.Context, t *testing.T, client *sdk.Client, target chat.Target, text string) {
	t.Helper()
	for {
		page, err := client.Chat().History(ctx, target, 0)
		if err == nil {
			for _, message := range page.Messages {
				if message.Text == text {
					return
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no message %q in %s %d: %v", text, target.Kind, target.ID, err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestEchoBotAnswersChannelAndDirectMessages(t *testing.T) {
	server := sdktest.StartServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	user := newClient(t)
	if err := user.Connect(sdk.ConnectOptions{Name: "Alice", Server: server}); err != nil {
		t.Fatal(err)
	}
	userState := waitFor(ctx, t, user, "user connects", func(s sdk.State) bool {
		return s.Status == sdk.StatusConnected && s.ChannelID != 0
	})
	channel := chat.Target{Kind: chat.Channel, ID: int64(userState.ChannelID)}
	// Written before the bot comes: it must stay unanswered.
	if _, err := user.Chat().Send(ctx, channel, "before the bot"); err != nil {
		t.Fatal(err)
	}

	bot := newClient(t)
	botCtx, stopBot := context.WithCancel(ctx)
	ready := make(chan struct{}, 1)
	logf := func(format string, args ...any) {
		t.Logf(format, args...)
		if strings.HasPrefix(format, "answering in channel") {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- run(botCtx, bot, options{Server: server, Name: "EchoBot", Channel: "Default", Prefix: "echo: "}, logf)
	}()
	defer func() {
		stopBot()
		<-done
	}()
	botState := waitFor(ctx, t, user, "bot joins the channel", func(s sdk.State) bool {
		for _, p := range s.Participants {
			if p.Name == "EchoBot" && p.ChannelID == userState.ChannelID {
				return true
			}
		}
		return false
	})
	var botUser int64
	for _, p := range botState.Participants {
		if p.Name == "EchoBot" {
			botUser = p.UserID
		}
	}
	select {
	case <-ready: // the bot noted where the channel history ends
	case <-ctx.Done():
		t.Fatal("the bot did not start answering")
	}

	if _, err := user.Chat().Send(ctx, channel, "hello"); err != nil {
		t.Fatal(err)
	}
	waitMessage(ctx, t, user, channel, "echo: hello")

	direct := chat.Target{Kind: chat.Direct, ID: botUser}
	if _, err := user.Chat().Send(ctx, direct, "just for you"); err != nil {
		t.Fatal(err)
	}
	waitMessage(ctx, t, user, direct, "echo: just for you")

	page, err := user.Chat().History(ctx, channel, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range page.Messages {
		if strings.Contains(message.Text, "before the bot") && message.Text != "before the bot" {
			t.Fatalf("the bot answered history from before it came: %q", message.Text)
		}
		if strings.HasPrefix(message.Text, "echo: echo:") {
			t.Fatalf("the bot answered itself: %q", message.Text)
		}
	}
}

func TestFindChannelByNameOrID(t *testing.T) {
	channels := []sdk.Channel{{ID: 1, Name: "General"}, {ID: 7, Name: "Music"}}
	for input, want := range map[string]uint64{"music": 7, "7": 7, "General": 1, "3": 0, "Lobby": 0} {
		if got := findChannel(channels, input); got != want {
			t.Errorf("findChannel(%q) = %d, want %d", input, got, want)
		}
	}
}
