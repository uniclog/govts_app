package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
)

// Store keeps the client's seed outside the seed file, as in the keystore of
// a phone. LoadSeed returns nil and no error when there is none.
type Store interface {
	LoadSeed() ([]byte, error)
	SaveSeed(seed []byte) error
}

// LoadFrom returns the stored key, creating and saving a seed on first use.
func LoadFrom(store Store) (ed25519.PrivateKey, error) {
	seed, err := store.LoadSeed()
	if err != nil {
		return nil, err
	}
	if seed == nil {
		seed = make([]byte, ed25519.SeedSize)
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
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("Ed25519 seed must be %d bytes, got %d", ed25519.SeedSize, len(seed))
	}
	return ed25519.NewKeyFromSeed(seed), nil
}
