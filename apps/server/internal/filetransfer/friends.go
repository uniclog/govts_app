package filetransfer

import (
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"

	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/apps/server/internal/voice"
	"uniclog.io/sonoryx/internal/domain"
)

// guestSession is the session of a person without an account here: a friend of
// the one who has uploaded a file.
const guestSession = "0"

// guest gives one file to whoever knows its number and hash. Both come inside
// an encrypted message, and the file is encrypted too, so its hash is as hard
// to guess as a key.
func (s *Server) guest(w http.ResponseWriter, r *http.Request) {
	hash := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	id, content := "", false
	if rest, ok := strings.CutPrefix(r.URL.Path, "/files/v1/attachments/"); ok && r.Method == "GET" {
		id, content = strings.CutSuffix(rest, "/content")
	} else if r.Method == "POST" && r.URL.Path == "/files/v1/metadata" {
		var ids []string
		if decode(w, r, &ids) && len(ids) == 1 {
			id = ids[0]
		}
	}
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil || n <= 0 || !validHash(hash) {
		s.reject(w, 404, "unavailable")
		return
	}
	file, err := s.store.FileAttachment(r.Context(), n)
	if err != nil || file.Deleted || file.Kind != domain.ChatDirect || file.TargetID != file.UserID || subtle.ConstantTimeCompare([]byte(file.SHA256), []byte(hash)) != 1 {
		s.reject(w, 404, "unavailable")
		return
	}
	owner := voice.Session{UserID: file.UserID}
	account, err := s.store.Account(r.Context(), file.UserID)
	if err != nil || account.Banned || !s.allowed(r.Context(), owner, false) {
		s.reject(w, 403, "downloads_disabled")
		return
	}
	// Friends share limits of their own: they must not take those of the owner.
	limits := voice.Session{UserID: -file.UserID}
	u, ok := s.acquire(limits)
	if !ok {
		s.reject(w, 429, "busy")
		return
	}
	defer s.release(limits)
	if !content {
		jsonResponse(w, []persist.FileAttachment{file})
		return
	}
	r, cancel := s.watch(w, r, owner, domain.ChatTarget{})
	defer cancel()
	s.download(w, r, file, u)
}
