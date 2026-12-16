package sdk

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SeedSize is the size of the client's Ed25519 seed.
const SeedSize = ed25519.SeedSize

// IdentityStore keeps the client's 32-byte Ed25519 seed. The seed is the
// client's account on every server: losing it loses the account, sharing it
// lets someone else sign in as this client.
type IdentityStore interface {
	// LoadSeed returns the stored seed, or nil and no error when none exists.
	LoadSeed() ([]byte, error)
	// SaveSeed stores a newly created seed.
	SaveSeed(seed []byte) error
}

// FileIdentityStore keeps the seed in a file, base64 encoded, in the format
// the desktop client uses (client.seed).
type FileIdentityStore struct {
	Path string
}

func (s FileIdentityStore) LoadSeed() ([]byte, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, fmt.Errorf("invalid Ed25519 seed at %q", s.Path)
	}
	return seed, nil
}

func (s FileIdentityStore) SaveSeed(seed []byte) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(s.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		// Another process created it first; the caller reads that seed back.
		return nil
	}
	if err != nil {
		return err
	}
	_, err = file.WriteString(base64.StdEncoding.EncodeToString(seed) + "\n")
	return errors.Join(err, file.Close())
}

// loadIdentity returns the stored key, creating and saving a seed on first use.
func loadIdentity(store IdentityStore) (ed25519.PrivateKey, error) {
	seed, err := store.LoadSeed()
	if err != nil {
		return nil, err
	}
	if seed == nil {
		seed = make([]byte, SeedSize)
		if _, err := rand.Read(seed); err != nil {
			return nil, err
		}
		if err := store.SaveSeed(seed); err != nil {
			return nil, fmt.Errorf("save new seed: %w", err)
		}
		// Read back, so a store that raced with another writer or changed
		// the value is what the client uses.
		if seed, err = store.LoadSeed(); err != nil {
			return nil, err
		}
	}
	if len(seed) != SeedSize {
		return nil, fmt.Errorf("Ed25519 seed must be %d bytes, got %d", SeedSize, len(seed))
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
