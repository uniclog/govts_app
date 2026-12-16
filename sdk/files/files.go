// Package files is the file transfer of a Sonoryx client: a queue of
// uploads and downloads that survives restarts, attachment metadata and
// image previews. Get it from sdk.Client.Files.
package files

import (
	"context"
	"errors"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/fileapi"
	"uniclog.io/sonoryx/internal/fileops"
	"uniclog.io/sonoryx/internal/filequeue"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/internal/wire"
)

// Task is a queued upload or download. The queue keeps it in
// DataDir/file-queue.json and resumes it after a restart or reconnect.
//
// State is one of queued, running, paused, verifying, ready (an upload
// waiting to be sent in a message), done, cancelled, error.
type Task struct {
	ID           string      `json:"id"`
	Direction    string      `json:"direction"` // "upload" or "download"
	Target       chat.Target `json:"target"`    // uploads only
	Name         string      `json:"name"`
	Path         string      `json:"path"`
	Size         int64       `json:"size"`
	Offset       int64       `json:"offset"`
	AttachmentID int64       `json:"attachmentId,string"`
	State        string      `json:"state"`
	Error        string      `json:"error,omitempty"`
	Attempts     int         `json:"attempts"`
	RetryAtMS    int64       `json:"retryAt"`
}

// Attachment describes a file attached to a chat message.
type Attachment struct {
	ID        int64       `json:"id,string"`
	UserID    int64       `json:"userId,string"`
	Target    chat.Target `json:"target"`
	Name      string      `json:"name"`
	Size      int64       `json:"size"`
	SHA256    string      `json:"sha256"`
	MessageID int64       `json:"messageId,string"`
	Deleted   bool        `json:"deleted"`
	CreatedMS int64       `json:"created"`
}

// Task actions for Control.
const (
	Pause  = "pause"
	Resume = "resume"
	Cancel = "cancel"
	// Remove drops a done or cancelled task from the list.
	Remove = "remove"
)

// MaxAttachments is how many files one message carries.
const MaxAttachments = domain.MaxChatAttachments

// maxMetadataIDs bounds one Metadata request.
const maxMetadataIDs = 64

// SafeName strips path parts and characters a file system rejects.
func SafeName(name string) string { return fileops.SafeName(name) }

// Client queues transfers for the connection of an sdk.Client. Every call
// works on the current server and account; tasks of others wait until the
// client returns there.
type Client struct {
	core  *clientcore.App
	queue *filequeue.FileQueue
	// pinned, when set, is the chat context every call must match.
	pinned *string
}

// New is for package sdk.
func New(core *clientcore.App, queue *filequeue.FileQueue) *Client {
	return &Client{core: core, queue: queue}
}

// WithContext returns a view of the client bound to expected, a
// chat.Client.Context value read earlier: calls that reach the server or
// add a task fail once the server or account differs, and List and Control
// see only that context's tasks. An app that caches by context uses it, so
// a call made just before a reconnect elsewhere cannot touch the new server.
func (c *Client) WithContext(expected string) *Client {
	view := *c
	view.pinned = &expected
	return &view
}

func (c *Client) context() string {
	if c.pinned != nil {
		return *c.pinned
	}
	return c.core.AccountChatContext()
}

func target(t chat.Target) (domain.ChatTarget, error) {
	return wire.ChatTarget(string(t.Kind), t.ID)
}

func taskFrom(t filequeue.FileTask) Task {
	task := Task{
		ID: t.ID, Direction: t.Direction, Name: t.Name, Path: t.Path, Size: t.Size, Offset: t.Offset,
		AttachmentID: t.AttachmentID, State: t.State, Error: t.Error, Attempts: t.Attempts, RetryAtMS: t.RetryAt,
	}
	if t.Direction == "upload" {
		task.Target = chat.Target{Kind: chat.Kind(wire.ChatKind(t.Kind)), ID: t.TargetID}
	}
	return task
}

// List returns the transfers of the current server and account. Read it
// after each Subscribe signal.
func (c *Client) List() []Task {
	list := c.queue.List(c.context())
	result := make([]Task, 0, len(list))
	for _, t := range list {
		result = append(result, taskFrom(t))
	}
	return result
}

// Subscribe signals when a transfer is added, advances, finishes or is
// removed; read List after each. Signals coalesce. The channel closes when
// ctx ends, stop is called or the client closes.
func (c *Client) Subscribe(ctx context.Context) (<-chan struct{}, func()) {
	changes, unsubscribe := c.queue.Subscribe()
	stop := context.AfterFunc(ctx, unsubscribe)
	return changes, func() {
		stop()
		unsubscribe()
	}
}

// Upload queues a file for to. When its task is ready, send a message with
// its AttachmentID; chat.Client.Send then marks it done.
func (c *Client) Upload(to chat.Target, path string) (Task, error) {
	destination, err := target(to)
	if err != nil {
		return Task{}, err
	}
	task, err := c.queue.Add(filequeue.FileTask{Context: c.context(), Direction: "upload", Kind: destination.Kind, TargetID: destination.ID, Path: path})
	return taskFrom(task), err
}

// BeginUpload starts an upload from bytes the app streams in, for sources
// without a file path (Android content:// URIs, the clipboard). Write the
// data with WriteUpload, then call FinishUpload or CancelUpload.
func (c *Client) BeginUpload(ctx context.Context) (string, error) {
	if _, err := c.Limits(ctx); err != nil {
		return "", err
	}
	return c.queue.StageCreate()
}

// WriteUpload writes data at offset of a begun upload.
func (c *Client) WriteUpload(stageID string, offset int64, data []byte) error {
	if offset < 0 {
		return errors.New("negative upload offset")
	}
	return c.queue.StageWrite(stageID, offset, data)
}

// FinishUpload queues a begun upload for to under name.
func (c *Client) FinishUpload(stageID string, to chat.Target, name string) (Task, error) {
	destination, err := target(to)
	if err != nil {
		return Task{}, err
	}
	task, err := c.queue.StageFinish(stageID, filequeue.FileTask{Context: c.context(), Direction: "upload", Kind: destination.Kind, TargetID: destination.ID, Name: fileops.SafeName(name)})
	return taskFrom(task), err
}

// CancelUpload discards a begun upload.
func (c *Client) CancelUpload(stageID string) error { return c.queue.StageCancel(stageID) }

// Download queues the download of an attachment to path. The file appears
// at path only when complete and verified.
func (c *Client) Download(ctx context.Context, attachmentID int64, path string) (Task, error) {
	expected := c.context()
	list, err := c.core.FileTransfers().FileMetadata(ctx, expected, []string{wire.FormatSignedID(attachmentID)})
	if err != nil {
		return Task{}, err
	}
	if len(list) != 1 || list[0].Deleted {
		return Task{}, errors.New("attachment unavailable")
	}
	att := list[0]
	task, err := c.queue.Add(filequeue.FileTask{Context: expected, Direction: "download", AttachmentID: att.ID, Name: att.Name, Size: att.Size, SHA256: att.SHA256, Path: path})
	return taskFrom(task), err
}

// Control pauses, resumes, cancels or removes a task.
func (c *Client) Control(taskID, action string) error {
	switch action {
	case Pause, Resume, Cancel, Remove:
		return c.queue.Control(c.context(), taskID, action)
	}
	return errors.New("invalid transfer action")
}

// MarkSent finishes the ready uploads a message sent in context carries.
// chat.Client calls it after a send.
func (c *Client) MarkSent(context string, attachmentIDs []int64) {
	for _, t := range c.queue.List(context) {
		if t.Direction != "upload" || t.State != "ready" {
			continue
		}
		for _, id := range attachmentIDs {
			if t.AttachmentID == id {
				_ = c.queue.Control(context, t.ID, "attached")
				break
			}
		}
	}
}

// Metadata describes attachments by ID (at most 64).
func (c *Client) Metadata(ctx context.Context, ids ...int64) ([]Attachment, error) {
	if len(ids) > maxMetadataIDs {
		return nil, errors.New("too many attachment IDs")
	}
	text := make([]string, len(ids))
	for i, id := range ids {
		text[i] = wire.FormatSignedID(id)
	}
	list, err := c.core.FileTransfers().FileMetadata(ctx, c.context(), text)
	if err != nil {
		return nil, err
	}
	result := make([]Attachment, 0, len(list))
	for _, a := range list {
		result = append(result, attachmentFrom(a))
	}
	return result, nil
}

func attachmentFrom(a fileapi.FileAttachment) Attachment {
	return Attachment{
		ID: a.ID, UserID: a.UserID, Target: chat.Target{Kind: chat.Kind(wire.ChatKind(a.Kind)), ID: a.TargetID}, Name: a.Name, Size: a.Size,
		SHA256: a.SHA256, MessageID: a.MessageID, Deleted: a.Deleted, CreatedMS: a.Created,
	}
}

// Preview returns a JPEG thumbnail of an image attachment.
func (c *Client) Preview(ctx context.Context, attachmentID int64) ([]byte, error) {
	return c.core.FileTransfers().FilePreview(ctx, c.context(), wire.FormatSignedID(attachmentID))
}

// Image returns an image attachment in full (PNG, JPEG or WebP, at most
// 32 MiB) and its MIME type, checked against its size and SHA-256.
func (c *Client) Image(ctx context.Context, attachmentID int64) ([]byte, string, error) {
	return c.core.FileTransfers().FileOriginalImage(ctx, c.context(), wire.FormatSignedID(attachmentID))
}

// Limits returns the server's file settings (maxFileBytes and others), or
// an error when the server has file transfer turned off.
func (c *Client) Limits(ctx context.Context) (map[string]any, error) {
	return c.core.FileTransfers().FileCapabilities(ctx, c.context())
}
