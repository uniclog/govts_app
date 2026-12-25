package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"uniclog.io/sonoryx/apps/server/internal/filetransfer"
	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/sdk/network/friends"
)

func soon(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("too long: %s", what)
		}
	}
}

// friendServer runs a server with files and an account of a new person.
func friendServer(t *testing.T, relays ...network.Relay) (relay network.Relay, person string, config RunConfig, stop func()) {
	t.Helper()
	config = runConfig(t, true)
	config.Network.Discovery, config.Network.Mailbox, config.Network.AllowLocal, config.Network.Relays = true, true, true, relays
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config.Files = FileServerConfig{Port: free.Addr().(*net.TCPAddr).Port, Identity: filepath.Join(t.TempDir(), "files"), Storage: filetransfer.DefaultConfig(t.TempDir())}
	config.Files.Storage.MinFreeBytes = 0
	config.Files.Storage.UserBytesPerSecond, config.Files.Storage.ServerBytesPerSecond = 1<<30, 1<<30
	free.Close()
	person = t.TempDir()
	seed, err := identity.LoadOrCreate(filepath.Join(person, "client.seed"))
	if err != nil {
		t.Fatal(err)
	}
	store, err := persist.Open(config.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FindOrCreateAccount(t.Context(), [32]byte(seed.Public().(ed25519.PublicKey)), "person"); err != nil {
		t.Fatal(err)
	}
	store.Close()
	addr, stop := startServer(t, config)
	key, err := identity.LoadOrCreate(config.VoiceIdentityPath)
	if err != nil {
		t.Fatal(err)
	}
	return network.Relay{Addr: addr, ID: network.PublicID(key)}, person, config, stop
}

func TestRegister(t *testing.T) {
	relay, person, _, stop := friendServer(t)
	defer stop()
	open := func(dir string) *friends.Client {
		c, err := friends.Open(friends.Config{DataDir: dir, AllowLocal: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	register := func(c *friends.Client, relay network.Relay) error {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		return c.Register(ctx, relay.String())
	}
	known, stranger := open(person), open(t.TempDir())
	off := network.Relay{Addr: "127.0.0.1:1", ID: network.ID{1}}
	if err := register(known, off); !errors.Is(err, friends.ErrRegister) || err.Error() != "registration failed" {
		t.Errorf("a server that is off: %v", err)
	}
	if servers := known.State().Servers; len(servers) != 0 {
		t.Errorf("a server that is off was added: %+v", servers)
	}
	for range 2 { // once more must not see the old refusal as the new one
		if err := register(stranger, relay); !errors.Is(err, friends.ErrRegister) || err.Error() != "registration failed: no_account" {
			t.Errorf("without an account: %v", err)
		}
	}
	if servers := stranger.State().Servers; len(servers) != 0 {
		t.Errorf("a server without the account was added: %+v", servers)
	}
	if err := register(known, relay); err != nil {
		t.Fatal(err)
	}
	if state := known.State(); !state.Online || len(state.Servers) != 1 {
		t.Errorf("state %+v", state)
	}
	// A spare that fails does not touch what works.
	if err := register(known, off); !errors.Is(err, friends.ErrRegister) {
		t.Error(err)
	}
	if state := known.State(); !state.Online || len(state.Servers) != 1 {
		t.Errorf("after a spare that is off: %+v", state)
	}
}

// TestFileForAFriend sends files to a person who has no account on the
// server of the sender.
func TestFileForAFriend(t *testing.T) {
	r1, aliceDir, config, stop1 := friendServer(t)
	defer stop1()
	r2, bobDir, _, stop2 := friendServer(t, r1)
	defer stop2()
	open := func(dir string, server network.Relay) *friends.Client {
		c, err := friends.Open(friends.Config{DataDir: dir, AllowLocal: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.AddServer(server.String()); err != nil {
			t.Fatal(err)
		}
		soon(t, "online", func() bool { return c.State().Online })
		return c
	}
	alice, bob := open(aliceDir, r1), open(bobDir, r2)
	defer func() { alice.Close(); bob.Close() }()
	for _, pair := range [][2]*friends.Client{{alice, bob}, {bob, alice}} {
		if err := pair[0].AddContact(pair[1].Contact(), ""); err != nil {
			t.Fatal(err)
		}
	}
	data := make([]byte, 5<<20) // more than one chunk
	rand.Read(data)
	source := filepath.Join(t.TempDir(), "report.bin")
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 40, 30))); err != nil {
		t.Fatal(err)
	}
	first, err := alice.Upload(t.Context(), bob.Contact(), source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Send(bob.Contact(), "", first.ID); err != friends.ErrNotReady {
		t.Errorf("a file that is not uploaded was sent: %v", err)
	}
	stage, err := alice.BeginUpload()
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.WriteUpload(stage, 0, picture.Bytes()); err != nil {
		t.Fatal(err)
	}
	second, err := alice.FinishUpload(t.Context(), stage, bob.Contact(), "cat.png")
	if err != nil {
		t.Fatal(err)
	}
	state := func(c *friends.Client, id string) string {
		for _, transfer := range c.Transfers() {
			if transfer.ID == id {
				return transfer.State + transfer.Error
			}
		}
		return "none"
	}
	ready := func() bool { return state(alice, first.ID) == "ready" && state(alice, second.ID) == "ready" }
	soon(t, "the upload", ready)
	alice.Close() // a draft survives a restart
	alice = open(aliceDir, r1)
	soon(t, "the upload after a restart", ready)
	sent, err := alice.Send(bob.Contact(), "", first.ID, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	history := func(c *friends.Client, with string) friends.Message {
		all, err := c.History(with, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 {
			return friends.Message{}
		}
		return all[0]
	}
	soon(t, "the message", func() bool { return len(history(bob, alice.Contact()).Files) == 2 })
	got := history(bob, alice.Contact())
	if want := []friends.File{{Name: "report.bin", Size: int64(len(data))}, {Name: "cat.png", Size: int64(picture.Len())}}; !slices.Equal(got.Files, want) {
		t.Fatalf("files %+v", got.Files)
	}
	target := filepath.Join(t.TempDir(), "saved.bin")
	download, err := bob.Download(got.Number, 0, target)
	if err != nil {
		t.Fatal(err)
	}
	soon(t, "the download", func() bool { return state(bob, download.ID) == "done" })
	if saved, err := os.ReadFile(target); err != nil || !bytes.Equal(saved, data) {
		t.Errorf("the file differs: %v", err)
	}
	if left, _ := filepath.Glob(target + ".*"); len(left) != 0 {
		t.Errorf("files are left: %q", left)
	}
	for name, side := range map[string]struct {
		*friends.Client
		number int64
	}{"bob": {bob, got.Number}, "alice": {alice, sent.Number}} {
		if shown, kind, err := side.Image(t.Context(), side.number, 1); err != nil || kind != "image/png" || !bytes.Equal(shown, picture.Bytes()) {
			t.Errorf("%s does not see the picture: %q %v", name, kind, err)
		}
	}
	// The server has neither the contents nor the names, and cleaning keeps
	// the files although no message of its own has them.
	store, err := persist.Open(config.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.ExpireFiles(context.Background(), 0, 0); err != nil {
		t.Fatal(err)
	}
	files, err := store.FileAdminList(t.Context(), 0)
	if err != nil || len(files) != 2 {
		t.Fatalf("files %+v, %v", files, err)
	}
	for _, f := range files {
		if f.Deleted || f.Name != "encrypted" {
			t.Errorf("file %+v", f)
		}
		blob, err := os.ReadFile(filepath.Join(config.Files.Storage.Directory, "blobs", f.SHA256))
		if err != nil || bytes.Contains(blob, data[:64]) || bytes.Contains(blob, picture.Bytes()[:32]) {
			t.Errorf("the server can read a file: %v", err)
		}
	}
	// When the file is deleted, nobody gets it.
	for _, f := range files {
		if err := store.DeleteFile(t.Context(), "test", f.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := bob.Image(t.Context(), got.Number, 1); err == nil {
		t.Error("a deleted file is still given")
	}
	if _, err := bob.React(got.Number, "🔥", true); err != nil {
		t.Fatal(err)
	}
	soon(t, "the reaction", func() bool {
		return fmt.Sprint(history(alice, bob.Contact()).Reactions) == fmt.Sprint([]friends.Reaction{{Emoji: "🔥", Theirs: true}})
	})
}
