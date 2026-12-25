package client

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"

	"uniclog.io/sonoryx/internal/network"
)

// A copy is the magic, the cost of the password, a salt, a nonce, the sealed
// JSON and a checksum. Everything before the sealed part is authenticated.
const (
	backupMagic = "sono-backup-v1\n"
	saltSize    = 16
	headerSize  = len(backupMagic) + 4 + 4 + 1 + saltSize + chacha20poly1305.NonceSizeX
	maxBackup   = 16 << 20

	argonTime    = 3
	argonMemory  = 64 * 1024 // KiB
	argonThreads = 4

	// MinBackupPassword is short because people must remember it, and the copy
	// is worth no more than its password.
	MinBackupPassword = 8
)

var (
	ErrWrongPassword = errors.New("wrong password")
	ErrDamagedBackup = errors.New("the file is damaged or is not a copy of Sonoryx contacts")
	ErrShortPassword = fmt.Errorf("the password needs at least %d characters", MinBackupPassword)
)

// Backup is what a copy holds: the key, people and servers, but no history.
type Backup struct {
	Seed    []byte         `json:"seed"`
	Name    string         `json:"name,omitempty"`
	Created int64          `json:"created"`
	People  []BackupPerson `json:"people,omitempty"`
	Servers []BackupServer `json:"servers,omitempty"`
}

type BackupPerson struct {
	Key     network.ID `json:"key"`
	Name    string     `json:"name,omitempty"`
	Blocked bool       `json:"blocked,omitempty"`
}

type BackupServer struct {
	ID   network.ID `json:"id"`
	Addr string     `json:"addr"`
}

// Backup returns a copy of the user's key, contacts and servers, encrypted
// with a password.
func (c *Client) Backup(password string) ([]byte, error) {
	backup := Backup{Seed: c.config.Account.Seed(), Created: time.Now().UnixMilli()}
	var err error
	if backup.Name, err = c.Name(); err != nil {
		return nil, err
	}
	people, err := c.store.contacts()
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		if !p.Request() {
			backup.People = append(backup.People, BackupPerson{p.Key, p.Name, p.Blocked})
		}
	}
	c.mu.Lock()
	for _, s := range sortedServers(c.servers) {
		if s.home > 0 {
			addr := s.Addr
			// The copy may be for a device outside this one's network.
			if l := c.links[s.ID]; l != nil && l.conn != nil {
				addr = l.conn.outsideAddr(addr)
			}
			backup.Servers = append(backup.Servers, BackupServer{s.ID, addr})
		}
	}
	c.mu.Unlock()
	return SealBackup(backup, password)
}

// SealBackup encrypts a copy.
func SealBackup(backup Backup, password string) ([]byte, error) {
	if utf8.RuneCountInString(password) < MinBackupPassword {
		return nil, ErrShortPassword
	}
	plaintext, err := json.Marshal(backup)
	if err != nil {
		return nil, err
	}
	data := []byte(backupMagic)
	data = binary.BigEndian.AppendUint32(data, argonTime)
	data = binary.BigEndian.AppendUint32(data, argonMemory)
	data = append(data, argonThreads)
	random := make([]byte, saltSize+chacha20poly1305.NonceSizeX)
	rand.Read(random) // never fails: crypto/rand aborts the program instead
	data = append(data, random...)
	aead, err := backupCipher(data, password)
	if err != nil {
		return nil, err
	}
	data = aead.Seal(data, data[headerSize-chacha20poly1305.NonceSizeX:headerSize], plaintext, data[:headerSize:headerSize])
	sum := sha256.Sum256(data)
	return append(data, sum[:]...), nil
}

type cipherAEAD interface {
	Seal(dst, nonce, plaintext, additionalData []byte) []byte
	Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error)
}

func backupCipher(header []byte, password string) (cipherAEAD, error) {
	cost := header[len(backupMagic):]
	passes, memory, threads := binary.BigEndian.Uint32(cost), binary.BigEndian.Uint32(cost[4:]), cost[8]
	// The file is not trusted yet: its cost must not stop the device.
	if passes == 0 || passes > 10 || memory < 8*1024 || memory > 256*1024 || threads == 0 || threads > 16 {
		return nil, ErrDamagedBackup
	}
	key := argon2.IDKey([]byte(password), cost[9:9+saltSize], passes, memory, threads, chacha20poly1305.KeySize)
	return chacha20poly1305.NewX(key)
}

// OpenBackup decrypts a copy.
func OpenBackup(data []byte, password string) (Backup, error) {
	if len(data) < headerSize+chacha20poly1305.Overhead+sha256.Size || len(data) > maxBackup || !bytes.HasPrefix(data, []byte(backupMagic)) {
		return Backup{}, ErrDamagedBackup
	}
	// The checksum tells a damaged file from a wrong password.
	data, sum := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	if actual := sha256.Sum256(data); !bytes.Equal(actual[:], sum) {
		return Backup{}, ErrDamagedBackup
	}
	aead, err := backupCipher(data, password)
	if err != nil {
		return Backup{}, err
	}
	plaintext, err := aead.Open(nil, data[headerSize-chacha20poly1305.NonceSizeX:headerSize], data[headerSize:], data[:headerSize])
	if err != nil {
		return Backup{}, ErrWrongPassword
	}
	var backup Backup
	if err := json.Unmarshal(plaintext, &backup); err != nil || len(backup.Seed) != ed25519.SeedSize || network.CheckName(backup.Name) != nil {
		return Backup{}, ErrDamagedBackup
	}
	return backup, nil
}

// Import adds the people and servers of a copy to a database that belongs to
// the same key, or creates it. Names that are already there stay.
func (b Backup) Import(path string) error {
	keys, err := network.DeriveChatKeys(b.Seed)
	if err != nil {
		return err
	}
	s, err := openStore(path, keys.ID())
	if err != nil {
		return err
	}
	return errors.Join(s.add(b, keys.ID(), time.Now()), s.close())
}

func (s *store) add(b Backup, owner network.ID, now time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		if name, err := getMeta(tx, metaName); err != nil {
			return err
		} else if name == nil {
			if err := setMeta(tx, metaName, []byte(b.Name)); err != nil {
				return err
			}
		}
		for _, p := range b.People {
			if p.Key.IsZero() || p.Key == owner || network.CheckName(p.Name) != nil {
				continue
			}
			if _, err := tx.Exec(`INSERT INTO people(key, name, friend, blocked, added) VALUES(?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET friend=max(friend, excluded.friend), blocked=max(blocked, excluded.blocked),
				name=CASE WHEN name='' THEN excluded.name ELSE name END`, p.Key[:], p.Name, !p.Blocked, p.Blocked, now.UnixMilli()); err != nil {
				return err
			}
			if p.Blocked {
				if err := stopSending(tx, p.Key); err != nil {
					return err
				}
			}
		}
		var homes int
		if err := tx.QueryRow(`SELECT coalesce(max(home), 0) FROM servers`).Scan(&homes); err != nil {
			return err
		}
		for _, v := range b.Servers {
			if v.ID.IsZero() || v.Addr == "" || homes >= network.MaxUserDiscovery {
				continue
			}
			result, err := tx.Exec(`INSERT INTO servers(id, addr, home) VALUES(?,?,?) ON CONFLICT DO NOTHING`, v.ID[:], v.Addr, homes+1)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n > 0 {
				homes++
			}
		}
		return nil
	})
}
