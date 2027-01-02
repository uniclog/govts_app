package friends

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"uniclog.io/sonoryx/internal/network/client"
)

// NewKey starts a separate local identity. The caller must close the Friends
// client and disconnect voice first. Keep the previous seed, database and file
// queue together so an old transfer cannot resume under the new account.
func NewKey(config Config) error {
	if config.DataDir == "" || config.Identity != nil {
		return errors.New("friends: a local seed file is required")
	}
	dir := config.DataDir
	previous, err := os.ReadFile(seedPath(dir))
	if err != nil {
		return err
	}
	archive, err := os.MkdirTemp(dir, "before-new-key-")
	if err != nil {
		return err
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	// Prepare both files before touching the active identity.
	freshDB := databasePath(archive) + ".new"
	freshSeed := seedPath(archive) + ".new"
	if err := (client.Backup{Seed: seed}).Import(freshDB); err != nil {
		return err
	}
	if err := seedFile(freshSeed).SaveSeed(seed); err != nil {
		return err
	}
	// Leave the active seed in place until the final atomic replacement.
	if err := os.WriteFile(seedPath(archive), previous, 0o600); err != nil {
		return err
	}

	var moved []string
	rollback := func(cause error) error {
		for i := len(moved) - 1; i >= 0; i-- {
			name := moved[i]
			if err := os.Rename(filepath.Join(archive, name), filepath.Join(dir, name)); err != nil {
				cause = errors.Join(cause, fmt.Errorf("restore %s: %w", name, err))
			}
		}
		return cause
	}
	paths := []string{filepath.Join(dir, "friends-files")}
	for _, part := range databaseParts {
		paths = append(paths, databasePath(dir)+part)
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if err := os.Rename(path, filepath.Join(archive, name)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return rollback(err)
		}
		moved = append(moved, name)
	}
	if err := os.Rename(freshDB, databasePath(dir)); err != nil {
		return rollback(err)
	}
	if err := os.Rename(freshSeed, seedPath(dir)); err != nil {
		return rollback(errors.Join(err, os.Rename(databasePath(dir), freshDB)))
	}
	return nil
}
