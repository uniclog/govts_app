package sdk

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"uniclog.io/sonoryx/sdk/internal/sdktest"
)

// waitFile polls the queue until the task reaches state.
func waitFile(ctx context.Context, t *testing.T, client *Client, id, state string) FileTask {
	t.Helper()
	for {
		for _, task := range client.Files() {
			if task.ID == id {
				if task.State == state {
					return task
				}
				if task.State == "error" || task.State == "cancelled" {
					t.Fatalf("transfer ended in %s: %s", task.State, task.Error)
				}
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("transfer %s did not reach %s: %+v", id, state, client.Files())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func TestFileUploadAttachAndDownload(t *testing.T) {
	server := sdktest.StartServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	alice, bob := newTestClient(t), newTestClient(t)
	for name, client := range map[string]*Client{"Alice": alice, "Bob": bob} {
		if err := client.Connect(ConnectOptions{Name: name, Server: server}); err != nil {
			t.Fatal(err)
		}
	}
	state := waitState(ctx, t, alice, connected)
	waitState(ctx, t, bob, connected)
	channel := ChatTarget{Kind: ChatChannel, ID: int64(state.ChannelID)}

	limits, err := alice.FileLimits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := limits["maxFileBytes"]; !ok {
		t.Fatalf("limits = %v", limits)
	}

	// Stream the file in two writes, as an app reading a content URI would.
	content := bytes.Repeat([]byte("sonoryx sdk file "), 4096)
	stage, err := alice.BeginUpload(ctx)
	if err != nil {
		t.Fatal(err)
	}
	half := len(content) / 2
	if err := alice.WriteUpload(stage, 0, content[:half]); err != nil {
		t.Fatal(err)
	}
	if err := alice.WriteUpload(stage, int64(half), content[half:]); err != nil {
		t.Fatal(err)
	}
	task, err := alice.FinishUpload(stage, channel, "../notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if task.Name != "notes.txt" || task.Direction != "upload" || task.Target != channel {
		t.Fatalf("queued task = %+v", task)
	}
	task = waitFile(ctx, t, alice, task.ID, "ready")
	if task.AttachmentID <= 0 {
		t.Fatalf("ready task has no attachment: %+v", task)
	}
	if _, err := alice.SendChat(ctx, channel, "see the file", task.AttachmentID); err != nil {
		t.Fatal(err)
	}
	waitFile(ctx, t, alice, task.ID, "done")

	page, err := bob.ChatHistory(ctx, channel, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || len(page.Messages[0].AttachmentIDs) != 1 {
		t.Fatalf("history = %+v", page.Messages)
	}
	attachment := page.Messages[0].AttachmentIDs[0]
	meta, err := bob.FileMetadata(ctx, attachment)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta) != 1 || meta[0].Name != "notes.txt" || meta[0].Size != int64(len(content)) || meta[0].Target != channel {
		t.Fatalf("metadata = %+v", meta)
	}

	path := filepath.Join(t.TempDir(), "downloaded.txt")
	download, err := bob.DownloadFile(ctx, attachment, path)
	if err != nil {
		t.Fatal(err)
	}
	waitFile(ctx, t, bob, download.ID, "done")
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("downloaded file differs from the upload")
	}
	if err := bob.ControlFile(download.ID, FileRemove); err != nil {
		t.Fatal(err)
	}
	if err := bob.ControlFile(download.ID, "explode"); err == nil {
		t.Fatal("unknown action accepted")
	}
}
