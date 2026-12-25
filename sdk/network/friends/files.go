package friends

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/fileclient"
	"uniclog.io/sonoryx/internal/fileops"
	"uniclog.io/sonoryx/internal/filequeue"
	"uniclog.io/sonoryx/internal/fileseal"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
	"uniclog.io/sonoryx/internal/protocol"
)

const fileTimeout = 10 * time.Second

// MaxFiles is how many files one message carries.
const MaxFiles = network.MaxFiles

var (
	// ErrOffline: none of the user's servers works now.
	ErrOffline = client.ErrOffline
	// ErrNotReady: a file of the message is not uploaded yet.
	ErrNotReady = errors.New("a file is not uploaded yet")
	// ErrNoFile: the message has no such file.
	ErrNoFile = errors.New("the message has no such file")
)

// File is a file in a message. It is encrypted on the device of the sender
// and kept on their server, with the rights and the quota of their account.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Reaction is an emoji on a message and who has put it.
type Reaction struct {
	Emoji  string `json:"emoji"`
	Mine   bool   `json:"mine"`
	Theirs bool   `json:"theirs"`
}

// Transfer is an upload or a download. It survives a restart.
//
// State is one of queued, running, paused, verifying, ready (an upload that
// waits for Send), done, cancelled, error.
type Transfer struct {
	ID        string `json:"id"`
	Direction string `json:"direction"` // "upload" or "download"
	Contact   string `json:"contact"`
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"` // downloads only
	// Size and Offset are of the encrypted file, which is a little longer.
	Size   int64  `json:"size"`
	Offset int64  `json:"offset"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
}

// The context of a transfer in the queue leads to its server: "home|key" for
// uploads, "file|key|address|pin|hash" and "own|…" for files in messages.
const (
	contextHome = "home"
	contextFile = "file"
	contextOwn  = "own"
)

func (c *Client) openFiles(dataDir string) {
	c.transfers = fileclient.New(c.fileSession)
	c.queue = filequeue.New(c.transfers, filepath.Join(dataDir, "friends-files"))
	changes, _ := c.queue.Subscribe()
	go func() {
		for range changes { // closed with the queue
			c.core.TellFiles()
		}
	}()
}

func (c *Client) fileSession(expected string) (fileclient.Session, error) {
	parts := strings.Split(expected, "|")
	var server network.ID
	if len(parts) < 2 || server.UnmarshalText([]byte(parts[1])) != nil {
		return fileclient.Session{}, errors.New("wrong file context")
	}
	host, connected := c.core.Connected(server)
	switch {
	case parts[0] == contextHome && len(parts) == 2:
		if !connected {
			return fileclient.Session{}, ErrOffline
		}
		return fileclient.Session{Context: c.core.Context(), Host: host, Access: func(ctx context.Context) (protocol.FileAccess, uint64, error) {
			opened, err := c.core.OpenFiles(ctx, server)
			a := opened.Access
			return protocol.FileAccess{Port: a.Port, Fingerprint: a.Fingerprint, Credential: a.Credential}, a.Session, err
		}}, nil
	case (parts[0] == contextFile || parts[0] == contextOwn) && len(parts) == 5:
		other, port, err := net.SplitHostPort(parts[2])
		if err != nil {
			return fileclient.Session{}, err
		}
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return fileclient.Session{}, err
		}
		public := false
		if !connected {
			// The friend has chosen this address: it must not lead into the
			// user's own network.
			host, public = other, parts[0] == contextFile && !c.local
		}
		access := protocol.FileAccess{Port: uint16(number), Fingerprint: parts[3], Credential: parts[4]}
		return fileclient.Session{Context: c.core.Context(), Host: host, Public: public, Access: func(context.Context) (protocol.FileAccess, uint64, error) { return access, 0, nil }}, nil
	}
	return fileclient.Session{}, errors.New("wrong file context")
}

func homeContext(server network.ID) string {
	text, _ := server.MarshalText()
	return contextHome + "|" + string(text)
}

func fileContext(f network.File, mine bool) string {
	kind, server := contextFile, strings.TrimPrefix(homeContext(f.Server), contextHome)
	if mine {
		kind = contextOwn
	}
	return kind + server + "|" + f.Addr + "|" + f.Pin + "|" + f.SHA256
}

// upload describes the upload of a file for a friend.
func (c *Client) upload(ctx context.Context, contact string) (task filequeue.FileTask, err error) {
	key, err := network.ParseContact(contact)
	if err != nil {
		return task, err
	}
	if friend, err := c.core.IsFriend(key); err != nil || !friend {
		return task, errors.Join(err, ErrNoContact)
	}
	opened, err := c.core.OpenFiles(ctx, network.ID{})
	if err != nil {
		return task, err
	}
	// A file addressed to its owner is for friends.
	return filequeue.FileTask{Context: homeContext(opened.Server), Direction: "upload", Kind: domain.ChatDirect, TargetID: opened.Access.Account, Peer: network.FormatContact(key)}, nil
}

// Upload encrypts a file for a friend and queues its upload to the user's
// server. When the transfer is ready, give its ID to Send.
func (c *Client) Upload(ctx context.Context, contact, path string) (Transfer, error) {
	task, err := c.upload(ctx, contact)
	if err != nil {
		return Transfer{}, err
	}
	task, err = c.queue.AddSealed(path, task)
	return transferFrom(task), err
}

// BeginUpload starts an upload from bytes, for sources without a path. Write
// them with WriteUpload, then call FinishUpload or CancelUpload.
func (c *Client) BeginUpload() (string, error) { return c.queue.StageCreate() }

func (c *Client) WriteUpload(stageID string, offset int64, data []byte) error {
	if offset < 0 {
		return errors.New("negative upload offset")
	}
	return c.queue.StageWrite(stageID, offset, data)
}

// FinishUpload does with the written bytes what Upload does with a file.
func (c *Client) FinishUpload(ctx context.Context, stageID, contact, name string) (Transfer, error) {
	task, err := c.upload(ctx, contact)
	if err != nil {
		return Transfer{}, err
	}
	task.Name = fileops.SafeName(name)
	task, err = c.queue.FinishSealed(stageID, task)
	return transferFrom(task), err
}

func (c *Client) CancelUpload(stageID string) error { return c.queue.StageCancel(stageID) }

// Transfers returns all uploads and downloads. Read it after EventFiles.
func (c *Client) Transfers() []Transfer {
	all := []Transfer{}
	for _, t := range c.queue.All() {
		all = append(all, transferFrom(t))
	}
	return all
}

// ControlTransfer does what files.Client.Control does: "pause", "resume",
// "cancel" or "remove".
func (c *Client) ControlTransfer(id, action string) error {
	switch action {
	case "pause", "resume", "cancel", "remove":
	default:
		return errors.New("invalid transfer action")
	}
	for _, t := range c.queue.All() {
		if t.ID == id {
			return c.queue.Control(t.Context, id, action)
		}
	}
	return errors.New("transfer not found")
}

func transferFrom(t filequeue.FileTask) Transfer {
	view := Transfer{ID: t.ID, Direction: t.Direction, Contact: t.Peer, Name: t.Name, Size: t.Size, Offset: t.Offset, State: t.State, Error: t.Error}
	if t.Direction == "download" {
		view.Path = t.Path
	}
	return view
}

// readyFiles returns what a message says about its files.
func (c *Client) readyFiles(contact string, ids []string) (files []network.File, err error) {
	if len(ids) == 0 {
		return nil, nil
	}
	tasks := map[string]filequeue.FileTask{}
	for _, t := range c.queue.All() {
		tasks[t.ID] = t
	}
	for _, id := range ids {
		t, ok := tasks[id]
		if !ok || t.Direction != "upload" || t.State != "ready" || t.Peer != contact {
			return nil, ErrNotReady
		}
		var server network.ID
		if err := server.UnmarshalText([]byte(strings.TrimPrefix(t.Context, contextHome+"|"))); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(c.core.Context(), fileTimeout)
		opened, err := c.core.OpenFiles(ctx, server)
		cancel()
		if err != nil {
			return nil, err
		}
		files = append(files, network.File{
			Server: server, Addr: net.JoinHostPort(opened.Outside, strconv.Itoa(int(opened.Access.Port))), Pin: opened.Access.Fingerprint,
			ID: t.AttachmentID, SHA256: t.SHA256, Key: t.Secret, Name: t.Name, Size: fileseal.PlainSize(t.Size),
		})
	}
	return files, nil
}

func (c *Client) markSent(ids []string) {
	for _, t := range c.queue.All() {
		for _, id := range ids {
			if t.ID == id {
				_ = c.queue.Control(t.Context, id, "attached")
			}
		}
	}
}

func (c *Client) file(number int64, index int) (f network.File, expected, contact string, err error) {
	note, err := c.core.Note(number)
	if err != nil {
		return f, "", "", err
	}
	if index < 0 || index >= len(note.Files) {
		return f, "", "", ErrNoFile
	}
	// A stranger must not learn the address of the user by a download.
	if friend, err := c.core.IsFriend(note.Peer); err != nil || !friend && !note.Mine {
		return f, "", "", errors.Join(err, ErrNoContact)
	}
	f = note.Files[index]
	return f, fileContext(f, note.Mine), network.FormatContact(note.Peer), nil
}

// Download queues a file of a message, by its place in Message.Files. The
// file appears at path when it is whole, decrypted and checked.
func (c *Client) Download(number int64, index int, path string) (Transfer, error) {
	f, expected, contact, err := c.file(number, index)
	if err != nil {
		return Transfer{}, err
	}
	task, err := c.queue.Add(filequeue.FileTask{Context: expected, Direction: "download", AttachmentID: f.ID, Name: f.Name, SHA256: f.SHA256, Path: path, Secret: f.Key, Peer: contact})
	return transferFrom(task), err
}

// TransferImage returns the picture of an upload that waits for Send.
func (c *Client) TransferImage(ctx context.Context, id string) ([]byte, string, error) {
	for _, t := range c.queue.All() {
		if t.ID == id && t.Direction == "upload" && t.State == "ready" {
			return c.image(ctx, t.Context, t.AttachmentID, t.Secret)
		}
	}
	return nil, "", ErrNotReady
}

// Image returns a picture of a message (PNG, JPEG or WebP, at most 32 MiB)
// and its MIME type.
func (c *Client) Image(ctx context.Context, number int64, index int) ([]byte, string, error) {
	f, expected, _, err := c.file(number, index)
	if err != nil {
		return nil, "", err
	}
	return c.image(ctx, expected, f.ID, f.Key)
}

func (c *Client) image(ctx context.Context, expected string, id int64, key []byte) ([]byte, string, error) {
	sealed, err := c.transfers.ReadAttachment(ctx, expected, strconv.FormatInt(id, 10), fileclient.MaxImageBytes)
	if err != nil {
		return nil, "", err
	}
	var plain bytes.Buffer
	if err := fileseal.Open(&plain, bytes.NewReader(sealed), key); err != nil {
		return nil, "", err
	}
	mime, err := fileclient.ImageType(plain.Bytes())
	return plain.Bytes(), mime, err
}

// React puts an emoji of the voice space's chat on a message or takes the
// user's own one back.
func (c *Client) React(number int64, emoji string, on bool) (Message, error) {
	note, err := c.core.React(number, emoji, on)
	return messageFrom(note), err
}

// readPart is how much of a file is asked for at once: a request has a time
// limit, and the server limits the speed.
const readPart = 4 << 20

// ReadFile decrypts a file of a message into w, for places without a path.
// After an error what is written may not be used.
func (c *Client) ReadFile(ctx context.Context, number int64, index int, w io.Writer) error {
	f, expected, _, err := c.file(number, index)
	if err != nil {
		return err
	}
	list, err := c.transfers.FileMetadata(ctx, expected, []string{strconv.FormatInt(f.ID, 10)})
	if err != nil {
		return err
	}
	if len(list) != 1 || list[0].Deleted || list[0].SHA256 != f.SHA256 {
		return ErrNoFile
	}
	ctx, cancel := context.WithCancel(ctx)
	source, parts := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		size := list[0].Size
		for offset := int64(0); offset < size; {
			n, err := c.transfers.ReadRange(ctx, expected, f.ID, offset, min(offset+readPart, size)-1, size, f.SHA256, parts)
			if err != nil {
				parts.CloseWithError(err)
				return
			}
			offset += n
		}
		parts.Close()
	}()
	err = fileseal.Open(w, source, f.Key)
	source.Close()
	cancel()
	<-done
	return err
}
