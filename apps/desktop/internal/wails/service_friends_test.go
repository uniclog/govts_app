package wailsui

import (
	"context"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/network/friends"
)

func friendsService(t *testing.T) *Service {
	t.Helper()
	client, err := sdk.New(sdk.Config{DataDir: t.TempDir(), Audio: sdk.NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(client)
	OpenFriends(s, friends.Config{DataDir: t.TempDir()}, nil)
	t.Cleanup(func() { CloseFriends(s); client.Close(context.Background()) })
	if view := s.Friends(); !view.Available {
		t.Fatal(view.Error)
	}
	return s
}

// TestFriendsUseTheChat checks the operations of the chat without a network:
// a message waits, and everything else works.
func TestFriendsUseTheChat(t *testing.T) {
	s := friendsService(t)
	bob := friendsService(t).Friends().Contact
	if err := s.FriendsContact("add", " "+bob+" ", "Bob"); err != nil {
		t.Fatal(err)
	}
	do := func(r ChatRequestDTO) ChatPageDTO {
		t.Helper()
		r.Context, r.Kind, r.TargetID = friendsContext, "direct", bob
		page, err := s.Chat(r)
		if err != nil {
			t.Fatalf("%s: %v", r.Operation, err)
		}
		return page
	}
	start := do(ChatRequestDTO{Operation: "changes", Forward: true}).Cursor
	first := do(ChatRequestDTO{Operation: "send", Text: "hi", ClientID: "c1"}).Messages[0]
	if first.ClientID != "c1" || first.Status != "waiting" || first.SenderID != s.Friends().Contact || first.RecipientID != bob {
		t.Errorf("sent %+v", first)
	}
	for range friendsPage + 10 {
		do(ChatRequestDTO{Operation: "send", Text: "more"})
	}
	latest := do(ChatRequestDTO{Operation: "history", Cursor: "0"})
	if len(latest.Messages) != friendsPage || !latest.HasMore || latest.Cursor != latest.Messages[0].ID {
		t.Errorf("%d messages, more %v, cursor %s", len(latest.Messages), latest.HasMore, latest.Cursor)
	}
	if older := do(ChatRequestDTO{Operation: "history", Cursor: latest.Cursor}); len(older.Messages) != 11 || older.HasMore || older.Messages[0].ID != first.ID {
		t.Errorf("%d older messages, more %v", len(older.Messages), older.HasMore)
	}
	if fresh := do(ChatRequestDTO{Operation: "history", Cursor: first.ID, Forward: true}); len(fresh.Messages) != friendsPage+10 || fresh.HasMore || fresh.Cursor != latest.LatestID {
		t.Errorf("%d new messages, cursor %s", len(fresh.Messages), fresh.Cursor)
	}
	if liked := do(ChatRequestDTO{Operation: "react", Cursor: first.ID, Text: "🔥", Forward: true}).Messages[0]; len(liked.Reactions) != 1 || !liked.Reactions[0].Mine {
		t.Errorf("reactions %+v", liked.Reactions)
	}
	changed := do(ChatRequestDTO{Operation: "changes", Cursor: start})
	for deadline := time.Now().Add(5 * time.Second); changed.Cursor == start && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		changed = do(ChatRequestDTO{Operation: "changes", Cursor: start}) // the event comes from another goroutine
	}
	if len(changed.Messages) != 1 || changed.Messages[0].ID != first.ID {
		t.Errorf("changed %+v", changed.Messages)
	}
	if gone := do(ChatRequestDTO{Operation: "delete", Cursor: first.ID}).Messages[0]; !gone.Deleted || gone.Text != "" {
		t.Errorf("deleted %+v", gone)
	}
	dialogs := do(ChatRequestDTO{Operation: "dialogs"}).Dialogs
	if len(dialogs) != 1 || dialogs[0].DisplayName != "Bob" || dialogs[0].State != "friend" || dialogs[0].Last.Text != "more" {
		t.Errorf("dialogs %+v", dialogs)
	}
	if _, err := s.Chat(ChatRequestDTO{Context: friendsContext, Operation: "delete", Kind: "direct", TargetID: "sono:other", Cursor: latest.LatestID}); err == nil {
		t.Error("a message of another person was deleted")
	}
}

func TestFriendFileID(t *testing.T) {
	for index := range friends.MaxFiles {
		if number, got, err := friendFile(friendFileID(7, index)); err != nil || number != 7 || got != index {
			t.Errorf("%d: %d %d %v", index, number, got, err)
		}
	}
}

func TestRestoreOfFriendsKeepsTheClientOnFailure(t *testing.T) {
	s, other := friendsService(t), friendsService(t)
	client, _ := other.friendsClient()
	copied, err := client.Backup("long password")
	if err != nil {
		t.Fatal(err)
	}
	if done, err := s.restoreFriends(copied, "long password", false); done || err == nil || !strings.Contains(err.Error(), "friends-other-identity") {
		t.Errorf("another key: %v %v", done, err)
	}
	if !s.Friends().Available {
		t.Error("the messages are closed")
	}
	if done, err := s.restoreFriends(copied, "long password", true); !done || err != nil {
		t.Errorf("replace: %v %v", done, err)
	}
	OpenFriends(s, s.friendsConfig, nil)
	if s.Friends().Contact != other.Friends().Contact {
		t.Error("the key was not restored")
	}
}
