package wailsui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/files"
)

// The frontend passes the chat context it rendered with each file call; the
// SDK views bound to it (WithContext) refuse a call once the server or
// account changed, so a request cannot land on another server.

// Wails' Windows file dialog returns an internal sentinel with this message.
// It is not exported by application, so normalize cancellation at the boundary.
func fileDialogCancelled(err error) bool {
	return err != nil && (errors.Is(err, context.Canceled) || strings.EqualFold(err.Error(), "cancelled by user"))
}

func fileTarget(kind, id string) (chat.Target, error) {
	value, err := strconv.ParseInt(id, 10, 64)
	if err != nil || value <= 0 || (kind != string(chat.Channel) && kind != string(chat.Direct)) {
		return chat.Target{}, errors.New("invalid file target")
	}
	return chat.Target{Kind: chat.Kind(kind), ID: value}, nil
}

func attachmentID(value string) (int64, error) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid attachment ID")
	}
	return id, nil
}

func (s *Service) filesIn(expected string) *files.Client { return s.sdk.Files().WithContext(expected) }

func (s *Service) FileQueue(expected string) []FileTaskDTO {
	if expected == friendsContext {
		return s.friends.Queue()
	}
	list := []FileTaskDTO{}
	for _, t := range s.filesIn(expected).List() {
		list = append(list, fileTaskDTO(t))
	}
	return list
}

// FileAttached finishes ready uploads whose message was sent; the SDK does
// it after each send, and the frontend repeats it for sends it saw complete
// before a restart.
func (s *Service) FileAttached(expected string, ids []string) error {
	if expected == friendsContext {
		return nil // done by Send
	}
	attached := make([]int64, 0, len(ids))
	for _, value := range ids {
		id, err := attachmentID(value)
		if err != nil {
			return err
		}
		attached = append(attached, id)
	}
	s.sdk.Files().MarkSent(expected, attached)
	return nil
}

func (s *Service) FileControl(expected, id, action string) error {
	if expected == friendsContext {
		client, err := s.friends.Client()
		if err != nil {
			return err
		}
		return client.ControlTransfer(id, action)
	}
	return s.filesIn(expected).Control(id, action)
}

func (s *Service) FileCapabilities(expected string) (map[string]any, error) {
	if expected == friendsContext {
		return friendchat.Capabilities(), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.filesIn(expected).Limits(ctx)
}

func (s *Service) FileAccountRights(expected, accountID string) (map[string]bool, error) {
	id, err := parseUint64(accountID, "accountId", false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Admin().WithContext(expected).FileRights(ctx, id)
}

func (s *Service) FileAdmin(expected, method, cursor string, input map[string]any) (json.RawMessage, error) {
	var page uint64
	var body json.RawMessage
	switch method {
	case "GET":
		if cursor != "" {
			var err error
			if page, err = parseUint64(cursor, "cursor", false); err != nil {
				return nil, err
			}
		}
	case "POST":
		var err error
		if body, err = json.Marshal(input); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("invalid method")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Admin().WithContext(expected).FileSettings(ctx, page, body)
}

func (s *Service) FilePick(expected, kind, targetID string) ([]FileTaskDTO, error) {
	upload := func(path string) (FileTaskDTO, error) { return s.friends.Upload(targetID, path) }
	if expected != friendsContext {
		target, err := fileTarget(kind, targetID)
		if err != nil {
			return nil, err
		}
		upload = func(path string) (FileTaskDTO, error) {
			task, err := s.filesIn(expected).Upload(target, path)
			return fileTaskDTO(task), err
		}
	}
	app := application.Get()
	if app == nil {
		return nil, errors.New("file dialog unavailable")
	}
	paths, err := app.Dialog.OpenFile().CanChooseFiles(true).PromptForMultipleSelection()
	if fileDialogCancelled(err) {
		return []FileTaskDTO{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(paths) > files.MaxAttachments {
		return nil, errors.New("maximum four attachments per message")
	}
	list := []FileTaskDTO{}
	for _, path := range paths {
		task, err := upload(path)
		if err != nil {
			return list, err
		}
		list = append(list, task)
	}
	return list, nil
}

func (s *Service) FileMetadata(expected string, ids []string) ([]files.Attachment, error) {
	if expected == friendsContext {
		return s.friends.Files(ids)
	}
	values := make([]int64, 0, len(ids))
	for _, value := range ids {
		id, err := attachmentID(value)
		if err != nil {
			return nil, err
		}
		values = append(values, id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.filesIn(expected).Metadata(ctx, values...)
}

func (s *Service) FilePreview(expected, id string) (string, error) {
	if expected == friendsContext {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		data, err := s.friends.Preview(ctx, id)
		if err != nil {
			return "", err
		}
		return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data), nil
	}
	value, err := attachmentID(id)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	data, err := s.filesIn(expected).Preview(ctx, value)
	if err != nil {
		return "", err
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data), nil
}

// The injected Wails context cancels the download when the viewer closes.
func (s *Service) FileOriginalImage(ctx context.Context, expected, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	open := func() ([]byte, string, error) { return s.friends.Image(ctx, id) }
	if expected != friendsContext {
		value, err := attachmentID(id)
		if err != nil {
			return "", err
		}
		open = func() ([]byte, string, error) { return s.filesIn(expected).Image(ctx, value) }
	}
	data, mime, err := open()
	if err != nil {
		return "", err
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// FileSave asks where to save an attachment, then queues its download. The
// SDK checks the attachment again when queueing, in case it was deleted
// while the dialog was open.
func (s *Service) FileSave(expected, id string) (FileTaskDTO, error) {
	if expected == friendsContext {
		return s.friendSave(id)
	}
	value, err := attachmentID(id)
	if err != nil {
		return FileTaskDTO{}, err
	}
	queue := s.filesIn(expected)
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	list, err := queue.Metadata(ctx, value)
	if err != nil {
		return FileTaskDTO{}, err
	}
	if len(list) != 1 || list[0].Deleted {
		return FileTaskDTO{}, errors.New("attachment unavailable")
	}
	path, err := askSavePath(list[0].Name)
	if err != nil || path == "" {
		return FileTaskDTO{}, err
	}
	ctx, cancel = context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	task, err := queue.Download(ctx, value, path)
	return fileTaskDTO(task), err
}

// askSavePath returns "" if the user has changed their mind.
func askSavePath(name string) (string, error) {
	app := application.Get()
	if app == nil {
		return "", errors.New("file dialog unavailable")
	}
	path, err := app.Dialog.SaveFile().SetFilename(files.SafeName(name)).PromptForSingleSelection()
	if fileDialogCancelled(err) {
		return "", nil
	}
	return path, err
}

// friendStage starts the IDs of staged files for friends: the calls that write
// have no chat context.
const friendStage = friendsContext + ":"

// Drop/paste data crosses the bridge in bounded chunks.
func (s *Service) FileStageCreate(expected string) (string, error) {
	if expected == friendsContext {
		client, err := s.friends.Client()
		if err != nil {
			return "", err
		}
		id, err := client.BeginUpload()
		return friendStage + id, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.filesIn(expected).BeginUpload(ctx)
}

func (s *Service) FileStageWrite(id string, offset int64, data string) error {
	if len(data) > 360000 || offset < 0 || offset > 1<<40 {
		return errors.New("invalid staged chunk")
	}
	dataBytes, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return err
	}
	if stage, ok := strings.CutPrefix(id, friendStage); ok {
		client, err := s.friends.Client()
		if err != nil {
			return err
		}
		return client.WriteUpload(stage, offset, dataBytes)
	}
	return s.sdk.Files().WriteUpload(id, offset, dataBytes)
}

func (s *Service) FileStageFinish(expected, kind, targetID, id, name string) (FileTaskDTO, error) {
	if expected == friendsContext {
		return s.friends.FinishUpload(targetID, strings.TrimPrefix(id, friendStage), name)
	}
	target, err := fileTarget(kind, targetID)
	if err != nil {
		return FileTaskDTO{}, err
	}
	task, err := s.filesIn(expected).FinishUpload(id, target, name)
	return fileTaskDTO(task), err
}

func (s *Service) FileStageCancel(id string) error {
	if stage, ok := strings.CutPrefix(id, friendStage); ok {
		client, err := s.friends.Client()
		if err != nil {
			return err
		}
		return client.CancelUpload(stage)
	}
	return s.sdk.Files().CancelUpload(id)
}
