package friends

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/network/client"
)

type identityKey = ed25519.PrivateKey

// Restore puts a copy made by Client.Backup on this device. Close the
// friends.Client and the sdk.Client of the DataDir first: the key belongs to
// both. The device ID is local to the database and is not in the copy.
// On nodes supporting multiple devices, the original stays connected.
//
// If the device already has another key, Restore returns ErrOtherIdentity.
// With replace it goes on; the old client.seed and friends.db stay in DataDir
// under names with "before-restore". A store in Config.Identity keeps no old
// seed: it must overwrite the seed on SaveSeed.
func Restore(config Config, copied []byte, password string, replace bool) error {
	if config.DataDir == "" {
		return errors.New("friends: DataDir is required")
	}
	backup, err := client.OpenBackup(copied, password)
	if err != nil {
		return err
	}
	seeds := config.Identity
	if seeds == nil {
		seeds = seedFile(seedPath(config.DataDir))
	}
	current, err := seeds.LoadSeed()
	if err != nil && !replace {
		return err
	}
	same := bytes.Equal(current, backup.Seed)
	if len(current) > 0 && !same && !replace {
		return ErrOtherIdentity
	}
	path := databasePath(config.DataDir)
	if same {
		// The contacts of the copy join those that are here.
		if err := backup.Import(path); !errors.Is(err, client.ErrOtherUser) {
			return err
		}
	}
	// The database is ready before the key changes. If the program ends in the
	// middle, Open refuses with ErrOtherIdentity, and Restore can be repeated.
	fresh := path + ".new"
	if err := removeDatabase(fresh); err != nil {
		return err
	}
	if err := backup.Import(fresh); err != nil {
		return err
	}
	suffix := ".before-restore-" + time.Now().Format("20060102-150405")
	if !same {
		if file, ok := seeds.(seedFile); ok {
			if err := file.setAside(suffix); err != nil {
				return err
			}
		}
		if err := seeds.SaveSeed(backup.Seed); err != nil {
			return err
		}
		if saved, err := seeds.LoadSeed(); err != nil || !bytes.Equal(saved, backup.Seed) {
			return errors.Join(errors.New("the key was not saved"), err)
		}
	}
	for _, part := range databaseParts {
		if err := os.Rename(path+part, path+suffix+part); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("the old contacts are in use: %w", err)
		}
	}
	return os.Rename(fresh, path)
}

// databaseParts are the files of a database; the last two are there only
// while it is open or after a crash.
var databaseParts = []string{"", "-wal", "-shm"}

func removeDatabase(path string) error {
	for _, part := range databaseParts {
		if err := os.Remove(path + part); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// SeedFile is a key kept in a file other than DataDir/client.seed, in the same
// format.
func SeedFile(path string) identity.Store { return seedFile(path) }

// seedFile is client.seed as the client core reads it.
type seedFile string

func (f seedFile) LoadSeed() ([]byte, error) {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("client.seed is damaged")
	}
	return seed, nil
}

func (f seedFile) setAside(suffix string) error {
	data, err := os.ReadFile(string(f))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(string(f)+suffix, data, 0o600)
}

// SaveSeed replaces the file in one step: there is always a whole seed.
func (f seedFile) SaveSeed(seed []byte) error {
	if err := os.MkdirAll(filepath.Dir(string(f)), 0o700); err != nil {
		return err
	}
	temporary := string(f) + ".new"
	if err := os.WriteFile(temporary, []byte(base64.StdEncoding.EncodeToString(seed)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, string(f))
}
