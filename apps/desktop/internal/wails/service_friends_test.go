package wailsui

import (
	"context"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/friendchat"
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

func TestClosedCallWindowCannotControlNewCall(t *testing.T) {
	s := friendsService(t)
	old := &callWindow{id: "old"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	current := &callWindow{id: "new", target: friendchat.CallTarget{Contact: "bob"}, started: true, cancelCue: cancel}
	s.callWindows.current = current
	s.closeCallWindow(old)
	s.EndFriendCall(old.id)
	s.FriendCallCue(old.id, "")
	if ctx.Err() != nil || s.FriendCallTarget(old.id).Contact != "" || s.FriendCallTarget(current.id).Contact != "bob" {
		t.Fatal("stale window affected the new call")
	}
	if s.StartFriendCall(old.id, "server") == nil || s.MuteFriendCall(old.id, true) == nil {
		t.Fatal("stale controls were accepted")
	}
	s.closeCallWindow(current)
	if ctx.Err() == nil || s.FriendCallTarget(current.id).Contact != "" {
		t.Fatal("closing the active window left the signal or target alive")
	}
}

func TestFriendsNewKeyRejectsStaleConfirmation(t *testing.T) {
	s := friendsService(t)
	previous := s.Friends().Contact
	next, err := s.FriendsNewKey(previous)
	if err != nil || !next.Available || next.Contact == previous {
		t.Fatalf("new key: %+v, %v", next, err)
	}
	if _, err := s.FriendsNewKey(previous); err != friendchat.ErrOtherIdentity {
		t.Fatalf("stale confirmation: %v", err)
	}
	if got := s.Friends().Contact; got != next.Contact {
		t.Fatal("stale confirmation replaced the new key")
	}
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
	if retry := do(ChatRequestDTO{Operation: "send", Text: "hi", ClientID: "c1"}).Messages[0]; retry.ID != first.ID {
		t.Error("duplicate after a lost response")
	}
	retry := ChatRequestDTO{Context: friendsContext, Operation: "send", Kind: "direct", TargetID: " " + strings.ToUpper(bob) + " ", Text: "hi", ClientID: "c1"}
	if page, err := s.Chat(retry); err != nil || len(page.Messages) != 1 || page.Messages[0].ID != first.ID {
		t.Errorf("retry with equivalent contact: %+v, %v", page, err)
	}
	retry.TargetID, retry.Text = bob, "different text"
	if _, err := s.Chat(retry); err == nil {
		t.Error("client ID reused for different text")
	}
	retry.Text, retry.AttachmentIDs = "hi", []string{"unknown"}
	if _, err := s.Chat(retry); err == nil {
		t.Error("client ID reused for different attachments")
	}
	other := friendsService(t).Friends().Contact
	if _, err := s.Chat(ChatRequestDTO{Context: friendsContext, Operation: "react", Kind: "direct", TargetID: other, Cursor: first.ID, Text: "🔥", Forward: true}); err == nil {
		t.Fatal("reacted in the wrong dialog")
	}
	if got := do(ChatRequestDTO{Operation: "history"}).Messages[0]; len(got.Reactions) != 0 || got.ClientID != "c1" {
		t.Fatalf("wrong history: %+v", got)
	}
	for range friendchat.PageSize + 10 {
		do(ChatRequestDTO{Operation: "send", Text: "more"})
	}
	latest := do(ChatRequestDTO{Operation: "history", Cursor: "0"})
	if len(latest.Messages) != friendchat.PageSize || !latest.HasMore || latest.Cursor != latest.Messages[0].ID {
		t.Errorf("%d messages, more %v, cursor %s", len(latest.Messages), latest.HasMore, latest.Cursor)
	}
	if older := do(ChatRequestDTO{Operation: "history", Cursor: latest.Cursor}); len(older.Messages) != 11 || older.HasMore || older.Messages[0].ID != first.ID {
		t.Errorf("%d older messages, more %v", len(older.Messages), older.HasMore)
	}
	if fresh := do(ChatRequestDTO{Operation: "history", Cursor: first.ID, Forward: true}); len(fresh.Messages) != friendchat.PageSize+10 || fresh.HasMore || fresh.Cursor != latest.LatestID {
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

func TestRestoreOfFriendsKeepsTheClientOnFailure(t *testing.T) {
	s, other := friendsService(t), friendsService(t)
	client, _ := other.friends.Client()
	config := friends.Config{DataDir: t.TempDir()}
	s.friends.Close()
	s.friends.Open(config)
	copied, err := client.Backup("long password")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.friends.Restore(copied, "long password", false); err == nil || !strings.Contains(err.Error(), "friends-other-identity") {
		t.Errorf("another key: %v", err)
	}
	if !s.Friends().Available {
		t.Error("the messages are closed")
	}
	if err := s.friends.Restore(copied, "long password", true); err != nil {
		t.Errorf("replace: %v", err)
	}
	OpenFriends(s, config, nil)
	if s.Friends().Contact != other.Friends().Contact {
		t.Error("the key was not restored")
	}
}
