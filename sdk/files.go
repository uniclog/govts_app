package sdk

import (
	"context"
	"errors"
	"strconv"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/fileapi"
	"uniclog.io/sonoryx/internal/fileops"
	"uniclog.io/sonoryx/internal/filequeue"
)

// FileTask is a queued upload or download. The queue keeps it in
// DataDir/file-queue.json and resumes it after a restart or reconnect.
//
// State is one of queued, running, paused, verifying, ready (an upload
// waiting to be sent in a message), done, cancelled, error.
type FileTask struct {
	ID           string     `json:"id"`
	Direction    string     `json:"direction"` // "upload" or "download"
	Target       ChatTarget `json:"target"`    // uploads only
	Name         string     `json:"name"`
	Path         string     `json:"path"`
	Size         int64      `json:"size"`
	Offset       int64      `json:"offset"`
	AttachmentID int64      `json:"attachmentId,string"`
	State        string     `json:"state"`
	Error        string     `json:"error,omitempty"`
	Attempts     int        `json:"attempts"`
	RetryAtMS    int64      `json:"retryAt"`
}

// FileAttachment describes a file attached to a chat message.
type FileAttachment struct {
	ID        int64      `json:"id,string"`
	UserID    int64      `json:"userId,string"`
	Target    ChatTarget `json:"target"`
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	SHA256    string     `json:"sha256"`
	MessageID int64      `json:"messageId,string"`
	Deleted   bool       `json:"deleted"`
	CreatedMS int64      `json:"created"`
}

// File task actions for ControlFile.
const (
	FilePause  = "pause"
	FileResume = "resume"
	FileCancel = "cancel"
	// FileRemove drops a done or cancelled task from the list.
	FileRemove = "remove"
)

// MaxAttachments is how many files one message carries.
const MaxAttachments = domain.MaxChatAttachments

// SafeFileName strips path parts and characters a file system rejects.
func SafeFileName(name string) string { return fileops.SafeName(name) }

func chatTargetFromDomain(kind domain.ChatKind, id int64) ChatTarget {
	switch kind {
	case domain.ChatChannel:
		return ChatTarget{Kind: ChatChannel, ID: id}
	case domain.ChatDirect:
		return ChatTarget{Kind: ChatDirect, ID: id}
	}
	return ChatTarget{}
}

func chatTargetToDomain(target ChatTarget) (domain.ChatTarget, error) {
	result := domain.ChatTarget{ID: target.ID}
	switch target.Kind {
	case ChatChannel:
		result.Kind = domain.ChatChannel
	case ChatDirect:
		result.Kind = domain.ChatDirect
	default:
		return result, errors.New("unknown chat kind")
	}
	return result, result.Validate()
}

func fileTaskFrom(t filequeue.FileTask) FileTask {
	task := FileTask{
		ID: t.ID, Direction: t.Direction, Name: t.Name, Path: t.Path, Size: t.Size, Offset: t.Offset,
		AttachmentID: t.AttachmentID, State: t.State, Error: t.Error, Attempts: t.Attempts, RetryAtMS: t.RetryAt,
	}
	if t.Direction == "upload" {
		task.Target = chatTargetFromDomain(t.Kind, t.TargetID)
	}
	return task
}

func fileTasksFrom(list []filequeue.FileTask) []FileTask {
	result := make([]FileTask, 0, len(list))
	for _, t := range list {
		result = append(result, fileTaskFrom(t))
	}
	return result
}

// Files lists the transfers of the current server and account. Read it after
// each SubscribeFiles signal; tasks of other servers wait until you return
// there.
func (c *Client) Files() []FileTask { return fileTasksFrom(c.files.List(c.ChatContext())) }

// SubscribeFiles signals when a transfer is added, advances, finishes or is
// removed; read Files after each. Signals coalesce. The channel closes when
// ctx ends, stop is called or the client closes.
func (c *Client) SubscribeFiles(ctx context.Context) (<-chan struct{}, func()) {
	changes, unsubscribe := c.files.Subscribe()
	stop := context.AfterFunc(ctx, unsubscribe)
	return changes, func() {
		stop()
		unsubscribe()
	}
}

// UploadFile queues a file for target. When its task is ready, send a
// message with its AttachmentID; SendChat and Chat then mark it done.
func (c *Client) UploadFile(target ChatTarget, path string) (FileTask, error) {
	wire, err := chatTargetToDomain(target)
	if err != nil {
		return FileTask{}, err
	}
	task, err := c.files.Add(filequeue.FileTask{Context: c.ChatContext(), Direction: "upload", Kind: wire.Kind, TargetID: wire.ID, Path: path})
	return fileTaskFrom(task), err
}

// BeginUpload starts an upload from bytes the app streams in, for sources
// without a file path (Android content:// URIs, the clipboard). Write the
// data with WriteUpload, then call FinishUpload or CancelUpload.
func (c *Client) BeginUpload(ctx context.Context) (string, error) {
	expected := c.ChatContext()
	if _, err := c.core.FileTransfers().FileCapabilities(ctx, expected); err != nil {
		return "", err
	}
	return c.files.StageCreate()
}

// WriteUpload writes data at offset of a begun upload.
func (c *Client) WriteUpload(stageID string, offset int64, data []byte) error {
	if offset < 0 {
		return errors.New("negative upload offset")
	}
	return c.files.StageWrite(stageID, offset, data)
}

// FinishUpload queues a begun upload for target under name.
func (c *Client) FinishUpload(stageID string, target ChatTarget, name string) (FileTask, error) {
	wire, err := chatTargetToDomain(target)
	if err != nil {
		return FileTask{}, err
	}
	task, err := c.files.StageFinish(stageID, filequeue.FileTask{Context: c.ChatContext(), Direction: "upload", Kind: wire.Kind, TargetID: wire.ID, Name: fileops.SafeName(name)})
	return fileTaskFrom(task), err
}

// CancelUpload discards a begun upload.
func (c *Client) CancelUpload(stageID string) error { return c.files.StageCancel(stageID) }

// DownloadFile queues the download of an attachment to path. The file
// appears at path only when complete and verified.
func (c *Client) DownloadFile(ctx context.Context, attachmentID int64, path string) (FileTask, error) {
	list, err := c.FileMetadata(ctx, attachmentID)
	if err != nil {
		return FileTask{}, err
	}
	if len(list) != 1 || list[0].Deleted {
		return FileTask{}, errors.New("attachment unavailable")
	}
	att := list[0]
	task, err := c.files.Add(filequeue.FileTask{Context: c.ChatContext(), Direction: "download", AttachmentID: att.ID, Name: att.Name, Size: att.Size, SHA256: att.SHA256, Path: path})
	return fileTaskFrom(task), err
}

// ControlFile pauses, resumes, cancels or removes a task.
func (c *Client) ControlFile(taskID, action string) error {
	switch action {
	case FilePause, FileResume, FileCancel, FileRemove:
		return c.files.Control(c.ChatContext(), taskID, action)
	}
	return errors.New("invalid transfer action")
}

// markAttached finishes the ready uploads a sent message carries.
func (c *Client) markAttached(ids []int64) {
	if len(ids) == 0 {
		return
	}
	expected := c.ChatContext()
	for _, t := range c.files.List(expected) {
		if t.Direction != "upload" || t.State != "ready" {
			continue
		}
		for _, id := range ids {
			if t.AttachmentID == id {
				_ = c.files.Control(expected, t.ID, "attached")
			}
		}
	}
}

// FileMetadata describes attachments by ID (at most 64).
func (c *Client) FileMetadata(ctx context.Context, ids ...int64) ([]FileAttachment, error) {
	if len(ids) > 64 {
		return nil, errors.New("too many attachment IDs")
	}
	text := make([]string, len(ids))
	for i, id := range ids {
		text[i] = strconv.FormatInt(id, 10)
	}
	list, err := c.core.FileTransfers().FileMetadata(ctx, c.ChatContext(), text)
	if err != nil {
		return nil, err
	}
	result := make([]FileAttachment, 0, len(list))
	for _, a := range list {
		result = append(result, fileAttachmentFrom(a))
	}
	return result, nil
}

func fileAttachmentFrom(a fileapi.FileAttachment) FileAttachment {
	return FileAttachment{
		ID: a.ID, UserID: a.UserID, Target: chatTargetFromDomain(a.Kind, a.TargetID), Name: a.Name, Size: a.Size,
		SHA256: a.SHA256, MessageID: a.MessageID, Deleted: a.Deleted, CreatedMS: a.Created,
	}
}

// FilePreview returns a JPEG thumbnail of an image attachment.
func (c *Client) FilePreview(ctx context.Context, attachmentID int64) ([]byte, error) {
	return c.core.FileTransfers().FilePreview(ctx, c.ChatContext(), strconv.FormatInt(attachmentID, 10))
}

// FileImage returns an image attachment in full (PNG, JPEG or WebP, at
// most 32 MiB) and its MIME type, checked against its size and SHA-256.
func (c *Client) FileImage(ctx context.Context, attachmentID int64) ([]byte, string, error) {
	return c.core.FileTransfers().FileOriginalImage(ctx, c.ChatContext(), strconv.FormatInt(attachmentID, 10))
}

// FileLimits returns the server's file settings (maxFileBytes and others)
// or an error when the server has file transfer turned off.
func (c *Client) FileLimits(ctx context.Context) (map[string]any, error) {
	return c.core.FileTransfers().FileCapabilities(ctx, c.ChatContext())
}
