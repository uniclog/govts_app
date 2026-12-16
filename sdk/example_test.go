package sdk_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
)

// A client without sound connects, waits for the server's state and writes
// to its channel. The data directory keeps the client's key, and the key is
// its account on the server: reuse the directory between runs.
func Example() {
	client, err := sdk.New(sdk.Config{DataDir: "sonoryx-data", Audio: sdk.NullAudio{}})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close(context.Background())

	if err := client.Connect(sdk.ConnectOptions{Name: "Bot", Server: "203.0.113.5:9000"}); err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	state, err := waitConnected(ctx, client)
	if err != nil {
		log.Fatal(err)
	}

	channel := chat.Target{Kind: chat.Channel, ID: int64(state.ChannelID)}
	if _, err := client.Chat().Send(ctx, channel, "Hello from the Go SDK"); err != nil {
		log.Fatal(err)
	}
	page, err := client.Chat().History(ctx, channel, 0)
	if err != nil {
		log.Fatal(err)
	}
	for _, message := range page.Messages {
		fmt.Printf("%s: %s\n", message.SenderName, message.Text)
	}
}

// waitConnected waits for the first full state after Connect. A refused
// connection ends in StatusDisconnected with the reason in LastError.
func waitConnected(ctx context.Context, client *sdk.Client) (sdk.State, error) {
	changes, unsubscribe := client.Subscribe(ctx)
	defer unsubscribe()
	for {
		state := client.State()
		if state.Status == sdk.StatusConnected && state.Fresh {
			return state, nil
		}
		if state.Status == sdk.StatusDisconnected && client.LastError() != "" {
			return state, fmt.Errorf("connection refused: %s", client.LastError())
		}
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-changes:
		}
	}
}

// Subscribe signals every change; State is read after each signal. The
// chat revision tells when to fetch new messages.
func ExampleClient_Subscribe() {
	client, err := sdk.New(sdk.Config{DataDir: "sonoryx-data", Audio: sdk.NullAudio{}})
	if err != nil {
		log.Fatal(err)
	}
	defer client.Close(context.Background())
	if err := client.Connect(sdk.ConnectOptions{Name: "Watcher", Server: "203.0.113.5:9000"}); err != nil {
		log.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	changes, unsubscribe := client.Subscribe(ctx)
	defer unsubscribe()
	var chatRevision uint64
	for range changes {
		state := client.State()
		if state.Status != sdk.StatusConnected {
			continue // reconnecting: the client restores the session itself
		}
		fmt.Printf("%d participants in %d channels\n", len(state.Participants), len(state.Channels))
		if state.ChatRevision != chatRevision {
			chatRevision = state.ChatRevision
			// Fetch messages newer than the last one seen:
			// client.Chat().Do(ctx, chat.Request{Operation: chat.History, Target: …, Cursor: lastID, Forward: true})
		}
	}
}
