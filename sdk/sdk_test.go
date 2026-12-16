package sdk

import (
	"bytes"
	"path/filepath"
	"testing"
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
