package sdk

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

type memoryStore struct{ seed []byte }

func (s *memoryStore) LoadSeed() ([]byte, error) { return s.seed, nil }
func (s *memoryStore) SaveSeed(seed []byte) error {
	s.seed = append([]byte(nil), seed...)
	return nil
}

func TestIdentityIsCreatedOnceAndKept(t *testing.T) {
	store := &memoryStore{}
	first, err := loadIdentity(store)
	if err != nil {
		t.Fatal(err)
	}
	second, err := loadIdentity(store)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Equal(second) {
		t.Fatal("a second load created a different key")
	}
	store.seed = []byte{1, 2, 3}
	if _, err := loadIdentity(store); err == nil {
		t.Fatal("a short seed was accepted")
	}
}

func TestFileIdentityStoreRoundTrip(t *testing.T) {
	store := FileIdentityStore{Path: filepath.Join(t.TempDir(), "nested", "client.seed")}
	if seed, err := store.LoadSeed(); err != nil || seed != nil {
		t.Fatalf("empty store = %v, %v", seed, err)
	}
	want := bytes.Repeat([]byte{7}, SeedSize)
	if err := store.SaveSeed(want); err != nil {
		t.Fatal(err)
	}
	// A second writer leaves the first seed in place.
	if err := store.SaveSeed(bytes.Repeat([]byte{9}, SeedSize)); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadSeed()
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("seed = %v, %v", got, err)
	}
}

func TestNewRequiresDataDirAndAudio(t *testing.T) {
	if _, err := New(Config{Audio: NullAudio{}}); err == nil {
		t.Fatal("missing DataDir accepted")
	}
	if _, err := New(Config{DataDir: t.TempDir()}); err == nil {
		t.Fatal("missing Audio accepted")
	}
}

func TestChatRequestValidation(t *testing.T) {
	id, err := NewChatClientID()
	if err != nil {
		t.Fatal(err)
	}
	valid := ChatRequest{Operation: ChatSend, Target: ChatTarget{Kind: ChatChannel, ID: 1}, ClientID: id, Text: "hi"}
	if _, err := chatRequestToWire(valid); err != nil {
		t.Fatal(err)
	}
	for name, request := range map[string]ChatRequest{
		"operation": {Operation: "shout", Target: valid.Target},
		"kind":      {Operation: ChatHistory, Target: ChatTarget{Kind: "group", ID: 1}},
		"client id": {Operation: ChatSend, Target: valid.Target, ClientID: "zz", Text: "hi"},
		"cursor":    {Operation: ChatHistory, Target: valid.Target, Cursor: -1},
	} {
		if _, err := chatRequestToWire(request); err == nil {
			t.Errorf("%s: invalid request accepted", name)
		}
	}
	if _, err := chatRequestToWire(ChatRequest{Operation: ChatDialogs}); err != nil {
		t.Fatalf("dialogs need no target: %v", err)
	}
}

func TestNullAudioPacesAndUnblocks(t *testing.T) {
	format := DefaultAudioFormat()
	if format.SampleRate != 48000 || format.Channels != 1 || format.SamplesPerFrame != 960 {
		t.Fatalf("format = %+v", format)
	}
	recorder, err := NullAudio{}.OpenRecorder(format)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]int16, format.SamplesPerFrame)
	samples[0] = 5
	start := time.Now()
	for range 3 {
		if n, err := recorder.Read(samples); err != nil || n != len(samples) {
			t.Fatalf("read = %d, %v", n, err)
		}
	}
	if elapsed := time.Since(start); elapsed < 50*time.Millisecond {
		t.Fatalf("three 20 ms frames took %s", elapsed)
	}
	if samples[0] != 0 {
		t.Fatal("recorder returned non-silent samples")
	}
	done := make(chan error, 1)
	go func() {
		recorder.(*nullRecorder).next = time.Now().Add(time.Hour)
		_, err := recorder.Read(samples)
		done <- err
	}()
	time.Sleep(10 * time.Millisecond)
	_ = recorder.Close()
	select {
	case err := <-done:
		if !errors.Is(err, errAudioClosed) {
			t.Fatalf("read after close = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Close did not unblock Read")
	}
}
