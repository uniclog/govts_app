package wailsui

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/files"
	"uniclog.io/sonoryx/sdk/network/friends"
	"uniclog.io/sonoryx/sdk/servers"
)

// Messages of friends use the chat of the voice space with this chat context.
const friendsContext = friendchat.Context

// FriendsDTO is what the window shows about the user in the network.
type FriendsDTO = friendchat.View

type (
	FileTaskDTO   = friendchat.Task
	FileTargetDTO = friendchat.Target
)

// OpenFriends opens the personal messages. Nothing connects until the user
// has chosen a server.
func OpenFriends(s *Service, config friends.Config, emit func(name string, data any)) {
	s.callWindows.mu.Lock()
	s.callWindows.closed = false
	s.callWindows.mu.Unlock()
	s.friends.Name = s.SavedDisplayName
	s.friends.Incoming = func(contact, message string) {
		go func() { _ = s.openFriendCall(contact, message) }()
	}
	s.friends.Event = func(kind string) {
		if emit != nil {
			emit("friends-changed", kind)
		}
	}
	s.friends.Open(config)
}

func CloseFriends(s *Service) {
	s.callWindows.mu.Lock()
	s.callWindows.closed = true
	if current := s.callWindows.current; current != nil {
		current.stopCue()
		s.callWindows.current = nil
	}
	s.callWindows.mu.Unlock()
	s.friends.Close()
}

type FriendsServerChoice struct {
	Local   bool   `json:"local"`
	Address string `json:"address"`
	Alias   string `json:"alias"`
	Server  string `json:"server"`
}

// FriendsServers lists the voice servers with a known network address and
// key. Different servers can share a host and use different ports.
func (s *Service) FriendsServers() []FriendsServerChoice {
	choices := []FriendsServerChoice{}
	for _, entry := range s.sdk.Servers().List() {
		if address, err := s.sdk.Servers().NetworkAddress(entry.Address); err == nil {
			choices = append(choices, FriendsServerChoice{Address: entry.Address, Alias: entry.Alias, Server: address, Local: servers.IsLocalAddress(entry.Address)})
		}
	}
	return choices
}

func (s *Service) Friends() FriendsDTO {
	names := map[string]string{}
	for _, entry := range s.FriendsServers() {
		names[entry.Server] = entry.Alias
	}
	view := s.friends.View(names)
	if s.settings != nil && view.Available {
		if saved, err := s.settings.Load(); err == nil && (saved.FriendsBackupContact == "" || saved.FriendsBackupContact == view.Contact) {
			view.BackupMS = saved.FriendsBackupMS
		}
	}
	return view
}

// FriendsAddServer makes a server from the history keep the messages. A server
// that does not accept the user is not added.
func (s *Service) FriendsAddServer(address string) error {
	server, err := s.sdk.Servers().NetworkAddress(address)
	if err != nil {
		return historyError(err)
	}
	return s.friends.Register(server)
}

func (s *Service) FriendsRemoveServer(server string) error {
	client, err := s.friends.Client()
	if err != nil {
		return err
	}
	return client.RemoveServer(server)
}

// FriendsNewKey creates a new local account after the user confirms the
// current contact. Voice reads the seed again on the next connection.
func (s *Service) FriendsNewKey(contact string) (FriendsDTO, error) {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	if s.sdk.State().Status != sdk.StatusDisconnected {
		return FriendsDTO{}, errors.New("friends-restore-connected")
	}
	if s.settings != nil {
		// Older settings recorded the date without the contact.
		client, err := s.friends.Client()
		if err != nil {
			return FriendsDTO{}, err
		}
		if err := s.settings.Update(func(current *clientsettings.Settings) {
			if current.FriendsBackupMS != 0 && current.FriendsBackupContact == "" {
				current.FriendsBackupContact = client.Contact()
			}
		}); err != nil {
			return FriendsDTO{}, err
		}
	}
	if err := s.friends.NewKey(contact); err != nil {
		return FriendsDTO{}, err
	}
	return s.Friends(), nil
}

// FriendsTakeOver returns the key from another device.
func (s *Service) FriendsTakeOver() error {
	client, err := s.friends.Client()
	if err != nil {
		return err
	}
	return client.TakeOver()
}

// FriendsContact changes the relation to a person: "add", "rename", "remove",
// "block" or "unblock".
func (s *Service) FriendsContact(action, contact, name string) error {
	return s.friends.ChangeContact(action, contact, name)
}

// FriendsOnServer returns which accounts of the current voice server belong to
// people whose contact the user knows: account ID to contact.
func (s *Service) FriendsOnServer(ctx context.Context, expected string) (map[string]string, error) {
	if s.fileProxy == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	return s.friends.OnServer(func(path string) (io.ReadCloser, error) {
		return friendchat.Get(ctx, s.fileProxy, expected, path)
	})
}

// FriendsBackup asks where to save an encrypted copy of the key and the
// contacts. It returns false if the user has changed their mind.
func (s *Service) FriendsBackup(password string) (bool, error) {
	client, err := s.friends.Client()
	if err != nil {
		return false, err
	}
	copied, err := client.Backup(password)
	if err != nil {
		return false, err
	}
	app := application.Get()
	if app == nil {
		return false, errors.New("file dialog unavailable")
	}
	path, err := app.Dialog.SaveFile().SetFilename("sonoryx-" + time.Now().Format("2006-01-02") + ".sono").PromptForSingleSelection()
	if fileDialogCancelled(err) || err == nil && path == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(path, copied, 0o600); err != nil {
		return false, err
	}
	if s.settings == nil {
		return true, nil
	}
	return true, s.settings.Update(func(current *clientsettings.Settings) {
		current.FriendsBackupMS = time.Now().UnixMilli()
		current.FriendsBackupContact = client.Contact()
	})
}

// FriendsRestore asks for a copy and puts it on this device. After true the
// application has to start again: the voice client has read the old key.
func (s *Service) FriendsRestore(password string, replace bool) (bool, error) {
	if s.sdk.State().Status != sdk.StatusDisconnected {
		return false, errors.New("friends-restore-connected")
	}
	app := application.Get()
	if app == nil {
		return false, errors.New("file dialog unavailable")
	}
	path, err := app.Dialog.OpenFile().CanChooseFiles(true).PromptForSingleSelection()
	if fileDialogCancelled(err) || err == nil && path == "" {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if info.Size() > 16<<20 {
		return false, friends.ErrDamagedBackup
	}
	copied, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	if err := s.friends.Restore(copied, password, replace); err != nil {
		return false, err
	}
	return true, nil
}

func fileTaskDTO(t files.Task) FileTaskDTO {
	return FileTaskDTO{ID: t.ID, Direction: t.Direction, Target: FileTargetDTO{Kind: string(t.Target.Kind), ID: strconv.FormatInt(t.Target.ID, 10)}, Name: t.Name, Size: t.Size, Offset: t.Offset, AttachmentID: strconv.FormatInt(t.AttachmentID, 10), State: t.State, Error: t.Error}
}

func (s *Service) friendSave(id string) (FileTaskDTO, error) {
	list, err := s.friends.Files([]string{id})
	if err != nil {
		return FileTaskDTO{}, err
	}
	if len(list) != 1 {
		return FileTaskDTO{}, errors.New("attachment unavailable")
	}
	path, err := askSavePath(list[0].Name)
	if err != nil || path == "" {
		return FileTaskDTO{}, err
	}
	return s.friends.Download(id, path)
}
