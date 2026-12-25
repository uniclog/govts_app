package wailsui

import (
	"context"
	"errors"
	"strconv"

	"uniclog.io/sonoryx/sdk/chat"
)

type ChatRequestDTO struct {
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

type ChatReactionDTO struct {
	Emoji string `json:"emoji"`
	Count uint16 `json:"count"`
	Mine  bool   `json:"mine"`
}

type ChatMessageDTO struct {
	Reactions     []ChatReactionDTO `json:"reactions,omitempty"`
	Deleted       bool              `json:"deleted"`
	Revision      string            `json:"revision"`
	AttachmentIDs []string          `json:"attachmentIds,omitempty"`
	ID            string            `json:"id"`
	SenderID      string            `json:"senderId"`
	RecipientID   string            `json:"recipientId"`
	ChannelID     string            `json:"channelId"`
	ClientID      string            `json:"clientId"`
	SenderName    string            `json:"senderName"`
	Text          string            `json:"text"`
	SentAtMS      int64             `json:"sentAtMs"`
	// Status is that of the user's own message to a friend: "waiting", "sent",
	// "delivered" or "failed".
	Status string `json:"status,omitempty"`
	// Unknown marks a message of a newer version.
	Unknown bool `json:"unknown,omitempty"`
}

type ChatDialogDTO struct {
	UserID      string `json:"userId"`
	DisplayName string `json:"displayName"`
	LatestID    string `json:"latestId"`
	ReadID      string `json:"readId"`
	Unread      uint32 `json:"unread"`
	// State ("friend", "request" or "blocked") and Last belong to friends.
	State string          `json:"state,omitempty"`
	Last  *ChatMessageDTO `json:"last,omitempty"`
}

type ChatPageDTO struct {
	Unread   uint32           `json:"unread"`
	UserID   string           `json:"userId"`
	LatestID string           `json:"latestId"`
	ReadID   string           `json:"readId"`
	Cursor   string           `json:"cursor"`
	HasMore  bool             `json:"hasMore"`
	Messages []ChatMessageDTO `json:"messages"`
	Dialogs  []ChatDialogDTO  `json:"dialogs"`
	// PinnedIDs answers the "pins" operation with forward set: the latest pin first.
	PinnedIDs []string `json:"pinnedIds,omitempty"`
}

// Chat runs one chat operation through the SDK. request.Context makes it
// fail once the server or account changed since the frontend rendered it.
func (s *Service) Chat(request ChatRequestDTO) (ChatPageDTO, error) {
	if request.Context == friendsContext {
		return s.friendsChat(request)
	}
	r := chat.Request{Operation: chat.Operation(request.Operation), Forward: request.Forward, ClientID: request.ClientID, Text: request.Text, Context: request.Context}
	if r.Context == "" {
		return ChatPageDTO{}, errors.New("missing chat context")
	}
	for _, value := range request.AttachmentIDs {
		id, err := attachmentID(value)
		if err != nil {
			return ChatPageDTO{}, err
		}
		r.AttachmentIDs = append(r.AttachmentIDs, id)
	}
	if r.Operation != chat.Dialogs {
		target, err := fileTarget(request.Kind, request.TargetID)
		if err != nil {
			return ChatPageDTO{}, errors.New("invalid chat target")
		}
		r.Target = target
	}
	if request.Cursor != "" {
		cursor, err := strconv.ParseInt(request.Cursor, 10, 64)
		if err != nil || cursor < 0 {
			return ChatPageDTO{}, errors.New("invalid chat cursor")
		}
		r.Cursor = cursor
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	page, err := s.sdk.Chat().Do(ctx, r)
	if err != nil {
		return ChatPageDTO{}, err
	}
	return chatPageDTO(page), nil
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

func chatPageDTO(p chat.Page) ChatPageDTO {
	dto := ChatPageDTO{
		Unread: p.Unread, UserID: strconv.FormatInt(p.UserID, 10), LatestID: strconv.FormatInt(p.LatestID, 10),
		ReadID: strconv.FormatInt(p.ReadID, 10), Cursor: strconv.FormatInt(p.Cursor, 10), HasMore: p.HasMore,
		Messages: make([]ChatMessageDTO, 0, len(p.Messages)), Dialogs: make([]ChatDialogDTO, 0, len(p.Dialogs)),
		PinnedIDs: formatIDs(p.PinnedIDs),
	}
	for _, m := range p.Messages {
		message := ChatMessageDTO{
			Deleted: m.Deleted, Revision: strconv.FormatInt(m.Revision, 10), AttachmentIDs: formatIDs(m.AttachmentIDs),
			ID: strconv.FormatInt(m.ID, 10), SenderID: strconv.FormatInt(m.SenderID, 10), RecipientID: strconv.FormatInt(m.RecipientID, 10),
			ChannelID: strconv.FormatInt(m.ChannelID, 10), ClientID: m.ClientID, SenderName: m.SenderName, Text: m.Text, SentAtMS: m.SentAtMS,
		}
		for _, reaction := range m.Reactions {
			message.Reactions = append(message.Reactions, ChatReactionDTO(reaction))
		}
		dto.Messages = append(dto.Messages, message)
	}
	for _, d := range p.Dialogs {
		dto.Dialogs = append(dto.Dialogs, ChatDialogDTO{UserID: strconv.FormatInt(d.UserID, 10), DisplayName: d.DisplayName, LatestID: strconv.FormatInt(d.LatestID, 10), ReadID: strconv.FormatInt(d.ReadID, 10), Unread: d.Unread})
	}
	return dto
}
