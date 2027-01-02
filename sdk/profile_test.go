package sdk

import (
	"uniclog.io/sonoryx/sdk/voice"

	"context"
	"net"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk/internal/sdktest"
	"uniclog.io/sonoryx/sdk/sound"
)

func TestPreferencesSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	client, err := New(Config{DataDir: dir, Audio: NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	if !client.Preferences().RememberVolumes {
		t.Fatal("participant volumes are not remembered by default")
	}
	if err := client.SetDisplayName("  Denis "); err != nil {
		t.Fatal(err)
	}
	if err := client.Voice().SetVADMode(voice.VADModeLevel); err != nil {
		t.Fatal(err)
	}
	if err := client.Voice().SetMicrophoneGain(1.5); err != nil {
		t.Fatal(err)
	}
	if err := client.SetLocale("en"); err != nil {
		t.Fatal(err)
	}
	if err := client.Sound().SetAnnouncements(sound.Announcements{Join: true, Voice: "male", Language: "ky"}); err != nil {
		t.Fatal(err)
	}
	if err := client.Voice().SetMicrophoneGain(5); err == nil {
		t.Fatal("gain above the limit accepted")
	}
	if err := client.SetLocale("EN!"); err == nil {
		t.Fatal("invalid locale accepted")
	}
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	reopened, err := New(Config{DataDir: dir, Audio: NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close(context.Background())
	got := reopened.Preferences()
	if got.DisplayName != "Denis" || got.VADMode != voice.VADModeLevel || got.MicrophoneGain != 1.5 || got.Locale != "en" {
		t.Fatalf("preferences after restart = %+v", got)
	}
	if !got.Announcements.Join || got.Announcements.Leave || got.Announcements.Voice != "male" || got.Announcements.Language != "ky" {
		t.Fatalf("announcements after restart = %+v", got.Announcements)
	}
}

func TestServerHistoryAndRememberedVolumes(t *testing.T) {
	server := sdktest.StartServer(t)
	_, port, err := net.SplitHostPort(server)
	if err != nil {
		t.Fatal(err)
	}
	server = net.JoinHostPort("localhost", port)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	alice, err := New(Config{DataDir: dir, Audio: NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	bob := newTestClient(t)
	if _, err := alice.Servers().NetworkAddress(server); err == nil {
		t.Error("the network address of an unknown server")
	}
	if err := alice.SetDisplayName("Alice"); err != nil {
		t.Fatal(err)
	}
	// An empty name uses the saved one.
	if err := alice.Connect(ConnectOptions{Server: server}); err != nil {
		t.Fatal(err)
	}
	if err := bob.Connect(ConnectOptions{Name: "Bob", Server: server}); err != nil {
		t.Fatal(err)
	}
	state := waitState(ctx, t, alice, func(s State) bool { return connected(s) && len(s.Participants) == 2 })
	var bobSession uint64
	for _, p := range state.Participants {
		if p.Name == "Bob" {
			bobSession = p.SessionID
		}
		if p.Self && p.Name != "Alice" {
			t.Fatalf("saved display name not used: %q", p.Name)
		}
	}
	if err := alice.Voice().SetParticipantVolume(bobSession, 0.25); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for len(alice.Servers().List()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	servers := alice.Servers().List()
	if len(servers) != 1 || servers[0].Address != server || !servers[0].Current || servers[0].Version == "" {
		t.Fatalf("history = %+v", servers)
	}
	if err := alice.Servers().SetAlias(server, "Home"); err != nil {
		t.Fatal(err)
	}
	if err := alice.Servers().SetFavorite(server, true); err != nil {
		t.Fatal(err)
	}
	if err := alice.Servers().SetAlias("198.51.100.1", "x"); err == nil {
		t.Fatal("alias for an unknown server accepted")
	}
	if err := alice.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	// A new process on the same data reconnects and gets Bob's volume back.
	alice, err = New(Config{DataDir: dir, Audio: NullAudio{}})
	if err != nil {
		t.Fatal(err)
	}
	defer alice.Close(context.Background())
	if got := alice.Servers().List(); len(got) != 1 || got[0].Alias != "Home" || !got[0].Favorite || got[0].Current {
		t.Fatalf("history after restart = %+v", got)
	}
	// The network address is known without a connection.
	if relay, err := alice.Servers().NetworkAddress(server); err != nil || !strings.HasPrefix(relay, "sono-relay:127.0.0.1:") {
		t.Errorf("network address %q, %v", relay, err)
	}
	if err := alice.Connect(ConnectOptions{Server: server}); err != nil {
		t.Fatal(err)
	}
	waitState(ctx, t, alice, func(s State) bool {
		for _, p := range s.Participants {
			if p.Name == "Bob" {
				return p.Volume == 0.25
			}
		}
		return false
	})
	if err := alice.Servers().Delete(server); err != nil {
		t.Fatal(err)
	}
	if len(alice.Servers().List()) != 0 {
		t.Fatal("deleted server still listed")
	}
}
