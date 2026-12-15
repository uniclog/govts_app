package chat

import (
	"testing"

	"uniclog.io/sonoryx/internal/domain"
)

func TestRequestValidation(t *testing.T) {
	id, err := NewClientID()
	if err != nil {
		t.Fatal(err)
	}
	valid := Request{Operation: Send, Target: Target{Kind: Channel, ID: 1}, ClientID: id, Text: "hi"}
	if _, err := requestToWire(valid); err != nil {
		t.Fatal(err)
	}
	for name, request := range map[string]Request{
		"operation": {Operation: "shout", Target: valid.Target},
		"kind":      {Operation: History, Target: Target{Kind: "group", ID: 1}},
		"client id": {Operation: Send, Target: valid.Target, ClientID: "zz", Text: "hi"},
		"cursor":    {Operation: History, Target: valid.Target, Cursor: -1},
	} {
		if _, err := requestToWire(request); err == nil {
			t.Errorf("%s: invalid request accepted", name)
		}
	}
	if _, err := requestToWire(Request{Operation: Dialogs}); err != nil {
		t.Fatalf("dialogs need no target: %v", err)
	}
}

// A reaction a newer server knows and this version does not is left out;
// the rest of the page still arrives.
func TestPageSkipsUnknownReactions(t *testing.T) {
	emoji, ok := domain.ChatReactionEmoji(1)
	if !ok {
		t.Fatal("reaction table is empty")
	}
	page := pageFromWire(domain.ChatPage{Messages: []domain.ChatMessage{{
		ID: 7, Text: "hi", Reactions: []domain.ChatReaction{{Code: 255, Count: 1}, {Code: 1, Count: 2, Mine: true}},
	}}})
	if len(page.Messages) != 1 || len(page.Messages[0].Reactions) != 1 || page.Messages[0].Reactions[0] != (Reaction{Emoji: emoji, Count: 2, Mine: true}) {
		t.Fatalf("page = %+v", page)
	}
}
