package sonoryx

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/files"
	"uniclog.io/sonoryx/sdk/internal/sdktest"
	"uniclog.io/sonoryx/sdk/screen"
	"uniclog.io/sonoryx/sdk/servers"
)

func waitFor(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func decode[T any](t *testing.T, data string) T {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
	return value
}

func TestMobileFeatures(t *testing.T) {
	server := sdktest.Start(t)
	dir := t.TempDir()
	listener := &filesListener{files: make(chan []files.Task, 256)}
	client, err := NewClient(dir, &fakeDevice{}, nil, listener)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Preferences and previews work offline.
	if err := client.SetDisplayName("Phone"); err != nil {
		t.Fatal(err)
	}
	if err := client.SetAnnouncements(`{"join":true,"voice":"male","language":"en"}`); err != nil {
		t.Fatal(err)
	}
	prefs := decode[sdk.Preferences](t, client.Preferences())
	if prefs.DisplayName != "Phone" || prefs.Announcements.Language != "en" || prefs.Announcements.Leave {
		t.Fatalf("preferences = %s", client.Preferences())
	}
	if len(decode[[]string](t, SoundCues())) == 0 {
		t.Fatal("no sound cues")
	}
	if err := client.PreviewSounds(); err != nil {
		t.Fatal(err)
	}
	status := decode[servers.Status](t, must(QueryServer(server.Address)))
	if !status.Online {
		t.Fatalf("status = %+v", status)
	}

	// An empty name uses the saved one.
	if err := client.Connect("", server.Address, ""); err != nil {
		t.Fatal(err)
	}
	var state sdk.State
	waitFor(t, "not connected", func() bool {
		state = decode[sdk.State](t, client.State())
		return state.Status == sdk.StatusConnected && state.ChannelID != 0
	})
	waitFor(t, "server not in the history", func() bool {
		return len(decode[[]servers.Server](t, client.Servers())) == 1
	})
	if err := client.SetServerFavorite(server.Address, true); err != nil {
		t.Fatal(err)
	}

	// A file goes up from bytes and comes back down.
	content := []byte("phone file")
	stage := must(client.BeginUpload())
	if err := client.WriteUpload(stage, 0, content); err != nil {
		t.Fatal(err)
	}
	task := decode[files.Task](t, must(client.FinishUpload(stage, "channel", jsonID(state.ChannelID), "note.txt")))
	waitFor(t, "upload not ready", func() bool {
		for _, f := range decode[[]files.Task](t, client.Files()) {
			if f.ID == task.ID && f.State == "ready" {
				task = f
				return true
			}
		}
		return false
	})
	attachment := jsonID(uint64(task.AttachmentID))
	if _, err := client.SendChatWithFiles("channel", jsonID(state.ChannelID), "", `["`+attachment+`"]`); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "down.txt")
	download := decode[files.Task](t, must(client.DownloadFile(attachment, target)))
	waitFor(t, "download not done", func() bool {
		for _, f := range decode[[]files.Task](t, client.Files()) {
			if f.ID == download.ID && f.State == "done" {
				return true
			}
		}
		return false
	})
	listener.waitDone(t, download.ID)
	if got, err := os.ReadFile(target); err != nil || string(got) != string(content) {
		t.Fatalf("downloaded %q, %v", got, err)
	}

	// Screens: pin the media key, then the server answers capabilities.
	identity := must(client.MediaIdentity())
	if decode[screen.Identity](t, identity).Fingerprint != server.MediaFingerprint {
		t.Fatalf("identity = %s", identity)
	}
	if err := client.TrustMediaServer(identity); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ScreenCapabilities(); err != nil {
		t.Fatal(err)
	}

	// Administration is refused without the privilege.
	if _, err := client.AdminAccounts(""); err == nil {
		t.Fatal("accounts listed without the admin privilege")
	}
	if _, err := client.AdminSetPermission(jsonID(1), 0, true); err == nil {
		t.Fatal("permission 0 accepted")
	}
}

func must[T any](value T, err error) T {
	if err != nil {
		panic(err)
	}
	return value
}

// filesListener records OnFilesChanged; the other callbacks are dropped.
type filesListener struct {
	recordingListener
	files chan []files.Task
}

func (l *filesListener) OnFilesChanged(tasksJSON string) {
	var tasks []files.Task
	if json.Unmarshal([]byte(tasksJSON), &tasks) == nil {
		select {
		case l.files <- tasks:
		default:
		}
	}
}

func (l *filesListener) waitDone(t *testing.T, id string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case tasks := <-l.files:
			for _, task := range tasks {
				if task.ID == id && task.State == "done" {
					return
				}
			}
		case <-deadline:
			t.Fatal("OnFilesChanged never reported the finished download")
		}
	}
}
