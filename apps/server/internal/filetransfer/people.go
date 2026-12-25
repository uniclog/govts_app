package filetransfer

import (
	"crypto/rand"
	"net/http"
	"strconv"

	"uniclog.io/sonoryx/internal/network"
)

// attachedPeople is what sessions of a server in the network also know: the
// accounts by the keys of their contacts.
type attachedPeople interface {
	People() map[network.ID]network.ID
}

// people tells a client which accounts are its friends: the client compares
// the tags with the keys it knows. The server does not learn who they are, and
// the client learns nothing about the others. Only people who get their
// personal messages through this server are in the list.
func (s *Server) people(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.store.Accounts(r.Context())
	if err != nil {
		s.reject(w, 500, "internal")
		return
	}
	var salt [16]byte
	rand.Read(salt[:]) // never fails
	ids := make(map[network.ID]int64, len(accounts))
	for _, a := range accounts {
		ids[a.PublicKey] = a.ID
	}
	tags := map[string]string{}
	if hub, ok := s.hub.(attachedPeople); ok {
		for contact, account := range hub.People() {
			if id := ids[account]; id != 0 {
				tags[network.PersonTag(salt[:], contact)] = strconv.FormatInt(id, 10)
			}
		}
	}
	jsonResponse(w, map[string]any{"salt": salt[:], "people": tags})
}
