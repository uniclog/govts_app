package filetransfer

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

// attachedPeople is what sessions of a server in the network also know: the
// accounts by the keys of their contacts.
type attachedPeople interface {
	People() map[network.ID]network.ID
	PeopleRevision() uint64
}

// Share the encoded directory between concurrent polls. Changes of attachment
// invalidate it immediately. Account deletions and salt rotation are bounded by the TTL.
type peopleCache struct {
	mu       sync.Mutex
	revision uint64
	until    time.Time
	body     []byte
}

// people tells a client which accounts are its friends: the client compares
// the tags with the keys it knows. The server does not learn who they are, and
// the client learns nothing about the others. Only people who get their
// personal messages through this server are in the list.
func (s *Server) people(w http.ResponseWriter, r *http.Request) {
	body, err := s.peopleResponse(r)
	if err != nil {
		s.reject(w, 500, "internal")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *Server) peopleResponse(r *http.Request) ([]byte, error) {
	cache := &s.peopleCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	hub, _ := s.hub.(attachedPeople)
	var revision uint64
	if hub != nil {
		revision = hub.PeopleRevision()
	}
	if revision == cache.revision && time.Now().Before(cache.until) {
		return cache.body, nil
	}
	accounts, err := s.store.Accounts(r.Context())
	if err != nil {
		return nil, err
	}
	var salt [16]byte
	rand.Read(salt[:]) // never fails
	ids := make(map[network.ID]int64, len(accounts))
	for _, a := range accounts {
		ids[a.PublicKey] = a.ID
	}
	tags := map[string]string{}
	if hub != nil {
		for contact, account := range hub.People() {
			if id := ids[account]; id != 0 {
				tags[network.PersonTag(salt[:], contact)] = strconv.FormatInt(id, 10)
			}
		}
	}
	body, err := json.Marshal(map[string]any{"salt": salt[:], "people": tags})
	if err != nil {
		return nil, err
	}
	cache.body, cache.revision, cache.until = body, revision, time.Now().Add(15*time.Second)
	return body, nil
}
