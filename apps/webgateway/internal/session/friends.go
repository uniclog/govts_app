package session

import (
	"errors"
	"slices"
	"strings"
	"sync"

	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/sdk/network/friends"
)

// maxFriendUploads bounds the files of a person that wait on the gateway's
// disk.
const maxFriendUploads = 8

var ErrFriendUpload = errors.New("Файл слишком большой или загрузок слишком много")
var ErrIncompleteUpload = errors.New("friend-upload-incomplete")

type friendUpload struct {
	size    int64
	written int64
}

// friendsPart is a session's personal messages. The key and the history are
// kept on the gateway next to the account's other data, as its voice identity
// is.
type friendsPart struct {
	Friends friendchat.Chat

	friendsMu     sync.Mutex
	friendsOpened bool
	uploads       map[string]friendUpload

	eventsMu sync.Mutex
	events   []string // kinds of changes the page has not been told about
	woken    chan struct{}
}

// OpenFriends opens the messages for the first page that has connected. A
// session Sonoryx has refused never gets here, so its data is not open twice
// when the same browser logs in again.
func (s *Session) OpenFriends() {
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	if s.friendsOpened || s.ctx.Err() != nil {
		return
	}
	s.friendsOpened = true
	s.Friends.Open(friends.Config{DataDir: s.dataDir, Identity: friends.SeedFile(s.identityPath)})
}

// closeFriends is called after ctx has ended.
func (s *Session) closeFriends() {
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	if client, err := s.Friends.Client(); err == nil {
		for id := range s.uploads {
			_ = client.CancelUpload(id)
		}
	}
	s.uploads = nil
	s.Friends.Close()
}

// RegisterFriends makes the gateway's server keep the messages.
func (s *Session) RegisterFriends() error {
	server, err := s.Client.Servers().NetworkAddress(s.manager.cfg.Endpoint)
	if err != nil {
		return friends.ErrRegister
	}
	return s.Friends.Register(server)
}

// OwnServer tells whether a network address is of the gateway's server, by its
// key.
func (s *Session) OwnServer(address string) bool {
	own, err := s.Client.Servers().NetworkAddress(s.manager.cfg.Endpoint)
	if err != nil {
		return false
	}
	_, key, _ := strings.Cut(own, "#")
	return key != "" && strings.HasSuffix(address, "#"+key)
}

func (s *Session) friendsEvent(kind string) {
	s.eventsMu.Lock()
	if !slices.Contains(s.events, kind) {
		s.events = append(s.events, kind)
	}
	s.eventsMu.Unlock()
	select {
	case s.woken <- struct{}{}:
	default:
	}
}

// FriendsWoken tells that FriendsEvents has something.
func (s *Session) FriendsWoken() <-chan struct{} { return s.woken }

func (s *Session) FriendsEvents() []string {
	s.eventsMu.Lock()
	defer s.eventsMu.Unlock()
	kinds := s.events
	s.events = nil
	return kinds
}

// BeginFriendUpload starts a file of exactly size bytes.
func (s *Session) BeginFriendUpload(size, limit int64) (string, error) {
	client, err := s.Friends.Client()
	if err != nil {
		return "", err
	}
	waiting := 0
	for _, task := range s.Friends.Queue() {
		if task.Direction == "upload" && task.State != "done" && task.State != "cancelled" {
			waiting++
		}
	}
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	if size < 0 || size > limit || waiting+len(s.uploads) >= maxFriendUploads {
		return "", ErrFriendUpload
	}
	id, err := client.BeginUpload()
	if err != nil {
		return "", err
	}
	if s.uploads == nil {
		s.uploads = map[string]friendUpload{}
	}
	s.uploads[id] = friendUpload{size: size}
	return id, nil
}

func (s *Session) WriteFriendUpload(id string, offset int64, data []byte) error {
	client, err := s.Friends.Client()
	if err != nil {
		return err
	}
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	upload, ok := s.uploads[id]
	if !ok || offset != upload.written || int64(len(data)) > upload.size-upload.written {
		return ErrFriendUpload
	}
	if err := client.WriteUpload(id, offset, data); err != nil {
		return err
	}
	upload.written += int64(len(data))
	s.uploads[id] = upload
	return nil
}

func (s *Session) FinishFriendUpload(contact, id, name string) (friendchat.Task, error) {
	upload, ok := s.forgetUpload(id)
	if !ok {
		return friendchat.Task{}, ErrFriendUpload
	}
	var task friendchat.Task
	err := ErrIncompleteUpload
	if upload.written == upload.size {
		task, err = s.Friends.FinishUpload(contact, id, name)
	}
	if err != nil {
		if client, open := s.Friends.Client(); open == nil {
			_ = client.CancelUpload(id)
		}
	}
	return task, err
}

func (s *Session) CancelFriendUpload(id string) error {
	client, err := s.Friends.Client()
	if err != nil {
		return err
	}
	if _, ok := s.forgetUpload(id); !ok {
		return ErrFriendUpload
	}
	return client.CancelUpload(id)
}

func (s *Session) forgetUpload(id string) (friendUpload, bool) {
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	upload, ok := s.uploads[id]
	delete(s.uploads, id)
	return upload, ok
}
