package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"uniclog.io/sonoryx/apps/webgateway/internal/session"
	"uniclog.io/sonoryx/internal/fileapi"
	"uniclog.io/sonoryx/internal/fileops"
	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/sdk/network/friends"
)

// The page shows messages with friends in the same chat as those of the
// server; these are its calls. See package friendchat.

const (
	friendsTimeout = 14 * time.Second // registration waits for 12
	maxCopy        = 16 << 20
)

func (h *handler) friendRoutes(mux *http.ServeMux) {
	get := func(path string, serve func(http.ResponseWriter, *http.Request, *session.Session)) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if s := h.require(w, r); s != nil {
				serve(w, r, s)
			}
		})
	}
	change := func(pattern string, serve func(http.ResponseWriter, *http.Request, *session.Session)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !h.origin(w, r) {
				return
			}
			if s := h.require(w, r); s != nil {
				serve(w, r, s)
			}
		})
	}
	get("/api/friends", h.friendsView)
	change("POST /api/friends", h.friendsAction)
	change("POST /api/friends/chat", h.friendsChat)
	get("/api/friends/people", h.friendsPeople)
	change("POST /api/friends/backup", h.friendsBackup)
	change("POST /api/friends/restore", h.friendsRestore)
	get("/api/friends/files", h.friendFiles)
	get("/api/friends/files/{id}/content", h.friendContent)
	get("/api/friends/files/{id}/preview", h.friendPreview)
	get("/api/friends/transfers", h.friendTransfers)
	change("POST /api/friends/transfers/{id}", h.friendTransfer)
	change("POST /api/friends/uploads", h.friendUploadStart)
	change("PATCH /api/friends/uploads/{id}", h.friendUploadWrite)
	change("POST /api/friends/uploads/{id}", h.friendUploadFinish)
	change("DELETE /api/friends/uploads/{id}", h.friendUploadCancel)
}

// friendErrors are the ones the page has words for or may show as they are;
// others can name files of the gateway.
var friendErrors = []error{
	friendchat.ErrUnavailable, friendchat.ErrOtherIdentity, session.ErrFriendUpload, session.ErrIncompleteUpload,
	friends.ErrOwnContact, friends.ErrNoContact, friends.ErrBlocked, friends.ErrNoMessage, friends.ErrOffline, friends.ErrClientIDConflict,
	friends.ErrNotReady, friends.ErrNoFile, friends.ErrWrongPassword, friends.ErrDamagedBackup, friends.ErrShortPassword, friends.ErrRegister, friends.ErrNoMailbox,
}

func friendsFail(w http.ResponseWriter, err error) {
	if slices.ContainsFunc(friendErrors, func(known error) bool { return errors.Is(err, known) }) {
		message, _, _ := strings.Cut(err.Error(), "\n")
		fail(w, http.StatusConflict, message)
		return
	}
	log.Printf("personal messages: %v", err)
	fail(w, http.StatusConflict, "Не удалось выполнить действие. Повторите попытку")
}

func friendsReply(w http.ResponseWriter, value any, err error) {
	if err != nil {
		friendsFail(w, err)
		return
	}
	jsonReply(w, http.StatusOK, value)
}

func (h *handler) friendsView(w http.ResponseWriter, r *http.Request, s *session.Session) {
	view := s.Friends.View(nil)
	for i, server := range view.Servers {
		if s.OwnServer(server.Server.Server) {
			view.Servers[i].Name = s.Client.State().Server.Name
		}
	}
	if view.Error != "" {
		view.Error = friendchat.ErrUnavailable.Error()
	}
	jsonReply(w, http.StatusOK, view)
}

func (h *handler) friendsAction(w http.ResponseWriter, r *http.Request, s *session.Session) {
	var request struct {
		Action  string `json:"action"`
		Contact string `json:"contact"`
		Name    string `json:"name"`
	}
	if !readJSON(w, r, 4096, &request) {
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(friendsTimeout + 5*time.Second))
	var err error
	switch request.Action {
	case "register":
		err = s.RegisterFriends()
	case "take-over", "remove-server":
		client, open := s.Friends.Client()
		if err = open; err != nil {
			break
		}
		if request.Action == "take-over" {
			err = client.TakeOver()
		} else {
			err = client.RemoveServer(request.Contact)
		}
	default:
		err = s.Friends.ChangeContact(request.Action, request.Contact, request.Name)
	}
	friendsReply(w, struct{}{}, err)
}

func (h *handler) friendsChat(w http.ResponseWriter, r *http.Request, s *session.Session) {
	var request friendchat.Request
	if !readJSON(w, r, 16<<10, &request) {
		return
	}
	page, err := s.Friends.Do(request)
	friendsReply(w, page, err)
}

func (h *handler) friendsPeople(w http.ResponseWriter, r *http.Request, s *session.Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	links, err := s.Friends.OnServer(func(path string) (io.ReadCloser, error) {
		return friendchat.Get(ctx, s.Files, s.Client.Chat().Context(), path)
	})
	friendsReply(w, links, err)
}

func (h *handler) friendsBackup(w http.ResponseWriter, r *http.Request, s *session.Session) {
	var request struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, 4096, &request) {
		return
	}
	release, ok := h.fileSlot(w) // the key of the copy takes much memory
	if !ok {
		return
	}
	defer release()
	client, err := s.Friends.Client()
	if err != nil {
		friendsFail(w, err)
		return
	}
	copied, err := client.Backup(request.Password)
	if err != nil {
		friendsFail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(copied)
}

// friendsRestore replaces the browser's key. The session ends: the voice
// client works with the old one.
func (h *handler) friendsRestore(w http.ResponseWriter, r *http.Request, s *session.Session) {
	release, ok := h.fileSlot(w)
	if !ok {
		return
	}
	defer release()
	extend(w, time.Minute)
	var request struct {
		Password string `json:"password"`
		Replace  bool   `json:"replace"`
		Copy     []byte `json:"copy"`
	}
	if !readJSON(w, r, maxCopy*4/3+4096, &request) {
		return
	}
	if err := s.Friends.Restore(request.Copy, request.Password, request.Replace); err != nil {
		friendsFail(w, err)
		return
	}
	jsonReply(w, http.StatusOK, struct{}{})
	s.Logout()
}

func (h *handler) friendFiles(w http.ResponseWriter, r *http.Request, s *session.Session) {
	ids := r.URL.Query()["id"]
	if len(ids) > maxFileInfos {
		fail(w, http.StatusBadRequest, "Слишком много вложений")
		return
	}
	list, err := s.Friends.Files(ids)
	friendsReply(w, list, err)
}

func (h *handler) friendContent(w http.ResponseWriter, r *http.Request, s *session.Session) {
	id := r.PathValue("id")
	list, err := s.Friends.Files([]string{id})
	if err != nil || len(list) != 1 {
		fail(w, http.StatusNotFound, "Вложение недоступно")
		return
	}
	out := &fileReply{w: w, name: list[0].Name}
	switch err := s.Friends.Read(r.Context(), id, out); {
	case err != nil && !out.started:
		fail(w, http.StatusNotFound, "Вложение недоступно")
	case err != nil:
		log.Printf("a file for the page is cut short: %v", err)
		panic(http.ErrAbortHandler) // the browser must not take a part for the file
	case !out.started:
		out.start()
	}
}

// fileReply sends the headers with the first bytes, so that a file that does
// not open is still an ordinary error.
type fileReply struct {
	w       http.ResponseWriter
	name    string
	started bool
}

func (f *fileReply) start() {
	f.started = true
	f.w.Header().Set("Content-Type", "application/octet-stream")
	f.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": fileops.SafeName(f.name)}))
	f.w.WriteHeader(http.StatusOK)
}

func (f *fileReply) Write(data []byte) (int, error) {
	if !f.started {
		f.start()
	}
	extend(f.w, time.Minute) // a large file takes longer than any one limit
	return f.w.Write(data)
}

func (h *handler) friendPreview(w http.ResponseWriter, r *http.Request, s *session.Session) {
	// A picture of up to 40 megapixels is decoded in memory.
	release, ok := h.fileSlot(w)
	if !ok {
		return
	}
	defer release()
	extend(w, time.Minute)
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	data, err := s.Friends.Preview(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "Эскиз недоступен")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(data)
}

func (h *handler) friendTransfers(w http.ResponseWriter, r *http.Request, s *session.Session) {
	jsonReply(w, http.StatusOK, s.Friends.Queue())
}

func (h *handler) friendTransfer(w http.ResponseWriter, r *http.Request, s *session.Session) {
	var request struct {
		Action string `json:"action"`
	}
	if !readJSON(w, r, 256, &request) {
		return
	}
	client, err := s.Friends.Client()
	if err == nil {
		err = client.ControlTransfer(r.PathValue("id"), request.Action)
	}
	friendsReply(w, struct{}{}, err)
}

func (h *handler) friendUploadStart(w http.ResponseWriter, r *http.Request, s *session.Session) {
	var request struct {
		Size int64 `json:"size"`
	}
	if !readJSON(w, r, 256, &request) {
		return
	}
	// The file waits on the gateway's disk, so the server's limit applies now.
	limits, err := s.Client.Files().Limits(r.Context())
	if err != nil {
		fail(w, http.StatusNotFound, "Файлы недоступны")
		return
	}
	limit := maxFileBytes(limits)
	id, err := s.BeginFriendUpload(request.Size, limit)
	friendsReply(w, struct {
		ID         string `json:"id"`
		ChunkBytes int    `json:"chunkBytes"`
	}{id, fileapi.ChunkSize}, err)
}

func maxFileBytes(limits any) int64 {
	var known struct {
		MaxFileBytes int64 `json:"maxFileBytes"`
	}
	data, err := json.Marshal(limits)
	if err != nil || json.Unmarshal(data, &known) != nil {
		return 0
	}
	return known.MaxFileBytes
}

func (h *handler) friendUploadWrite(w http.ResponseWriter, r *http.Request, s *session.Session) {
	release, ok := h.fileSlot(w)
	if !ok {
		return
	}
	defer release()
	extend(w, 2*time.Minute)
	offset, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil {
		fail(w, http.StatusBadRequest, "Некорректное смещение загрузки")
		return
	}
	content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, fileapi.ChunkSize))
	if err != nil || len(content) == 0 {
		fail(w, http.StatusBadRequest, "Некорректный фрагмент вложения")
		return
	}
	friendsReply(w, struct{}{}, s.WriteFriendUpload(r.PathValue("id"), offset, content))
}

func (h *handler) friendUploadFinish(w http.ResponseWriter, r *http.Request, s *session.Session) {
	var request struct {
		Contact string `json:"contact"`
		Name    string `json:"name"`
	}
	if !readJSON(w, r, 4096, &request) {
		return
	}
	extend(w, 2*time.Minute) // the file is encrypted first
	task, err := s.FinishFriendUpload(request.Contact, r.PathValue("id"), request.Name)
	friendsReply(w, task, err)
}

func (h *handler) friendUploadCancel(w http.ResponseWriter, r *http.Request, s *session.Session) {
	friendsReply(w, struct{}{}, s.CancelFriendUpload(r.PathValue("id")))
}

// fileSlot takes one of the places for work with files.
func (h *handler) fileSlot(w http.ResponseWriter) (release func(), ok bool) {
	select {
	case h.fileChunks <- struct{}{}:
		return func() { <-h.fileChunks }, true
	default:
		fail(w, http.StatusTooManyRequests, "HTTP 429: слишком много загрузок, повторите позже")
		return nil, false
	}
}

func extend(w http.ResponseWriter, d time.Duration) {
	controller, deadline := http.NewResponseController(w), time.Now().Add(d)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
}
