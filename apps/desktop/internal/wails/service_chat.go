package wailsui

import (
	"context"
	"errors"
	"strconv"

	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/sdk/chat"
)

// The chat of the voice space and that with friends share these.
type (
	ChatRequestDTO  = friendchat.Request
	ChatReactionDTO = friendchat.Reaction
	ChatMessageDTO  = friendchat.Message
	ChatDialogDTO   = friendchat.Dialog
	ChatPageDTO     = friendchat.Page
)

// Chat runs one chat operation through the SDK. request.Context makes it
// fail once the server or account changed since the frontend rendered it.
func (s *Service) Chat(request ChatRequestDTO) (ChatPageDTO, error) {
	if request.Context == friendsContext {
		return s.friends.Do(request)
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
	return friendchat.FromServer(page), nil
}
