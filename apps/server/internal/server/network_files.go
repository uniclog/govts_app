package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/apps/server/internal/voice"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/node"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	networkFileAccess = 5 * time.Minute
	maxNetworkFiles   = 4096
)

// networkFiles lets people who are attached to this server but are not in the
// voice space use its file storage. For the storage they are sessions like any
// other, with the same rights and quotas of the account.
type networkFiles struct {
	*voice.Hub
	store *persist.Store
	node  atomic.Pointer[node.Node] // set when the network has started

	mu       sync.Mutex
	sessions map[uint64]networkFileSession
}

type networkFileSession struct {
	user       int64
	credential [32]byte
	expires    time.Time
}

func newNetworkFiles(hub *voice.Hub, store *persist.Store) *networkFiles {
	return &networkFiles{Hub: hub, store: store, sessions: map[uint64]networkFileSession{}}
}

func (f *networkFiles) PeopleRevision() uint64 {
	if n := f.node.Load(); n != nil {
		return n.PeopleRevision() + 1
	}
	return 0
}

// People returns the accounts whose owners get personal messages here, by the
// keys their contacts know.
func (f *networkFiles) People() map[network.ID]network.ID {
	if n := f.node.Load(); n != nil {
		return n.People()
	}
	return nil
}

// access opens the storage to the account for a few minutes.
func (f *networkFiles) access(ctx context.Context, key network.ID) (wire.Files, error) {
	port, fingerprint := f.FileEndpoint()
	if port == 0 {
		return wire.Files{}, nil
	}
	account, err := f.store.AccountByKey(ctx, key)
	if err != nil {
		return wire.Files{}, err
	}
	now := time.Now()
	fresh := networkFileSession{user: account.ID, expires: now.Add(networkFileAccess)}
	rand.Read(fresh.credential[:]) // never fails
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, old := range f.sessions {
		if now.After(old.expires.Add(networkFileAccess)) { // no transfer goes on longer
			delete(f.sessions, id)
		}
	}
	if len(f.sessions) >= maxNetworkFiles {
		return wire.Files{}, errors.New("too many people use the files")
	}
	id, taken := uint64(0), true
	for taken || id == 0 { // the voice space has random numbers too
		var number [8]byte
		rand.Read(number[:])
		id = binary.BigEndian.Uint64(number[:])
		_, taken = f.Hub.Get(id)
	}
	f.sessions[id] = fresh
	return wire.Files{Port: port, Fingerprint: fingerprint, Session: id, Credential: base64.RawURLEncoding.EncodeToString(fresh.credential[:]), Account: account.ID}, nil
}

func (f *networkFiles) session(id uint64) (networkFileSession, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	return s, ok
}

func (f *networkFiles) AuthenticateFile(id uint64, credential []byte) bool {
	s, ok := f.session(id)
	if !ok {
		return f.Hub.AuthenticateFile(id, credential)
	}
	return time.Now().Before(s.expires) && subtle.ConstantTimeCompare(s.credential[:], credential) == 1
}

// Get also returns a session whose credential has just expired, so that the
// transfer it has begun can end.
func (f *networkFiles) Get(id uint64) (voice.Session, bool) {
	s, ok := f.session(id)
	if !ok {
		return f.Hub.Get(id)
	}
	return voice.Session{ID: id, UserID: s.user, Network: true}, true
}
