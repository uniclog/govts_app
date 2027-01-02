package friendchat

import (
	"strconv"

	"uniclog.io/sonoryx/sdk/chat"
)

type Request struct {
	AttachmentIDs []string `json:"attachmentIds,omitempty"`
	Context       string   `json:"context"`
	Operation     string   `json:"operation"`
	Kind          string   `json:"kind"`
	TargetID      string   `json:"targetId"`
	Cursor        string   `json:"cursor"`
	Forward       bool     `json:"forward"`
	ClientID      string   `json:"clientId"`
	Text          string   `json:"text"`
}

type Reaction struct {
	Emoji string `json:"emoji"`
	Count uint16 `json:"count"`
	Mine  bool   `json:"mine"`
}

type Message struct {
	Call          *CallCard  `json:"call,omitempty"`
	Reactions     []Reaction `json:"reactions,omitempty"`
	Deleted       bool       `json:"deleted"`
	Revision      string     `json:"revision"`
	AttachmentIDs []string   `json:"attachmentIds,omitempty"`
	ID            string     `json:"id"`
	SenderID      string     `json:"senderId"`
	RecipientID   string     `json:"recipientId"`
	ChannelID     string     `json:"channelId"`
	ClientID      string     `json:"clientId"`
	SenderName    string     `json:"senderName"`
	Text          string     `json:"text"`
	SentAtMS      int64      `json:"sentAtMs"`
	// Status is that of the user's own message to a friend: "waiting", "sent",
	// "delivered" or "failed".
	Status string `json:"status,omitempty"`
	// Unknown marks a message of a newer version.
	Unknown bool `json:"unknown,omitempty"`
}

type CallCard struct {
	State   string `json:"state"`
	Expires int64  `json:"expires"`
}

type Dialog struct {
	UserID      string `json:"userId"`
	DisplayName string `json:"displayName"`
	LatestID    string `json:"latestId"`
	ReadID      string `json:"readId"`
	Unread      uint32 `json:"unread"`
	// State ("friend", "request" or "blocked") and Last belong to friends.
	State string   `json:"state,omitempty"`
	Last  *Message `json:"last,omitempty"`
}

type Page struct {
	Unread   uint32    `json:"unread"`
	UserID   string    `json:"userId"`
	LatestID string    `json:"latestId"`
	ReadID   string    `json:"readId"`
	Cursor   string    `json:"cursor"`
	HasMore  bool      `json:"hasMore"`
	Messages []Message `json:"messages"`
	Dialogs  []Dialog  `json:"dialogs"`
	// PinnedIDs answers the "pins" operation with forward set: the latest pin first.
	PinnedIDs []string `json:"pinnedIds,omitempty"`
}

// Task is a transfer in the window. Target.ID is an account, a channel
// or a contact.
type Task struct {
	ID           string `json:"id"`
	Direction    string `json:"direction"`
	Target       Target `json:"target"`
	Name         string `json:"name"`
	Size         int64  `json:"size"`
	Offset       int64  `json:"offset"`
	AttachmentID string `json:"attachmentId"`
	State        string `json:"state"`
	Error        string `json:"error,omitempty"`
}

type Target struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func formatIDs(ids []int64) []string {
	if len(ids) == 0 {
		return nil
	}
	text := make([]string, len(ids))
	for i, id := range ids {
		text[i] = strconv.FormatInt(id, 10)
	}
	return text
}

// FromServer is a page of a voice space.
func FromServer(p chat.Page) Page {
	dto := Page{
		Unread: p.Unread, UserID: strconv.FormatInt(p.UserID, 10), LatestID: strconv.FormatInt(p.LatestID, 10),
		ReadID: strconv.FormatInt(p.ReadID, 10), Cursor: strconv.FormatInt(p.Cursor, 10), HasMore: p.HasMore,
		Messages: make([]Message, 0, len(p.Messages)), Dialogs: make([]Dialog, 0, len(p.Dialogs)),
		PinnedIDs: formatIDs(p.PinnedIDs),
	}
	for _, m := range p.Messages {
		message := Message{
			Deleted: m.Deleted, Revision: strconv.FormatInt(m.Revision, 10), AttachmentIDs: formatIDs(m.AttachmentIDs),
			ID: strconv.FormatInt(m.ID, 10), SenderID: strconv.FormatInt(m.SenderID, 10), RecipientID: strconv.FormatInt(m.RecipientID, 10),
			ChannelID: strconv.FormatInt(m.ChannelID, 10), ClientID: m.ClientID, SenderName: m.SenderName, Text: m.Text, SentAtMS: m.SentAtMS,
		}
		for _, reaction := range m.Reactions {
			message.Reactions = append(message.Reactions, Reaction(reaction))
		}
		dto.Messages = append(dto.Messages, message)
	}
	for _, d := range p.Dialogs {
		dto.Dialogs = append(dto.Dialogs, Dialog{UserID: strconv.FormatInt(d.UserID, 10), DisplayName: d.DisplayName, LatestID: strconv.FormatInt(d.LatestID, 10), ReadID: strconv.FormatInt(d.ReadID, 10), Unread: d.Unread})
	}
	return dto
}
