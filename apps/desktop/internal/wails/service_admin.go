package wailsui

import (
	"context"
	"errors"
	"strings"

	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/sdk/admin"
)

// Administration goes through the SDK's typed requests. The DTOs keep the
// frontend's shape: IDs as strings, permissions as flags.

type AdminAccountDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
	JoinLevel   uint16 `json:"joinLevel"`
	Kick        bool   `json:"kick"`
	Ban         bool   `json:"ban"`
	Drag        bool   `json:"drag"`
	Admin       bool   `json:"admin"`
	Owner       bool   `json:"owner"`
	Banned      bool   `json:"banned"`
	Online      bool   `json:"online"`
	BanReason   string `json:"banReason"`
}

type AdminAccountsPageDTO struct {
	Accounts []AdminAccountDTO `json:"accounts"`
	Next     string            `json:"next"`
}

type AdminAuditEntryDTO struct {
	ID           string `json:"id"`
	HappenedAtMS int64  `json:"happenedAtMs"`
	Actor        string `json:"actor"`
	Action       string `json:"action"`
	TargetUserID string `json:"targetUserId"`
	Detail       string `json:"detail"`
}

type AdminAuditPageDTO struct {
	Entries []AdminAuditEntryDTO `json:"entries"`
	Next    string               `json:"next"`
}

func adminAccountDTO(a admin.Account) AdminAccountDTO {
	return AdminAccountDTO{
		ID:          formatUint64(a.ID),
		Name:        a.Name,
		Fingerprint: a.Fingerprint,
		JoinLevel:   a.JoinLevel,
		Kick:        a.Permissions&admin.PermissionKick != 0,
		Ban:         a.Permissions&admin.PermissionBan != 0,
		Drag:        a.Permissions&admin.PermissionDrag != 0,
		Admin:       a.Permissions&admin.PermissionAdmin != 0,
		Owner:       a.Owner,
		Banned:      a.Banned,
		Online:      a.Online,
		BanReason:   a.BanReason,
	}
}

// administer runs one request with the operation timeout.
func administer[T any](run func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return run(ctx)
}

func (s *Service) accountResult(account admin.Account, err error) (AdminAccountDTO, error) {
	if err != nil {
		return AdminAccountDTO{}, err
	}
	return adminAccountDTO(account), nil
}

// AdminAccounts returns the page of accounts after the account ID in cursor.
func (s *Service) AdminAccounts(cursor string) (AdminAccountsPageDTO, error) {
	after, err := parseUint64(cursor, "cursor", true)
	if err != nil {
		return AdminAccountsPageDTO{}, err
	}
	response, err := administer(func(ctx context.Context) (admin.AccountPage, error) { return s.sdk.Admin().Accounts(ctx, after) })
	if err != nil {
		return AdminAccountsPageDTO{}, err
	}
	page := AdminAccountsPageDTO{Accounts: make([]AdminAccountDTO, 0, len(response.Accounts))}
	for _, account := range response.Accounts {
		page.Accounts = append(page.Accounts, adminAccountDTO(account))
	}
	if response.Next != 0 {
		page.Next = formatUint64(response.Next)
	}
	return page, nil
}

// AdminSetPermission grants or revokes one of "kick", "ban", "drag", "admin".
func (s *Service) AdminSetPermission(accountID, permission string, enabled bool) (AdminAccountDTO, error) {
	id, err := parseUint64(accountID, "accountId", false)
	if err != nil {
		return AdminAccountDTO{}, err
	}
	var bit uint8
	switch permission {
	case "kick":
		bit = admin.PermissionKick
	case "ban":
		bit = admin.PermissionBan
	case "drag":
		bit = admin.PermissionDrag
	case "admin":
		bit = admin.PermissionAdmin
	default:
		return AdminAccountDTO{}, errors.New("неизвестное право")
	}
	return s.accountResult(administer(func(ctx context.Context) (admin.Account, error) {
		return s.sdk.Admin().SetPermission(ctx, id, bit, enabled)
	}))
}

func (s *Service) AdminSetJoinLevel(accountID string, level uint16) (AdminAccountDTO, error) {
	id, err := parseUint64(accountID, "accountId", false)
	if err != nil {
		return AdminAccountDTO{}, err
	}
	return s.accountResult(administer(func(ctx context.Context) (admin.Account, error) {
		return s.sdk.Admin().SetJoinLevel(ctx, id, level)
	}))
}

func (s *Service) AdminSetBan(accountID string, banned bool, reason string) (AdminAccountDTO, error) {
	id, err := parseUint64(accountID, "accountId", false)
	if err != nil {
		return AdminAccountDTO{}, err
	}
	if !banned {
		reason = ""
	}
	if len(reason) > admin.MaxBanReasonBytes {
		return AdminAccountDTO{}, errors.New("причина бана слишком длинная")
	}
	return s.accountResult(administer(func(ctx context.Context) (admin.Account, error) {
		return s.sdk.Admin().SetBan(ctx, id, banned, reason)
	}))
}

func (s *Service) AdminSetChannelJoinLevel(channelID string, level uint16) error {
	id, err := parseUint64(channelID, "channelId", false)
	if err != nil {
		return err
	}
	_, err = administer(func(ctx context.Context) (struct{}, error) {
		return struct{}{}, s.sdk.Admin().SetChannelJoinLevel(ctx, id, level)
	})
	return err
}

// AdminAudit returns the page of audit entries older than the entry ID in
// cursor; an empty cursor starts from the newest entry.
func (s *Service) AdminAudit(cursor string) (AdminAuditPageDTO, error) {
	before, err := parseUint64(cursor, "cursor", true)
	if err != nil {
		return AdminAuditPageDTO{}, err
	}
	response, err := administer(func(ctx context.Context) (admin.AuditPage, error) { return s.sdk.Admin().Audit(ctx, before) })
	if err != nil {
		return AdminAuditPageDTO{}, err
	}
	page := AdminAuditPageDTO{Entries: make([]AdminAuditEntryDTO, 0, len(response.Entries))}
	for _, entry := range response.Entries {
		target := ""
		if entry.TargetUserID != 0 {
			target = formatUint64(entry.TargetUserID)
		}
		page.Entries = append(page.Entries, AdminAuditEntryDTO{ID: formatUint64(entry.ID), HappenedAtMS: entry.HappenedAtMS, Actor: entry.Actor, Action: entry.Action, TargetUserID: target, Detail: entry.Detail})
	}
	if response.Next != 0 {
		page.Next = formatUint64(response.Next)
	}
	return page, nil
}

// AdminChannelDTO holds the editable settings of a channel. Application is
// "voip" or "audio"; Bitrate is in bit/s.
type AdminChannelDTO struct {
	ParentID     string `json:"parentId"`
	Name         string `json:"name"`
	Topic        string `json:"topic"`
	Description  string `json:"description"`
	Position     uint32 `json:"position"`
	MaxUsers     uint32 `json:"maxUsers"`
	MinJoinLevel uint16 `json:"minJoinLevel"`
	Bitrate      uint32 `json:"bitrate"`
	Application  string `json:"application"`
}

// adminChannel checks the input with the frontend's messages; the SDK
// checks it again.
func adminChannel(input AdminChannelDTO) (admin.Channel, error) {
	parent, err := parseUint64(input.ParentID, "parentId", true)
	if err != nil {
		return admin.Channel{}, err
	}
	channel := admin.Channel{
		ParentID: parent, Position: input.Position, MaxUsers: input.MaxUsers, MinJoinLevel: input.MinJoinLevel,
		Bitrate: input.Bitrate, Name: strings.TrimSpace(input.Name), Topic: input.Topic, Description: input.Description,
		Application: input.Application,
	}
	if channel.Application != admin.ChannelVoice && channel.Application != admin.ChannelMusic {
		return admin.Channel{}, errors.New("неизвестный режим Opus")
	}
	if channel.Name == "" || len(channel.Name) > domain.MaxChannelNameBytes || len(channel.Topic) > domain.MaxChannelTopicBytes || len(channel.Description) > domain.MaxChannelDescriptionBytes {
		return admin.Channel{}, errors.New("некорректное название, тема или описание канала")
	}
	return channel, nil
}

// AdminCreateChannel creates a channel and returns its ID.
func (s *Service) AdminCreateChannel(input AdminChannelDTO) (string, error) {
	channel, err := adminChannel(input)
	if err != nil {
		return "", err
	}
	id, err := administer(func(ctx context.Context) (uint64, error) { return s.sdk.Admin().CreateChannel(ctx, channel) })
	if err != nil {
		return "", err
	}
	return formatUint64(id), nil
}

// AdminUpdateChannel replaces the settings of a channel, including its parent
// and position.
func (s *Service) AdminUpdateChannel(channelID string, input AdminChannelDTO) error {
	id, err := parseUint64(channelID, "channelId", false)
	if err != nil {
		return err
	}
	channel, err := adminChannel(input)
	if err != nil {
		return err
	}
	_, err = administer(func(ctx context.Context) (struct{}, error) {
		return struct{}{}, s.sdk.Admin().UpdateChannel(ctx, id, channel)
	})
	return err
}

// AdminDeleteAccount forgets an account and disconnects it; its key
// registers a new account on the next connection.
func (s *Service) AdminDeleteAccount(accountID string) error {
	id, err := parseUint64(accountID, "accountId", false)
	if err != nil {
		return err
	}
	_, err = administer(func(ctx context.Context) (struct{}, error) {
		return struct{}{}, s.sdk.Admin().DeleteAccount(ctx, id)
	})
	return err
}

// AdminDeleteChannel removes a channel without subchannels; the server moves
// its members to the default channel.
func (s *Service) AdminDeleteChannel(channelID string) error {
	id, err := parseUint64(channelID, "channelId", false)
	if err != nil {
		return err
	}
	_, err = administer(func(ctx context.Context) (struct{}, error) {
		return struct{}{}, s.sdk.Admin().DeleteChannel(ctx, id)
	})
	return err
}

// AdminServerPassword returns only whether admission requires a password.
func (s *Service) AdminServerPassword() (bool, error) {
	return administer(s.sdk.Admin().ServerPassword)
}

// AdminSetServerPassword changes or clears the owner-only admission setting.
func (s *Service) AdminSetServerPassword(password string) error {
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	_, err := administer(func(ctx context.Context) (struct{}, error) {
		return struct{}{}, s.sdk.Admin().SetServerPassword(ctx, password)
	})
	return err
}
