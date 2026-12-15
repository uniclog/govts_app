package sonoryx

import (
	"encoding/json"
	"errors"
	"strconv"

	"uniclog.io/sonoryx/sdk/chat"
)

// Files run in the background and survive reconnects. Listener.OnFilesChanged
// reports their progress (or poll Files); task states are as in
// files.Task.State.

func parseInt(value string) (int64, error) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("ID must be a positive decimal number")
	}
	return id, nil
}

func chatTarget(kind, targetID string) (chat.Target, error) {
	id, err := parseInt(targetID)
	if err != nil {
		return chat.Target{}, err
	}
	return chat.Target{Kind: chat.Kind(kind), ID: id}, nil
}

// Files returns the transfers of this server and account, []files.Task,
// as JSON.
func (c *Client) Files() string { return toJSON(c.sdk.Files().List()) }

// UploadFile queues a file at path for a channel ("channel") or a user
// ("direct") and returns its files.Task as JSON.
func (c *Client) UploadFile(kind, targetID, path string) (string, error) {
	target, err := chatTarget(kind, targetID)
	if err != nil {
		return "", err
	}
	task, err := c.sdk.Files().Upload(target, path)
	if err != nil {
		return "", err
	}
	return toJSON(task), nil
}

// BeginUpload starts an upload from bytes, for sources without a path
// (Android content:// URIs, iOS photo picker). Send the data in pieces with
// WriteUpload, then FinishUpload or CancelUpload. Returns the stage ID.
func (c *Client) BeginUpload() (string, error) {
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Files().BeginUpload(ctx)
}

// WriteUpload stores data at offset of a begun upload.
func (c *Client) WriteUpload(stageID string, offset int64, data []byte) error {
	return c.sdk.Files().WriteUpload(stageID, offset, data)
}

// FinishUpload queues a begun upload under name and returns its
// files.Task as JSON.
func (c *Client) FinishUpload(stageID, kind, targetID, name string) (string, error) {
	target, err := chatTarget(kind, targetID)
	if err != nil {
		return "", err
	}
	task, err := c.sdk.Files().FinishUpload(stageID, target, name)
	if err != nil {
		return "", err
	}
	return toJSON(task), nil
}

func (c *Client) CancelUpload(stageID string) error { return c.sdk.Files().CancelUpload(stageID) }

// DownloadFile queues an attachment for saving at path and returns its
// files.Task as JSON.
func (c *Client) DownloadFile(attachmentID, path string) (string, error) {
	id, err := parseInt(attachmentID)
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	task, err := c.sdk.Files().Download(ctx, id, path)
	if err != nil {
		return "", err
	}
	return toJSON(task), nil
}

// ControlFile pauses, resumes, cancels or removes a task: "pause",
// "resume", "cancel" or "remove".
func (c *Client) ControlFile(taskID, action string) error {
	return c.sdk.Files().Control(taskID, action)
}

// FileMetadata takes a JSON array of attachment IDs (strings) and returns
// []files.Attachment as JSON.
func (c *Client) FileMetadata(idsJSON string) (string, error) {
	var raw []string
	if err := json.Unmarshal([]byte(idsJSON), &raw); err != nil {
		return "", err
	}
	ids := make([]int64, 0, len(raw))
	for _, value := range raw {
		id, err := parseInt(value)
		if err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	ctx, cancel := timeout()
	defer cancel()
	list, err := c.sdk.Files().Metadata(ctx, ids...)
	if err != nil {
		return "", err
	}
	return toJSON(list), nil
}

// FilePreview returns the server's small preview of an image attachment.
func (c *Client) FilePreview(attachmentID string) ([]byte, error) {
	id, err := parseInt(attachmentID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Files().Preview(ctx, id)
}

// FileImage returns an image attachment in full, checked against its hash
// (at most 32 MiB; PNG, JPEG or WebP).
func (c *Client) FileImage(attachmentID string) ([]byte, error) {
	id, err := parseInt(attachmentID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := timeout()
	defer cancel()
	data, _, err := c.sdk.Files().Image(ctx, id)
	return data, err
}

// FileLimits returns the server's file limits as JSON.
func (c *Client) FileLimits() (string, error) {
	ctx, cancel := timeout()
	defer cancel()
	limits, err := c.sdk.Files().Limits(ctx)
	if err != nil {
		return "", err
	}
	return toJSON(limits), nil
}

// SendChatWithFiles sends text and attachments (a JSON array of attachment
// IDs as strings) and returns the chat.Page as JSON.
func (c *Client) SendChatWithFiles(kind, targetID, text, attachmentIDsJSON string) (string, error) {
	target, err := chatTarget(kind, targetID)
	if err != nil {
		return "", err
	}
	var raw []string
	if err := json.Unmarshal([]byte(attachmentIDsJSON), &raw); err != nil {
		return "", err
	}
	ids := make([]int64, 0, len(raw))
	for _, value := range raw {
		id, err := parseInt(value)
		if err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	ctx, cancel := timeout()
	defer cancel()
	page, err := c.sdk.Chat().Send(ctx, target, text, ids...)
	if err != nil {
		return "", err
	}
	return toJSON(page), nil
}
