package wailsui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/fileapi"
	"uniclog.io/sonoryx/internal/fileseal"
	"uniclog.io/sonoryx/internal/thumbnail"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/files"
	"uniclog.io/sonoryx/sdk/network/friends"
)

// Messages of friends use the chat of the voice space: the same operations,
// the same pages and the same file calls, with this chat context. The target
// of a conversation is a contact, the ID of a message is its number on this
// device.
const friendsContext = "friends"

const (
	friendsPage = 50
	// friendsChanges is how many changed messages a page of "changes" can miss
	// before the window has to read the history again.
	friendsChanges = 512
)

var errNoFriends = errors.New("friends-unavailable")

type friendsState struct {
	friendsMu     sync.Mutex
	friends       *friends.Client
	friendsConfig friends.Config
	friendsError  error
	registering   string // a server that has not answered yet
	emit          func(name string, data any)

	// changed holds the numbers of messages whose status or reactions changed;
	// the revision of the first is changedFrom+1.
	changedMu   sync.Mutex
	changed     []int64
	changedFrom int64
}

// OpenFriends opens the personal messages. Nothing connects until the user
// has chosen a server.
func OpenFriends(s *Service, config friends.Config, emit func(name string, data any)) {
	s.emit = emit
	config.Event = s.friendsEvent
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	s.friendsConfig = config
	s.friends, s.friendsError = friends.Open(config)
	if s.friendsError != nil {
		log.Printf("personal messages are unavailable: %v", s.friendsError)
	}
}

func CloseFriends(s *Service) {
	s.friendsMu.Lock()
	client := s.friends
	s.friends = nil
	s.friendsMu.Unlock()
	if client != nil {
		if err := client.Close(); err != nil {
			log.Printf("close personal messages: %v", err)
		}
	}
}

func (s *Service) friendsClient() (*friends.Client, error) {
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	if s.friends == nil {
		return nil, errNoFriends
	}
	return s.friends, nil
}

func (s *Service) friendsEvent(event friends.Event) {
	if m := event.Message; m != nil && event.Kind != friends.EventMessage {
		s.markChanged(m.Number)
	}
	if s.emit != nil {
		s.emit("friends-changed", string(event.Kind))
	}
}

func (s *Service) markChanged(number int64) {
	s.changedMu.Lock()
	defer s.changedMu.Unlock()
	s.changed = append(s.changed, number)
	if extra := len(s.changed) - friendsChanges; extra > 0 {
		s.changed = slices.Delete(s.changed, 0, extra)
		s.changedFrom += int64(extra)
	}
}

func (s *Service) changedAfter(revision int64) (numbers []int64, last int64) {
	s.changedMu.Lock()
	defer s.changedMu.Unlock()
	last = s.changedFrom + int64(len(s.changed))
	numbers = slices.Clone(s.changed[min(max(0, revision-s.changedFrom), int64(len(s.changed))):])
	slices.Sort(numbers)
	return slices.Compact(numbers), last
}

// FriendsServerDTO is one of the servers that keep the user's messages.
type FriendsServerDTO struct {
	friends.Server
	// Name is the one from the server history.
	Name string `json:"name"`
}

// FriendsDTO is what the window shows about the user in the network.
type FriendsDTO struct {
	Available bool               `json:"available"`
	Error     string             `json:"error,omitempty"`
	Contact   string             `json:"contact"`
	Online    bool               `json:"online"`
	Replaced  bool               `json:"replaced"`
	Servers   []FriendsServerDTO `json:"servers"`
	BackupMS  int64              `json:"backupMs"`
}

func (s *Service) Friends() FriendsDTO {
	client, err := s.friendsClient()
	if err != nil {
		s.friendsMu.Lock()
		defer s.friendsMu.Unlock()
		view := FriendsDTO{Error: err.Error(), Servers: []FriendsServerDTO{}}
		if s.friendsError != nil {
			view.Error = s.friendsError.Error()
		}
		return view
	}
	state := client.State()
	view := FriendsDTO{Available: true, Contact: client.Contact(), Online: state.Online, Replaced: state.Replaced, Servers: []FriendsServerDTO{}}
	if s.settings != nil {
		if saved, err := s.settings.Load(); err == nil {
			view.BackupMS = saved.FriendsBackupMS
		}
	}
	names := map[string]string{}
	for _, entry := range s.sdk.Servers().List() {
		if address, err := s.sdk.Servers().NetworkAddress(entry.Address); err == nil && entry.Alias != "" {
			names[address] = entry.Alias
		}
	}
	s.friendsMu.Lock()
	registering := s.registering
	s.friendsMu.Unlock()
	for _, server := range state.Servers {
		if server.Server == registering {
			continue // it may still refuse
		}
		view.Servers = append(view.Servers, FriendsServerDTO{Server: server, Name: names[server.Server]})
	}
	return view
}

// registerTimeout is for a server that is off and does not even refuse.
const registerTimeout = 12 * time.Second

// FriendsAddServer makes a server from the history keep the messages. A server
// that does not accept the user is not added.
func (s *Service) FriendsAddServer(address string) error {
	client, err := s.friendsClient()
	if err != nil {
		return err
	}
	server, err := s.sdk.Servers().NetworkAddress(address)
	if err != nil {
		return historyError(err)
	}
	s.shareName(client)
	s.setRegistering(server)
	defer s.setRegistering("")
	ctx, cancel := context.WithTimeout(context.Background(), registerTimeout)
	defer cancel()
	return client.Register(ctx, server)
}

func (s *Service) setRegistering(server string) {
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	s.registering = server
}

func (s *Service) FriendsRemoveServer(server string) error {
	client, err := s.friendsClient()
	if err != nil {
		return err
	}
	return client.RemoveServer(server)
}

// FriendsTakeOver returns the key from another device.
func (s *Service) FriendsTakeOver() error {
	client, err := s.friendsClient()
	if err != nil {
		return err
	}
	return client.TakeOver()
}

// FriendsContact changes the relation to a person: "add", "rename", "remove",
// "block" or "unblock".
func (s *Service) FriendsContact(action, contact, name string) error {
	client, err := s.friendsClient()
	if err != nil {
		return err
	}
	contact, name = strings.TrimSpace(contact), strings.TrimSpace(name)
	switch action {
	case "add":
		s.shareName(client)
		return client.AddContact(contact, name)
	case "rename":
		return client.RenameContact(contact, name)
	case "remove":
		return client.RemoveContact(contact)
	case "block":
		return client.Block(contact)
	case "unblock":
		return client.Unblock(contact)
	}
	return errors.New("invalid contact action")
}

// shareName makes friends see the name that the user has in voice spaces.
func (s *Service) shareName(client *friends.Client) {
	name := s.SavedDisplayName()
	if current, err := client.Name(); name == "" || err != nil || current == name {
		return
	}
	if err := client.SetName(name); err != nil {
		log.Printf("save the name for friends: %v", err)
	}
}

// FriendsOnServer returns which accounts of the current voice server belong to
// people whose contact the user knows: account ID to contact.
func (s *Service) FriendsOnServer(ctx context.Context, expected string) (map[string]string, error) {
	client, err := s.friendsClient()
	if err != nil || s.fileProxy == nil {
		return nil, err
	}
	people, err := client.Contacts()
	if err != nil || len(people) == 0 {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, operationTimeout)
	defer cancel()
	response, done, err := s.fileProxy.Request(ctx, expected, "GET", "/files/v1/people", nil, nil)
	if err != nil {
		return nil, err
	}
	defer done()
	var list struct {
		Salt   []byte            `json:"salt"`
		People map[string]string `json:"people"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<20)).Decode(&list); err != nil {
		return nil, err
	}
	links := map[string]string{}
	for _, p := range people {
		if id := list.People[friends.PersonTag(list.Salt, p.Contact)]; id != "" {
			links[id] = p.Contact
		}
	}
	return links, nil
}

// FriendsBackup asks where to save an encrypted copy of the key and the
// contacts. It returns false if the user has changed their mind.
func (s *Service) FriendsBackup(password string) (bool, error) {
	client, err := s.friendsClient()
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
	return true, s.settings.Update(func(current *clientsettings.Settings) { current.FriendsBackupMS = time.Now().UnixMilli() })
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
	return s.restoreFriends(copied, password, replace)
}

func (s *Service) restoreFriends(copied []byte, password string, replace bool) (bool, error) {
	CloseFriends(s)
	s.friendsMu.Lock()
	defer s.friendsMu.Unlock()
	err := friends.Restore(s.friendsConfig, copied, password, replace)
	if err == nil {
		return true, nil // the friends open after the restart
	}
	var opened error
	if s.friends, opened = friends.Open(s.friendsConfig); opened != nil {
		s.friends, s.friendsError = nil, opened
	}
	if errors.Is(err, friends.ErrOtherIdentity) {
		return false, errors.New("friends-other-identity")
	}
	return false, err
}

// friendsChat answers the operations of Chat.
func (s *Service) friendsChat(r ChatRequestDTO) (page ChatPageDTO, err error) {
	client, err := s.friendsClient()
	if err != nil {
		return page, err
	}
	cursor := int64(0)
	if r.Cursor != "" {
		if cursor, err = strconv.ParseInt(r.Cursor, 10, 64); err != nil || cursor < 0 {
			return page, errors.New("invalid chat cursor")
		}
	}
	names := s.friendNames(client)
	page = ChatPageDTO{UserID: names.own, LatestID: "0", ReadID: "0", Cursor: "0", Messages: []ChatMessageDTO{}, Dialogs: []ChatDialogDTO{}}
	if r.Operation != string(chat.Dialogs) && r.Kind != string(chat.Direct) {
		return page, errors.New("invalid chat target")
	}
	one := func(m friends.Message, err error) (ChatPageDTO, error) {
		if err == nil && m.Contact != r.TargetID {
			err = friends.ErrNoMessage
		}
		if err == nil {
			page.Messages = append(page.Messages, names.message(m))
		}
		return page, err
	}
	switch chat.Operation(r.Operation) {
	case chat.Dialogs:
		for _, p := range names.people {
			dialog := ChatDialogDTO{UserID: p.Contact, DisplayName: names.of(p.Contact), LatestID: "0", ReadID: "0", Unread: uint32(p.Unread), State: string(p.State)}
			if p.Last != nil {
				last := names.message(*p.Last)
				dialog.LatestID, dialog.Last = last.ID, &last
			}
			page.Dialogs = append(page.Dialogs, dialog)
		}
		return page, nil
	case chat.History:
		return names.history(client, page, r.TargetID, cursor, r.Forward)
	case chat.Changes:
		numbers, last := s.changedAfter(cursor)
		page.Cursor = strconv.FormatInt(last, 10)
		if r.Forward { // only the place where the changes start
			return page, nil
		}
		for _, number := range numbers {
			m, err := client.Message(number)
			if err != nil {
				continue // deleted since
			}
			if m.Contact == r.TargetID {
				page.Messages = append(page.Messages, names.message(m))
			}
		}
		return page, nil
	case chat.Send:
		s.shareName(client)
		ids := make([]string, len(r.AttachmentIDs))
		for i, id := range r.AttachmentIDs {
			ids[i] = strings.TrimPrefix(id, friendUploadID)
		}
		page, err = one(client.Send(r.TargetID, r.Text, ids...))
		if err == nil {
			page.Messages[0].ClientID = r.ClientID
		}
		return page, err
	case "resend":
		if err := client.Resend(cursor); err != nil {
			return page, err
		}
		return one(client.Message(cursor))
	case chat.React:
		return one(client.React(cursor, r.Text, r.Forward))
	case chat.Read:
		return page, client.MarkRead(r.TargetID)
	case chat.Delete:
		m, err := client.Message(cursor)
		if err == nil && m.Contact != r.TargetID {
			err = friends.ErrNoMessage
		}
		if err == nil {
			err = client.DeleteMessage(cursor)
		}
		if err != nil {
			return page, err
		}
		gone := names.message(m)
		gone.Deleted, gone.Text, gone.AttachmentIDs, gone.Reactions, gone.Status = true, "", nil, nil, ""
		page.Messages = append(page.Messages, gone)
		return page, nil
	}
	return page, errors.New("invalid chat operation")
}

type friendNames struct {
	own, ownName string
	people       []friends.Contact
}

func (s *Service) friendNames(client *friends.Client) friendNames {
	people, err := client.Contacts()
	if err != nil {
		log.Printf("read contacts: %v", err)
	}
	return friendNames{own: client.Contact(), ownName: s.SavedDisplayName(), people: people}
}

func (n friendNames) person(contact string) friends.Contact {
	for _, p := range n.people {
		if p.Contact == contact {
			return p
		}
	}
	return friends.Contact{Contact: contact}
}

func (n friendNames) of(contact string) string {
	p := n.person(contact)
	switch {
	case p.Name != "":
		return p.Name
	case p.SelfName != "":
		return p.SelfName
	}
	key := strings.TrimPrefix(contact, "sono:")
	return key[:min(8, len(key))] + "…"
}

func (n friendNames) message(m friends.Message) ChatMessageDTO {
	number := strconv.FormatInt(m.Number, 10)
	view := ChatMessageDTO{ID: number, Revision: "0", SenderID: m.Contact, RecipientID: n.own, ChannelID: "0", SenderName: n.of(m.Contact), Text: m.Text, SentAtMS: m.TimeMS, Status: string(m.Status)}
	if m.Type != friends.TypeText {
		view.Unknown = true
	}
	if m.Mine {
		view.SenderID, view.RecipientID, view.SenderName = n.own, m.Contact, n.ownName
	}
	for i := range m.Files {
		view.AttachmentIDs = append(view.AttachmentIDs, friendFileID(m.Number, i))
	}
	for _, r := range m.Reactions {
		count := uint16(0)
		for _, on := range []bool{r.Mine, r.Theirs} {
			if on {
				count++
			}
		}
		view.Reactions = append(view.Reactions, ChatReactionDTO{Emoji: r.Emoji, Count: count, Mine: r.Mine})
	}
	return view
}

func (n friendNames) history(client *friends.Client, page ChatPageDTO, contact string, cursor int64, forward bool) (ChatPageDTO, error) {
	var all []friends.Message
	if forward {
		for before, more := int64(0), true; more; {
			part, err := client.History(contact, before, friendsPage)
			if err != nil {
				return page, err
			}
			more = len(part) == friendsPage
			for _, m := range part {
				if m.Number <= cursor {
					more = false
					break
				}
				all, before = append(all, m), m.Number
			}
		}
	} else {
		part, err := client.History(contact, cursor, friendsPage+1)
		if err != nil {
			return page, err
		}
		page.HasMore = len(part) > friendsPage
		all = part[:min(len(part), friendsPage)]
	}
	slices.Reverse(all)
	person := n.person(contact)
	page.Unread = uint32(person.Unread)
	if person.Last != nil {
		page.LatestID = strconv.FormatInt(person.Last.Number, 10)
	}
	page.Cursor = strconv.FormatInt(cursor, 10)
	if len(all) > 0 {
		edge := all[0]
		if forward {
			edge = all[len(all)-1]
		}
		page.Cursor = strconv.FormatInt(edge.Number, 10)
	}
	if person.Unread == 0 {
		page.ReadID = page.LatestID
	}
	for _, m := range all {
		page.Messages = append(page.Messages, n.message(m))
	}
	return page, nil
}

// A file is known by its message and its place there.
func friendFileID(number int64, index int) string {
	return strconv.FormatInt(number*friends.MaxFiles+int64(index), 10)
}

func friendFile(id string) (number int64, index int, err error) {
	value, err := attachmentID(id)
	return value / friends.MaxFiles, int(value % friends.MaxFiles), err
}

// FileTaskDTO is a transfer in the window. Target.ID is an account, a channel
// or a contact.
type FileTaskDTO struct {
	ID           string        `json:"id"`
	Direction    string        `json:"direction"`
	Target       FileTargetDTO `json:"target"`
	Name         string        `json:"name"`
	Size         int64         `json:"size"`
	Offset       int64         `json:"offset"`
	AttachmentID string        `json:"attachmentId"`
	State        string        `json:"state"`
	Error        string        `json:"error,omitempty"`
}

type FileTargetDTO struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

func fileTaskDTO(t files.Task) FileTaskDTO {
	return FileTaskDTO{ID: t.ID, Direction: t.Direction, Target: FileTargetDTO{Kind: string(t.Target.Kind), ID: strconv.FormatInt(t.Target.ID, 10)}, Name: t.Name, Size: t.Size, Offset: t.Offset, AttachmentID: strconv.FormatInt(t.AttachmentID, 10), State: t.State, Error: t.Error}
}

// friendUploadID starts the attachment IDs of uploads: they have no message
// yet, and Send takes the ID of the transfer.
const friendUploadID = "upload:"

func friendTaskDTO(t friends.Transfer) FileTaskDTO {
	size := fileseal.PlainSize(t.Size) // as the user knows it, not as the server keeps it
	return FileTaskDTO{ID: t.ID, Direction: t.Direction, Target: FileTargetDTO{Kind: string(chat.Direct), ID: t.Contact}, Name: t.Name, Size: size, Offset: min(t.Offset, size), AttachmentID: friendUploadID + t.ID, State: t.State, Error: t.Error}
}

func (s *Service) friendsQueue() []FileTaskDTO {
	list := []FileTaskDTO{}
	if client, err := s.friendsClient(); err == nil {
		for _, t := range client.Transfers() {
			list = append(list, friendTaskDTO(t))
		}
	}
	return list
}

func (s *Service) friendUpload(contact, path string) (FileTaskDTO, error) {
	client, err := s.friendsClient()
	if err != nil {
		return FileTaskDTO{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	t, err := client.Upload(ctx, contact, path)
	return friendTaskDTO(t), err
}

func (s *Service) friendFiles(ids []string) ([]files.Attachment, error) {
	client, err := s.friendsClient()
	if err != nil {
		return nil, err
	}
	list := []files.Attachment{}
	for _, id := range ids {
		number, index, err := friendFile(id)
		if err != nil {
			return nil, err
		}
		m, err := client.Message(number)
		if err != nil || index >= len(m.Files) {
			continue // the window shows it as unavailable
		}
		value, _ := attachmentID(id)
		list = append(list, files.Attachment{ID: value, Name: m.Files[index].Name, Size: m.Files[index].Size})
	}
	return list, nil
}

func (s *Service) friendImage(ctx context.Context, id string) ([]byte, string, error) {
	client, err := s.friendsClient()
	if err != nil {
		return nil, "", err
	}
	if upload, ok := strings.CutPrefix(id, friendUploadID); ok {
		return client.TransferImage(ctx, upload)
	}
	number, index, err := friendFile(id)
	if err != nil {
		return nil, "", err
	}
	return client.Image(ctx, number, index)
}

func (s *Service) friendPreview(id string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	picture, _, err := s.friendImage(ctx, id)
	if err != nil {
		return "", err
	}
	var small bytes.Buffer
	if err := thumbnail.Make(&small, bytes.NewReader(picture)); err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(small.Bytes()), nil
}

func (s *Service) friendSave(id string) (FileTaskDTO, error) {
	list, err := s.friendFiles([]string{id})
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
	return s.friendDownload(id, path)
}

func (s *Service) friendDownload(id, path string) (FileTaskDTO, error) {
	client, err := s.friendsClient()
	if err != nil {
		return FileTaskDTO{}, err
	}
	number, index, err := friendFile(id)
	if err != nil {
		return FileTaskDTO{}, err
	}
	t, err := client.Download(number, index, path)
	return friendTaskDTO(t), err
}

// The server decides about the size when the upload starts.
func friendCapabilities() map[string]any {
	return map[string]any{"maxFileBytes": int64(1) << 40, "chunkBytes": fileapi.ChunkSize, "maxAttachments": friends.MaxFiles, "uploadsEnabled": true, "downloadsEnabled": true}
}

func (s *Service) finishFriendUpload(contact, stageID, name string) (FileTaskDTO, error) {
	client, err := s.friendsClient()
	if err != nil {
		return FileTaskDTO{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	t, err := client.FinishUpload(ctx, stageID, contact, name)
	if err != nil {
		return FileTaskDTO{}, err
	}
	return friendTaskDTO(t), nil
}
