package webapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/admin"
)

type channelSettings struct {
	ParentID     string `json:"parentId"`
	Position     uint32 `json:"position"`
	MaxUsers     uint32 `json:"maxUsers"`
	MinJoinLevel uint16 `json:"minJoinLevel"`
	Bitrate      uint32 `json:"bitrate"`
	Application  string `json:"application"`
	Name         string `json:"name"`
	Topic        string `json:"topic"`
	Description  string `json:"description"`
}

type adminAccount struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	JoinLevel   uint16 `json:"joinLevel"`
	Permissions uint8  `json:"permissions"`
	Owner       bool   `json:"owner"`
	Online      bool   `json:"online"`
	Banned      bool   `json:"banned"`
	Reason      string `json:"reason"`
}

type auditEvent struct {
	ID           string `json:"id"`
	At           int64  `json:"at"`
	Actor        string `json:"actor"`
	Action       string `json:"action"`
	TargetUserID string `json:"targetUserId"`
	Detail       string `json:"detail"`
}

type adminInput struct {
	Operation  string           `json:"operation"`
	Cursor     string           `json:"cursor"`
	ID         string           `json:"id"`
	Permission uint8            `json:"permission"`
	Enabled    bool             `json:"enabled"`
	Level      uint16           `json:"level"`
	Reason     string           `json:"reason"`
	Password   string           `json:"password"`
	Channel    *channelSettings `json:"channel"`
}

type adminResult struct {
	Accounts []adminAccount `json:"accounts,omitempty"`
	Audit    []auditEvent   `json:"audit,omitempty"`
	Next     string         `json:"next"`
}

// canAdminister reports whether the viewer may open the administration panel.
func canAdminister(state sdk.State) bool {
	return state.Permissions&(admin.PermissionAdmin|admin.PermissionOwner) != 0
}

func (h *handler) admin(w http.ResponseWriter, r *http.Request) {
	if !h.origin(w, r) {
		return
	}
	s := h.require(w, r)
	if s == nil {
		return
	}
	if !canAdminister(s.Client.State()) {
		fail(w, http.StatusForbidden, "Нет прав администрирования")
		return
	}
	var input adminInput
	if !readJSON(w, r, 8192, &input) {
		return
	}
	run, known := administration(s.Client.Admin(), input)
	if !known {
		fail(w, http.StatusBadRequest, "Неизвестная операция")
		return
	}
	if run == nil {
		fail(w, http.StatusBadRequest, "Некорректные параметры")
		return
	}
	result, err := run(r.Context())
	if err != nil {
		if message, ok := sdk.ServerErrorMessage(err); ok {
			fail(w, http.StatusConflict, message)
		} else {
			fail(w, http.StatusBadRequest, "Не удалось выполнить операцию")
		}
		return
	}
	jsonReply(w, http.StatusOK, result)
}

// administration turns a page request into an SDK call. It reports an unknown
// operation with known false and invalid parameters with a nil call.
func administration(client *admin.Client, input adminInput) (func(context.Context) (adminResult, error), bool) {
	cursor, cursorErr := parseAdminID(input.Cursor)
	id, idErr := parseAdminID(input.ID)
	var channel admin.Channel
	var channelErr error
	if input.Channel != nil {
		channel, channelErr = adminChannel(*input.Channel)
	}
	valid := cursorErr == nil && idErr == nil && channelErr == nil &&
		(input.Password == "" || input.Operation == "set-server-password")
	account := func(call func(context.Context) (admin.Account, error)) func(context.Context) (adminResult, error) {
		return func(ctx context.Context) (adminResult, error) {
			value, err := call(ctx)
			return adminResult{Accounts: []adminAccount{accountView(value)}, Next: "0"}, err
		}
	}
	done := func(call func(context.Context) error) func(context.Context) (adminResult, error) {
		return func(ctx context.Context) (adminResult, error) { return adminResult{Next: "0"}, call(ctx) }
	}
	var run func(context.Context) (adminResult, error)
	switch input.Operation {
	case "accounts":
		run = func(ctx context.Context) (adminResult, error) {
			page, err := client.Accounts(ctx, cursor)
			result := adminResult{Next: decimal(page.Next)}
			for _, value := range page.Accounts {
				result.Accounts = append(result.Accounts, accountView(value))
			}
			return result, err
		}
	case "audit":
		run = func(ctx context.Context) (adminResult, error) {
			page, err := client.Audit(ctx, cursor)
			result := adminResult{Next: decimal(page.Next)}
			for _, event := range page.Entries {
				result.Audit = append(result.Audit, auditEvent{ID: decimal(event.ID), At: event.HappenedAtMS, Actor: event.Actor,
					Action: event.Action, TargetUserID: decimal(event.TargetUserID), Detail: event.Detail})
			}
			return result, err
		}
	case "permission":
		run = account(func(ctx context.Context) (admin.Account, error) {
			return client.SetPermission(ctx, id, input.Permission, input.Enabled)
		})
	case "join-level":
		run = account(func(ctx context.Context) (admin.Account, error) { return client.SetJoinLevel(ctx, id, input.Level) })
	case "ban":
		run = account(func(ctx context.Context) (admin.Account, error) {
			return client.SetBan(ctx, id, input.Enabled, input.Reason)
		})
	case "delete-account":
		run = done(func(ctx context.Context) error { return client.DeleteAccount(ctx, id) })
	case "create-channel":
		valid = valid && input.Channel != nil
		run = func(ctx context.Context) (adminResult, error) {
			created, err := client.CreateChannel(ctx, channel)
			return adminResult{Next: decimal(created)}, err
		}
	case "update-channel":
		valid = valid && input.Channel != nil
		run = done(func(ctx context.Context) error { return client.UpdateChannel(ctx, id, channel) })
	case "delete-channel":
		run = done(func(ctx context.Context) error { return client.DeleteChannel(ctx, id) })
	case "channel-join-level":
		run = done(func(ctx context.Context) error { return client.SetChannelJoinLevel(ctx, id, input.Level) })
	case "server-password":
		// next is "1" while a password protects the server; the password
		// itself is never returned.
		run = func(ctx context.Context) (adminResult, error) {
			protected, err := client.ServerPassword(ctx)
			result := adminResult{Next: "0"}
			if protected {
				result.Next = "1"
			}
			return result, err
		}
	case "set-server-password":
		run = done(func(ctx context.Context) error { return client.SetServerPassword(ctx, input.Password) })
	default:
		return nil, false
	}
	if !valid {
		return nil, true
	}
	return run, true
}

func adminChannel(input channelSettings) (admin.Channel, error) {
	parent, err := parseAdminID(input.ParentID)
	if err != nil || (input.Application != admin.ChannelVoice && input.Application != admin.ChannelMusic) {
		return admin.Channel{}, errCommand
	}
	return admin.Channel{ParentID: parent, Name: input.Name, Topic: input.Topic, Description: input.Description,
		Position: input.Position, MaxUsers: input.MaxUsers, MinJoinLevel: input.MinJoinLevel,
		Bitrate: input.Bitrate, Application: input.Application}, nil
}

func accountView(account admin.Account) adminAccount {
	return adminAccount{
		ID: decimal(account.ID), Name: account.Name, Fingerprint: account.Fingerprint, JoinLevel: account.JoinLevel,
		Permissions: account.Permissions, Owner: account.Owner, Online: account.Online, Banned: account.Banned, Reason: account.BanReason,
	}
}

func parseAdminID(value string) (uint64, error) {
	if value == "" {
		return 0, nil
	}
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || decimal(id) != value {
		return 0, errCommand
	}
	return id, nil
}

func (h *handler) moderate(w http.ResponseWriter, r *http.Request) {
	if !h.origin(w, r) {
		return
	}
	s := h.require(w, r)
	if s == nil {
		return
	}
	var input struct {
		Action        string `json:"action"`
		ParticipantID string `json:"participantId"`
		ChannelID     string `json:"channelId"`
	}
	if !readJSON(w, r, 1024, &input) {
		return
	}
	target, targetErr := parseAdminID(input.ParticipantID)
	channel, channelErr := parseAdminID(input.ChannelID)
	if targetErr != nil || channelErr != nil || target == 0 {
		fail(w, http.StatusBadRequest, "Некорректный участник или канал")
		return
	}
	moderator := s.Client.Admin()
	var permission uint8
	var run func() error
	switch input.Action {
	case "kick":
		permission, run = admin.PermissionKick, func() error { return moderator.Kick(r.Context(), target) }
	case "ban":
		permission, run = admin.PermissionBan, func() error { return moderator.Ban(r.Context(), target) }
	case "move":
		permission, run = admin.PermissionDrag, func() error { return moderator.Move(r.Context(), target, channel) }
	}
	if run == nil || (input.Action == "move") != (channel != 0) {
		fail(w, http.StatusBadRequest, "Некорректное действие")
		return
	}
	if s.Client.State().Permissions&permission == 0 {
		fail(w, http.StatusForbidden, "У вас нет права на это действие")
		return
	}
	if err := run(); err != nil {
		fail(w, http.StatusConflict, "Sonoryx отклонил действие модератора")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) adminFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && !h.origin(w, r) {
		return
	}
	s := h.require(w, r)
	if s == nil {
		return
	}
	if !canAdminister(s.Client.State()) {
		fail(w, http.StatusForbidden, "Нет прав управления файлами")
		return
	}
	var cursor uint64
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		if !validAttachmentID(raw) {
			fail(w, http.StatusBadRequest, "Некорректный курсор")
			return
		}
		cursor, _ = strconv.ParseUint(raw, 10, 64)
	}
	files := s.Client.Admin()
	if r.Method == http.MethodPost {
		var input struct {
			Action   string          `json:"action"`
			ID       string          `json:"id,omitempty"`
			Config   json.RawMessage `json:"config,omitempty"`
			Upload   *bool           `json:"upload,omitempty"`
			Download *bool           `json:"download,omitempty"`
		}
		if !readJSON(w, r, 8192, &input) {
			return
		}
		switch input.Action {
		case "policy":
			if input.ID != "" || len(input.Config) == 0 || input.Upload != nil || input.Download != nil {
				fail(w, http.StatusBadRequest, "Некорректная политика")
				return
			}
		case "delete", "rights":
			if !validAttachmentID(input.ID) || len(input.Config) != 0 ||
				(input.Action == "rights" && (input.Upload == nil || input.Download == nil)) ||
				(input.Action == "delete" && (input.Upload != nil || input.Download != nil)) {
				fail(w, http.StatusBadRequest, "Некорректный запрос файловой админки")
				return
			}
		default:
			fail(w, http.StatusBadRequest, "Неизвестная операция")
			return
		}
		body, err := json.Marshal(input)
		if err == nil {
			_, err = files.FileSettings(r.Context(), 0, body)
		}
		if err != nil {
			fail(w, http.StatusConflict, "Изменение отклонено. Обновите список и проверьте права")
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	result, err := files.FileSettings(r.Context(), cursor, nil)
	if err != nil {
		fail(w, http.StatusNotFound, "Файловая админка недоступна")
		return
	}
	jsonReply(w, http.StatusOK, result)
}

func (h *handler) fileRights(w http.ResponseWriter, r *http.Request) {
	s := h.require(w, r)
	if s == nil {
		return
	}
	if !canAdminister(s.Client.State()) {
		fail(w, http.StatusForbidden, "Нет прав управления файлами")
		return
	}
	raw := r.PathValue("id")
	if !validAttachmentID(raw) {
		http.NotFound(w, r)
		return
	}
	id, _ := strconv.ParseUint(raw, 10, 64)
	rights, err := s.Client.Admin().FileRights(r.Context(), id)
	if err != nil {
		fail(w, http.StatusNotFound, "Файловые права недоступны")
		return
	}
	jsonReply(w, http.StatusOK, rights)
}
