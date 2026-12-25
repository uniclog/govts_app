package friendchat

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"

	"uniclog.io/sonoryx/internal/fileapi"
	"uniclog.io/sonoryx/internal/fileseal"
	"uniclog.io/sonoryx/internal/thumbnail"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/files"
	"uniclog.io/sonoryx/sdk/network/friends"
)

// A file is known by its message and its place there.
func fileID(number int64, index int) string {
	return strconv.FormatInt(number*friends.MaxFiles+int64(index), 10)
}

func parseFileID(id string) (number int64, index int, err error) {
	value, err := parseID(id)
	return value / friends.MaxFiles, int(value % friends.MaxFiles), err
}

// uploadID starts the attachment IDs of uploads: they have no message
// yet, and Send takes the ID of the transfer.
const uploadID = "upload:"

func taskOf(t friends.Transfer) Task {
	size := fileseal.PlainSize(t.Size) // as the user knows it, not as the server keeps it
	return Task{ID: t.ID, Direction: t.Direction, Target: Target{Kind: string(chat.Direct), ID: t.Contact}, Name: t.Name, Size: size, Offset: min(t.Offset, size), AttachmentID: uploadID + t.ID, State: t.State, Error: t.Error}
}

// Queue returns the transfers.
func (s *Chat) Queue() []Task {
	list := []Task{}
	if client, err := s.Client(); err == nil {
		for _, t := range client.Transfers() {
			list = append(list, taskOf(t))
		}
	}
	return list
}

// Upload queues a file of this computer.
func (s *Chat) Upload(contact, path string) (Task, error) {
	client, err := s.Client()
	if err != nil {
		return Task{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	t, err := client.Upload(ctx, contact, path)
	return taskOf(t), err
}

// Files describes files of messages.
func (s *Chat) Files(ids []string) ([]files.Attachment, error) {
	client, err := s.Client()
	if err != nil {
		return nil, err
	}
	list := []files.Attachment{}
	for _, id := range ids {
		number, index, err := parseFileID(id)
		if err != nil {
			return nil, err
		}
		m, err := client.Message(number)
		if err != nil || index >= len(m.Files) {
			continue // the window shows it as unavailable
		}
		value, _ := parseID(id)
		list = append(list, files.Attachment{ID: value, Name: m.Files[index].Name, Size: m.Files[index].Size})
	}
	return list, nil
}

// Image returns a picture and its MIME type.
func (s *Chat) Image(ctx context.Context, id string) ([]byte, string, error) {
	client, err := s.Client()
	if err != nil {
		return nil, "", err
	}
	if upload, ok := strings.CutPrefix(id, uploadID); ok {
		return client.TransferImage(ctx, upload)
	}
	number, index, err := parseFileID(id)
	if err != nil {
		return nil, "", err
	}
	return client.Image(ctx, number, index)
}

// Preview returns a small JPEG of a picture.
func (s *Chat) Preview(ctx context.Context, id string) ([]byte, error) {
	picture, _, err := s.Image(ctx, id)
	if err != nil {
		return nil, err
	}
	var small bytes.Buffer
	err = thumbnail.Make(&small, bytes.NewReader(picture))
	return small.Bytes(), err
}

// Download saves a file of a message at path.
func (s *Chat) Download(id, path string) (Task, error) {
	client, err := s.Client()
	if err != nil {
		return Task{}, err
	}
	number, index, err := parseFileID(id)
	if err != nil {
		return Task{}, err
	}
	t, err := client.Download(number, index, path)
	return taskOf(t), err
}

// Read decrypts a file of a message into w. After an error what is written may
// not be used.
func (s *Chat) Read(ctx context.Context, id string, w io.Writer) error {
	client, err := s.Client()
	if err != nil {
		return err
	}
	number, index, err := parseFileID(id)
	if err != nil {
		return err
	}
	return client.ReadFile(ctx, number, index, w)
}

// The server decides about the size when the upload starts.
func Capabilities() map[string]any {
	return map[string]any{"maxFileBytes": int64(1) << 40, "chunkBytes": fileapi.ChunkSize, "maxAttachments": friends.MaxFiles, "uploadsEnabled": true, "downloadsEnabled": true}
}

// FinishUpload queues what was written after BeginUpload.
func (s *Chat) FinishUpload(contact, stageID, name string) (Task, error) {
	client, err := s.Client()
	if err != nil {
		return Task{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	t, err := client.FinishUpload(ctx, stageID, contact, name)
	if err != nil {
		return Task{}, err
	}
	return taskOf(t), nil
}

func parseID(text string) (int64, error) {
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid attachment ID")
	}
	return id, nil
}
