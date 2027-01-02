//go:build !ios

// Command echobot is a small chat bot on the Sonoryx Go SDK. It connects to a
// server without sound, optionally enters a channel, and answers every new
// message in its channel and in direct dialogs with the same text.
//
// It shows what a bot (a Telegram bridge, a moderator, a notifier) needs:
// a data directory that keeps the bot's key and so its account, a client
// without audio, the state subscription, and chat paging by message ID.
//
//	go run ./sdk/examples/echobot -server 203.0.113.5:9000 -name EchoBot -channel Lobby
//
// It is a program for servers and computers, so it is not built for iOS: iOS
// apps use the sdk/mobile framework.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
)

func main() {
	var opts options
	dataDir := flag.String("data", "echobot-data", "directory for the bot's key and settings; keep it between runs")
	flag.StringVar(&opts.Server, "server", "", `server address: IP or DNS name with optional port (required)`)
	flag.StringVar(&opts.Name, "name", "EchoBot", "display name")
	flag.StringVar(&opts.Password, "password", "", "server password, if the server has one")
	flag.StringVar(&opts.Channel, "channel", "", "channel name or ID to enter; empty stays in the default channel")
	flag.StringVar(&opts.Prefix, "prefix", "echo: ", "text put before each answer")
	flag.Parse()
	if opts.Server == "" {
		flag.Usage()
		os.Exit(2)
	}

	// NullAudio: the bot neither hears nor speaks. A bot that relays voice
	// implements sdk.AudioDevice instead (48 kHz mono PCM, 20 ms frames).
	client, err := sdk.New(sdk.Config{DataDir: *dataDir, Audio: sdk.NullAudio{}})
	if err != nil {
		log.Fatal(err)
	}
	defer func() { _ = client.Close(context.Background()) }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, client, opts, log.Printf); err != nil && !errors.Is(err, context.Canceled) {
		log.Print(err)
		os.Exit(1)
	}
}

type options struct {
	Server, Name, Password string
	// Channel is a channel name or ID; empty keeps the server's default.
	Channel string
	// Prefix goes before each answer.
	Prefix string
}

// run connects and answers messages until ctx ends or the server refuses
// the connection. The client reconnects on its own after a lost session.
func run(ctx context.Context, client *sdk.Client, opts options, logf func(string, ...any)) error {
	if err := client.Connect(sdk.ConnectOptions{Name: opts.Name, Server: opts.Server, Password: opts.Password}); err != nil {
		return err
	}
	changes, unsubscribe := client.Subscribe(ctx)
	defer unsubscribe()
	b := &bot{client: client, opts: opts, logf: logf, channels: make(map[uint64]int64)}
	for {
		state := client.State()
		switch {
		case state.Status == sdk.StatusDisconnected && client.LastError() != "":
			return fmt.Errorf("connection ended: %s", client.LastError())
		case state.Status == sdk.StatusConnected && state.Fresh:
			b.update(ctx, state)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, ok := <-changes:
			if !ok {
				return ctx.Err()
			}
		}
	}
}

type bot struct {
	client *sdk.Client
	opts   options
	logf   func(string, ...any)

	// session is the server session the bot has handled entering the
	// channel for; a reconnect gets a new one.
	session uint64
	// chat is the chat revision handled last. State changes far more often
	// (someone speaks, someone joins); the bot reads chat only when it moved.
	chat    uint64
	channel uint64
	// channels holds the last message ID handled in each channel.
	channels map[uint64]int64
}

func (b *bot) update(ctx context.Context, state sdk.State) {
	if b.session != state.SessionID {
		b.session = state.SessionID
		if b.enter(ctx, state) {
			return // the next state change shows the new channel
		}
	}
	if state.ChatRevision == b.chat && state.ChannelID == b.channel {
		return
	}
	if err := b.channelMessages(ctx, state); err != nil {
		b.logf("channel chat: %v", err)
		return // the revision stays unhandled, so the next change retries
	}
	if err := b.directMessages(ctx, state); err != nil {
		b.logf("direct chat: %v", err)
		return
	}
	b.chat, b.channel = state.ChatRevision, state.ChannelID
}

// enter moves to opts.Channel and reports whether it asked the server to.
func (b *bot) enter(ctx context.Context, state sdk.State) bool {
	if b.opts.Channel == "" {
		return false
	}
	id := findChannel(state.Channels, b.opts.Channel)
	if id == 0 {
		b.logf("channel %q not found; staying in channel %d", b.opts.Channel, state.ChannelID)
		return false
	}
	if id == state.ChannelID {
		return false
	}
	if err := b.client.JoinChannel(ctx, id); err != nil {
		b.logf("enter channel %q: %v", b.opts.Channel, err)
		return false
	}
	return true
}

func findChannel(channels []sdk.Channel, nameOrID string) uint64 {
	if id, err := strconv.ParseUint(nameOrID, 10, 64); err == nil {
		for _, c := range channels {
			if c.ID == id {
				return id
			}
		}
	}
	for _, c := range channels {
		if strings.EqualFold(c.Name, nameOrID) {
			return c.ID
		}
	}
	return 0
}

// channelMessages answers what arrived in the bot's channel since the last
// call. In a channel seen for the first time it only notes the newest
// message: the history from before the bot came is not answered.
func (b *bot) channelMessages(ctx context.Context, state sdk.State) error {
	if state.ChannelID == 0 {
		return nil
	}
	target := chat.Target{Kind: chat.Channel, ID: int64(state.ChannelID)}
	last, seen := b.channels[state.ChannelID]
	if !seen {
		page, err := b.client.Chat().History(ctx, target, 0)
		if err != nil {
			return err
		}
		b.channels[state.ChannelID] = page.LatestID
		b.logf("answering in channel %d", state.ChannelID)
		return nil
	}
	last, err := b.answerAfter(ctx, state, target, last)
	b.channels[state.ChannelID] = last
	return err
}

// directMessages answers unread direct messages and marks them read. Only
// the first page of dialogs is read; a busy bot would page with
// chat.Request{Operation: chat.Dialogs, Cursor: page.Cursor}.
func (b *bot) directMessages(ctx context.Context, state sdk.State) error {
	page, err := b.client.Chat().Dialogs(ctx)
	if err != nil {
		return err
	}
	for _, dialog := range page.Dialogs {
		if dialog.Unread == 0 {
			continue
		}
		target := chat.Target{Kind: chat.Direct, ID: dialog.UserID}
		last, err := b.answerAfter(ctx, state, target, dialog.ReadID)
		if last > dialog.ReadID {
			if _, readErr := b.client.Chat().MarkRead(ctx, target, last); readErr != nil && err == nil {
				err = readErr
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// answerAfter answers the messages of target newer than ID after, page by
// page, and returns the newest message ID handled.
func (b *bot) answerAfter(ctx context.Context, state sdk.State, target chat.Target, after int64) (int64, error) {
	for {
		page, err := b.client.Chat().Do(ctx, chat.Request{Operation: chat.History, Target: target, Cursor: after, Forward: true})
		if err != nil {
			return after, err
		}
		for _, message := range page.Messages {
			// Its own answers and files without text get no answer.
			if message.SenderID != state.UserID && !message.Deleted && message.Text != "" {
				answer := b.opts.Prefix + message.Text
				if chat.ValidateText(answer) != nil {
					answer = message.Text // too long with the prefix
				}
				if _, err := b.client.Chat().Send(ctx, target, answer); err != nil {
					return after, err // this message is answered on the next try
				}
			}
			after = max(after, message.ID)
		}
		// An empty page ends the catch-up. HasMore is not enough: the server
		// sets it only when it had to shorten a page to fit one packet.
		if len(page.Messages) == 0 {
			return after, nil
		}
	}
}
