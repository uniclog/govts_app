package sdk

import (
	"context"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk/internal/sdktest"
)

func TestAdministration(t *testing.T) {
	server := sdktest.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	owner, guest := newTestClient(t), newTestClient(t)
	if err := guest.Connect(ConnectOptions{Name: "Guest", Server: server.Address}); err != nil {
		t.Fatal(err)
	}
	guestID := waitState(ctx, t, guest, connected).UserID
	if _, err := guest.AdminAccounts(ctx, 0); err == nil {
		t.Fatal("a guest listed accounts")
	}

	if err := owner.Connect(ConnectOptions{Name: "Owner", Server: server.Address}); err != nil {
		t.Fatal(err)
	}
	ownerID := waitState(ctx, t, owner, connected).UserID
	if err := server.Store.SetOwner(ctx, ownerID); err != nil {
		t.Fatal(err)
	}
	// Privileges arrive with the session: reconnect as owner.
	if err := owner.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := owner.Connect(ConnectOptions{Name: "Owner", Server: server.Address}); err != nil {
		t.Fatal(err)
	}
	waitState(ctx, t, owner, func(s State) bool { return connected(s) && s.Permissions&PermissionOwner != 0 })

	page, err := owner.AdminAccounts(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Accounts) != 2 || page.Next != 0 {
		t.Fatalf("accounts = %+v", page)
	}
	account, err := owner.AdminSetPermission(ctx, uint64(guestID), PermissionKick, true)
	if err != nil || account.Permissions&PermissionKick == 0 || !account.Online {
		t.Fatalf("set permission = %+v, %v", account, err)
	}
	if _, err := owner.AdminSetPermission(ctx, uint64(guestID), PermissionOwner, true); err == nil {
		t.Fatal("owner granted as a permission")
	}
	if account, err = owner.AdminSetJoinLevel(ctx, uint64(guestID), 5); err != nil || account.JoinLevel != 5 {
		t.Fatalf("join level = %+v, %v", account, err)
	}

	channel, err := owner.AdminCreateChannel(ctx, AdminChannel{Name: "Music", Bitrate: 96000, Application: ChannelMusic, MinJoinLevel: 10})
	if err != nil {
		t.Fatal(err)
	}
	waitState(ctx, t, guest, func(s State) bool {
		for _, c := range s.Channels {
			if c.ID == channel && c.Name == "Music" {
				return true
			}
		}
		return false
	})
	if err := guest.JoinChannel(ctx, channel); err == nil {
		t.Fatal("guest joined a channel above their level")
	}
	if err := owner.AdminSetChannelJoinLevel(ctx, channel, 0); err != nil {
		t.Fatal(err)
	}
	if err := owner.AdminUpdateChannel(ctx, channel, AdminChannel{Name: "Lounge", Application: ChannelVoice}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.AdminCreateChannel(ctx, AdminChannel{Name: " "}); err == nil {
		t.Fatal("channel without a name accepted")
	}

	if protected, err := owner.AdminServerPassword(ctx); err != nil || protected {
		t.Fatalf("password before = %t, %v", protected, err)
	}
	if err := owner.AdminSetServerPassword(ctx, "secret-pass"); err != nil {
		t.Fatal(err)
	}
	if protected, err := owner.AdminServerPassword(ctx); err != nil || !protected {
		t.Fatalf("password after = %t, %v", protected, err)
	}
	if err := owner.AdminSetServerPassword(ctx, ""); err != nil {
		t.Fatal(err)
	}

	if account, err = owner.AdminSetBan(ctx, uint64(guestID), true, "spam"); err != nil || !account.Banned || account.BanReason != "spam" {
		t.Fatalf("ban = %+v, %v", account, err)
	}
	if err := owner.AdminDeleteChannel(ctx, channel); err != nil {
		t.Fatal(err)
	}
	audit, err := owner.AdminAudit(ctx, 0)
	if err != nil || len(audit.Entries) == 0 {
		t.Fatalf("audit = %+v, %v", audit, err)
	}
	if _, err := owner.FileRights(ctx, uint64(guestID)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.FileAdmin(ctx, 0, nil); err != nil {
		t.Fatal(err)
	}
}
