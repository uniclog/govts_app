package sdk

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/protocol"
)

// ChatKind is the kind of conversation.
type ChatKind string

const (
	ChatChannel ChatKind = "channel"
	ChatDirect  ChatKind = "direct"
)

// ChatTarget names a conversation: a channel by ID, or a direct dialog by the
// other user's ID.
type ChatTarget struct {
	Kind ChatKind `json:"kind"`
	ID   int64    `json:"id,string"`
}

// ChatOperation is the action of a ChatRequest.
type ChatOperation string

const (
	ChatSend       ChatOperation = "send"
	ChatHistory    ChatOperation = "history"
	ChatDialogs    ChatOperation = "dialogs"
	ChatRead       ChatOperation = "read"
	ChatChanges    ChatOperation = "changes"
	ChatDelete     ChatOperation = "delete"
	ChatDeleteFile ChatOperation = "delete-file"
	// ChatReact: Cursor names the message, Text the emoji, Forward adds or
	// removes it.
	ChatReact ChatOperation = "react"
	// ChatPin pins (Forward) or unpins the message named by Cursor.
	ChatPin ChatOperation = "pin"
	// ChatPins returns the pinned message IDs (Forward) or a page of pinned
	// messages, starting Cursor pins into the list.
	ChatPins ChatOperation = "pins"
)

var chatOperations = map[ChatOperation]protocol.ChatOperation{
	ChatSend:       protocol.ChatSend,
	ChatHistory:    protocol.ChatHistory,
	ChatDialogs:    protocol.ChatDialogs,
	ChatRead:       protocol.ChatRead,
	ChatChanges:    protocol.ChatChanges,
	ChatDelete:     protocol.ChatDelete,
	ChatDeleteFile: protocol.ChatDeleteFile,
	ChatReact:      protocol.ChatReact,
	ChatPin:        protocol.ChatPin,
	ChatPins:       protocol.ChatPins,
}

// ChatRequest is one chat operation. Each operation uses the fields the
// protocol defines for it; the server rejects others.
type ChatRequest struct {
	Operation ChatOperation `json:"operation"`
	// Target is unused by ChatDialogs.
	Target  ChatTarget `json:"target"`
	Cursor  int64      `json:"cursor,string"`
	Forward bool       `json:"forward"`
	// ClientID is 32 hex digits that make a send idempotent across retries
	// and reconnects. SendChat fills it in.
	ClientID      string  `json:"clientId,omitempty"`
	Text          string  `json:"text,omitempty"`
	AttachmentIDs []int64 `json:"attachmentIds,omitempty"`
	// Context, when set, makes the request fail if the server or account
	// changed since the caller read ChatContext; a cache keyed by context
	// then never mixes conversations of two servers. Empty uses the current
	// session.
	Context string `json:"context,omitempty"`
}

type ChatReaction struct {
	Emoji string `json:"emoji"`
	Count uint16 `json:"count"`
	Mine  bool   `json:"mine"`
}

type ChatMessage struct {
	ID            int64          `json:"id,string"`
	Revision      int64          `json:"revision,string"`
	ChannelID     int64          `json:"channelId,string"`
	SenderID      int64          `json:"senderId,string"`
	RecipientID   int64          `json:"recipientId,string"`
	ClientID      string         `json:"clientId"`
	SenderName    string         `json:"senderName"`
	Text          string         `json:"text"`
	SentAtMS      int64          `json:"sentAtMs"`
	Deleted       bool           `json:"deleted"`
	AttachmentIDs []int64        `json:"attachmentIds,omitempty"`
	Reactions     []ChatReaction `json:"reactions,omitempty"`
}

type ChatDialog struct {
	UserID      int64  `json:"userId,string"`
	DisplayName string `json:"displayName"`
	LatestID    int64  `json:"latestId,string"`
	ReadID      int64  `json:"readId,string"`
	Unread      uint32 `json:"unread"`
}

// ChatPage is the reply to a chat request. Cursor is exclusive.
type ChatPage struct {
	UserID    int64         `json:"userId,string"`
	Unread    uint32        `json:"unread"`
	LatestID  int64         `json:"latestId,string"`
	ReadID    int64         `json:"readId,string"`
	Cursor    int64         `json:"cursor,string"`
	HasMore   bool          `json:"hasMore"`
	Messages  []ChatMessage `json:"messages"`
	Dialogs   []ChatDialog  `json:"dialogs"`
	PinnedIDs []int64       `json:"pinnedIds,omitempty"`
}

// ValidateChatText checks a message text before sending it.
func ValidateChatText(text string) error { return domain.ValidateChatText(text) }

// ChatContext identifies the server, its key, this client's key and account.
// It changes whenever chat history from before would belong elsewhere.
func (c *Client) ChatContext() string {
	return c.core.ChatContext() + "|" + strconv.FormatInt(c.core.Snapshot().UserID, 10)
}

// Chat performs one chat operation.
func (c *Client) Chat(ctx context.Context, request ChatRequest) (ChatPage, error) {
	wire, err := chatRequestToWire(request)
	if err != nil {
		return ChatPage{}, err
	}
	expected := request.Context
	if expected == "" {
		expected = c.ChatContext()
	}
	page, err := c.core.ChatRequest(ctx, expected, wire)
	if err != nil {
		return ChatPage{}, err
	}
	if wire.Operation == protocol.ChatSend {
		c.markAttached(wire.AttachmentIDs)
	}
	return chatPageFromWire(page)
}

// SendChat sends text to target with a fresh client ID.
func (c *Client) SendChat(ctx context.Context, target ChatTarget, text string, attachmentIDs ...int64) (ChatPage, error) {
	id, err := NewChatClientID()
	if err != nil {
		return ChatPage{}, err
	}
	return c.Chat(ctx, ChatRequest{Operation: ChatSend, Target: target, ClientID: id, Text: text, AttachmentIDs: attachmentIDs})
}

// ChatHistory returns the page of messages before cursor (0: the latest).
func (c *Client) ChatHistory(ctx context.Context, target ChatTarget, cursor int64) (ChatPage, error) {
	return c.Chat(ctx, ChatRequest{Operation: ChatHistory, Target: target, Cursor: cursor})
}

// ChatDialogList returns the direct dialogs of this account.
func (c *Client) ChatDialogList(ctx context.Context) (ChatPage, error) {
	return c.Chat(ctx, ChatRequest{Operation: ChatDialogs})
}

// MarkChatRead marks target read up to messageID.
func (c *Client) MarkChatRead(ctx context.Context, target ChatTarget, messageID int64) (ChatPage, error) {
	return c.Chat(ctx, ChatRequest{Operation: ChatRead, Target: target, Cursor: messageID})
}

// MessageReceived plays the incoming message cue. The SDK does not decide
// which messages are new; the client's chat store does and calls this.
func (c *Client) MessageReceived() { c.core.MessageReceived() }

// NewChatClientID returns a random client message ID for ChatRequest.ClientID.
func NewChatClientID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func chatRequestToWire(request ChatRequest) (protocol.ChatRequest, error) {
	operation, ok := chatOperations[request.Operation]
	if !ok {
		return protocol.ChatRequest{}, errors.New("unknown chat operation")
	}
	wire := protocol.ChatRequest{Operation: operation, Cursor: request.Cursor, Forward: request.Forward, Text: request.Text, AttachmentIDs: request.AttachmentIDs}
	if request.Cursor < 0 {
		return protocol.ChatRequest{}, errors.New("chat cursor must not be negative")
	}
	if operation != protocol.ChatDialogs {
		switch request.Target.Kind {
		case ChatChannel:
			wire.Target.Kind = domain.ChatChannel
		case ChatDirect:
			wire.Target.Kind = domain.ChatDirect
		default:
			return protocol.ChatRequest{}, errors.New("unknown chat kind")
		}
		wire.Target.ID = request.Target.ID
	}
	if request.ClientID != "" {
		id, err := hex.DecodeString(request.ClientID)
		if err != nil || len(id) != len(wire.ClientID) {
			return protocol.ChatRequest{}, errors.New("chat client ID must be 32 hex digits")
		}
		copy(wire.ClientID[:], id)
	}
	return wire, wire.Validate()
}

func chatPageFromWire(page domain.ChatPage) (ChatPage, error) {
	result := ChatPage{
		UserID: page.UserID, Unread: page.Unread, LatestID: page.LatestID, ReadID: page.ReadID,
		Cursor: page.Cursor, HasMore: page.HasMore, PinnedIDs: page.Pinned,
		Messages: make([]ChatMessage, 0, len(page.Messages)),
		Dialogs:  make([]ChatDialog, 0, len(page.Dialogs)),
	}
	for _, m := range page.Messages {
		message := ChatMessage{
			ID: m.ID, Revision: m.Revision, ChannelID: m.ChannelID, SenderID: m.SenderID, RecipientID: m.RecipientID,
			ClientID: hex.EncodeToString(m.ClientID[:]), SenderName: m.SenderName, Text: m.Text, SentAtMS: m.SentAtMS,
			Deleted: m.Deleted, AttachmentIDs: m.AttachmentIDs,
		}
		for _, reaction := range m.Reactions {
			emoji, ok := domain.ChatReactionEmoji(reaction.Code)
			if !ok {
				return ChatPage{}, errors.New("unknown chat reaction")
			}
			message.Reactions = append(message.Reactions, ChatReaction{Emoji: emoji, Count: reaction.Count, Mine: reaction.Mine})
		}
		result.Messages = append(result.Messages, message)
	}
	for _, d := range page.Dialogs {
		result.Dialogs = append(result.Dialogs, ChatDialog{UserID: d.UserID, DisplayName: d.DisplayName, LatestID: d.LatestID, ReadID: d.ReadID, Unread: d.Unread})
	}
	return result, nil
}
