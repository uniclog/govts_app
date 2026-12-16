// Package chat is the text chat of a Sonoryx client: channel and direct
// messages, history, reactions, pins and read marks. Get it from
// sdk.Client.Chat.
package chat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/sdk/internal/wire"
)

// Kind is the kind of conversation.
type Kind string

const (
	Channel Kind = wire.KindChannel
	Direct  Kind = wire.KindDirect
)

// Target names a conversation: a channel by ID, or a direct dialog by the
// other user's ID.
type Target struct {
	Kind Kind  `json:"kind"`
	ID   int64 `json:"id,string"`
}

// Operation is the action of a Request.
type Operation string

const (
	Send       Operation = "send"
	History    Operation = "history"
	Dialogs    Operation = "dialogs"
	Read       Operation = "read"
	Changes    Operation = "changes"
	Delete     Operation = "delete"
	DeleteFile Operation = "delete-file"
	// React: Cursor names the message, Text the emoji, Forward adds or
	// removes it.
	React Operation = "react"
	// Pin pins (Forward) or unpins the message named by Cursor.
	Pin Operation = "pin"
	// Pins returns the pinned message IDs (Forward) or a page of pinned
	// messages, starting Cursor pins into the list.
	Pins Operation = "pins"
)

var operations = map[Operation]protocol.ChatOperation{
	Send:       protocol.ChatSend,
	History:    protocol.ChatHistory,
	Dialogs:    protocol.ChatDialogs,
	Read:       protocol.ChatRead,
	Changes:    protocol.ChatChanges,
	Delete:     protocol.ChatDelete,
	DeleteFile: protocol.ChatDeleteFile,
	React:      protocol.ChatReact,
	Pin:        protocol.ChatPin,
	Pins:       protocol.ChatPins,
}

// Request is one chat operation. Each operation uses the fields the
// protocol defines for it; the server rejects others.
type Request struct {
	Operation Operation `json:"operation"`
	// Target is unused by Dialogs.
	Target  Target `json:"target"`
	Cursor  int64  `json:"cursor,string"`
	Forward bool   `json:"forward"`
	// ClientID is 32 hex digits that make a send idempotent across retries
	// and reconnects. Client.Send fills it in.
	ClientID      string  `json:"clientId,omitempty"`
	Text          string  `json:"text,omitempty"`
	AttachmentIDs []int64 `json:"attachmentIds,omitempty"`
	// Context, when set, makes the request fail if the server or account
	// changed since the caller read Client.Context; a cache keyed by context
	// then never mixes conversations of two servers. Empty uses the current
	// session.
	Context string `json:"context,omitempty"`
}

type Reaction struct {
	Emoji string `json:"emoji"`
	Count uint16 `json:"count"`
	Mine  bool   `json:"mine"`
}

type Message struct {
	ID            int64      `json:"id,string"`
	Revision      int64      `json:"revision,string"`
	ChannelID     int64      `json:"channelId,string"`
	SenderID      int64      `json:"senderId,string"`
	RecipientID   int64      `json:"recipientId,string"`
	ClientID      string     `json:"clientId"`
	SenderName    string     `json:"senderName"`
	Text          string     `json:"text"`
	SentAtMS      int64      `json:"sentAtMs"`
	Deleted       bool       `json:"deleted"`
	AttachmentIDs []int64    `json:"attachmentIds,omitempty"`
	Reactions     []Reaction `json:"reactions,omitempty"`
}

type Dialog struct {
	UserID      int64  `json:"userId,string"`
	DisplayName string `json:"displayName"`
	LatestID    int64  `json:"latestId,string"`
	ReadID      int64  `json:"readId,string"`
	Unread      uint32 `json:"unread"`
}

// Page is the reply to a chat request. Cursor is exclusive.
type Page struct {
	UserID    int64     `json:"userId,string"`
	Unread    uint32    `json:"unread"`
	LatestID  int64     `json:"latestId,string"`
	ReadID    int64     `json:"readId,string"`
	Cursor    int64     `json:"cursor,string"`
	HasMore   bool      `json:"hasMore"`
	Messages  []Message `json:"messages"`
	Dialogs   []Dialog  `json:"dialogs"`
	PinnedIDs []int64   `json:"pinnedIds,omitempty"`
}

// ValidateText checks a message text before sending it.
func ValidateText(text string) error { return domain.ValidateChatText(text) }

// NewClientID returns a random client message ID for Request.ClientID.
func NewClientID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

// Client sends chat requests over the connection of an sdk.Client.
type Client struct {
	core *clientcore.App
	// sent finishes the uploads a sent message carries.
	sent func(context string, attachmentIDs []int64)
}

// New is for package sdk.
func New(core *clientcore.App, sent func(context string, attachmentIDs []int64)) *Client {
	return &Client{core: core, sent: sent}
}

// Context identifies the server, its key, this client's key and account.
// It changes whenever chat history from before would belong elsewhere.
func (c *Client) Context() string { return c.core.AccountChatContext() }

// Do performs one chat operation.
func (c *Client) Do(ctx context.Context, request Request) (Page, error) {
	message, err := requestToWire(request)
	if err != nil {
		return Page{}, err
	}
	expected := request.Context
	if expected == "" {
		expected = c.Context()
	}
	page, err := c.core.ChatRequest(ctx, expected, message)
	if err != nil {
		return Page{}, err
	}
	if message.Operation == protocol.ChatSend && len(message.AttachmentIDs) > 0 && c.sent != nil {
		c.sent(expected, message.AttachmentIDs)
	}
	return pageFromWire(page), nil
}

// Send sends text, and optionally ready uploads, to target with a fresh
// client ID.
func (c *Client) Send(ctx context.Context, target Target, text string, attachmentIDs ...int64) (Page, error) {
	id, err := NewClientID()
	if err != nil {
		return Page{}, err
	}
	return c.Do(ctx, Request{Operation: Send, Target: target, ClientID: id, Text: text, AttachmentIDs: attachmentIDs})
}

// History returns the page of messages before cursor (0: the latest).
func (c *Client) History(ctx context.Context, target Target, cursor int64) (Page, error) {
	return c.Do(ctx, Request{Operation: History, Target: target, Cursor: cursor})
}

// Dialogs returns the direct dialogs of this account.
func (c *Client) Dialogs(ctx context.Context) (Page, error) {
	return c.Do(ctx, Request{Operation: Dialogs})
}

// MarkRead marks target read up to messageID.
func (c *Client) MarkRead(ctx context.Context, target Target, messageID int64) (Page, error) {
	return c.Do(ctx, Request{Operation: Read, Target: target, Cursor: messageID})
}

// MessageReceived plays the incoming message cue. The SDK does not decide
// which messages are new; the app's chat store does and calls this.
func (c *Client) MessageReceived() { c.core.MessageReceived() }

func requestToWire(request Request) (protocol.ChatRequest, error) {
	operation, ok := operations[request.Operation]
	if !ok {
		return protocol.ChatRequest{}, errors.New("unknown chat operation")
	}
	if request.Cursor < 0 {
		return protocol.ChatRequest{}, errors.New("chat cursor must not be negative")
	}
	message := protocol.ChatRequest{Operation: operation, Cursor: request.Cursor, Forward: request.Forward, Text: request.Text, AttachmentIDs: request.AttachmentIDs}
	if operation != protocol.ChatDialogs {
		target, err := wire.ChatTarget(string(request.Target.Kind), request.Target.ID)
		if err != nil {
			return protocol.ChatRequest{}, err
		}
		message.Target = target
	}
	if request.ClientID != "" {
		id, err := hex.DecodeString(request.ClientID)
		if err != nil || len(id) != len(message.ClientID) {
			return protocol.ChatRequest{}, errors.New("chat client ID must be 32 hex digits")
		}
		copy(message.ClientID[:], id)
	}
	return message, message.Validate()
}

// pageFromWire converts a reply. A reaction this version does not know is
// left out rather than failing the page.
func pageFromWire(page domain.ChatPage) Page {
	result := Page{
		UserID: page.UserID, Unread: page.Unread, LatestID: page.LatestID, ReadID: page.ReadID,
		Cursor: page.Cursor, HasMore: page.HasMore, PinnedIDs: page.Pinned,
		Messages: make([]Message, 0, len(page.Messages)),
		Dialogs:  make([]Dialog, 0, len(page.Dialogs)),
	}
	for _, m := range page.Messages {
		message := Message{
			ID: m.ID, Revision: m.Revision, ChannelID: m.ChannelID, SenderID: m.SenderID, RecipientID: m.RecipientID,
			ClientID: hex.EncodeToString(m.ClientID[:]), SenderName: m.SenderName, Text: m.Text, SentAtMS: m.SentAtMS,
			Deleted: m.Deleted, AttachmentIDs: m.AttachmentIDs,
		}
		for _, reaction := range m.Reactions {
			if emoji, ok := domain.ChatReactionEmoji(reaction.Code); ok {
				message.Reactions = append(message.Reactions, Reaction{Emoji: emoji, Count: reaction.Count, Mine: reaction.Mine})
			}
		}
		result.Messages = append(result.Messages, message)
	}
	for _, d := range page.Dialogs {
		result.Dialogs = append(result.Dialogs, Dialog{UserID: d.UserID, DisplayName: d.DisplayName, LatestID: d.LatestID, ReadID: d.ReadID, Unread: d.Unread})
	}
	return result
}
