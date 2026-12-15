package sdk

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/protocol"
)

// Server administration needs the admin privilege (State.Permissions has
// PermissionAdmin); the server password needs the owner. The server checks
// every request and writes it to the audit log.

// Permission bits of State.Permissions and AdminAccount.Permissions.
const (
	PermissionKick  = protocol.PrivilegeKick
	PermissionBan   = protocol.PrivilegeBan
	PermissionDrag  = protocol.PrivilegeDrag
	PermissionAdmin = protocol.PrivilegeAdmin
	PermissionOwner = protocol.PrivilegeOwner
)

// Opus modes of AdminChannel.Application.
const (
	ChannelVoice = "voip"  // speech (default)
	ChannelMusic = "audio" // music and full-band sound
)

// MaxBanReasonBytes bounds AdminSetBan's reason.
const MaxBanReasonBytes = protocol.MaxAdminReasonBytes

// AdminAccount is an account registered on the server.
type AdminAccount struct {
	ID   uint64 `json:"id,string"`
	Name string `json:"name"`
	// Fingerprint is the first 8 bytes of the account key, in hex.
	Fingerprint string `json:"fingerprint"`
	JoinLevel   uint16 `json:"joinLevel"`
	// Permissions is a set of Permission* bits (without PermissionOwner).
	Permissions uint8  `json:"permissions"`
	Owner       bool   `json:"owner"`
	Banned      bool   `json:"banned"`
	Online      bool   `json:"online"`
	BanReason   string `json:"banReason,omitempty"`
}

// AdminAccountPage is one page of accounts; Next is the cursor of the
// following page, 0 at the end.
type AdminAccountPage struct {
	Accounts []AdminAccount `json:"accounts"`
	Next     uint64         `json:"next,string"`
}

// AdminAuditEntry is one administrative action.
type AdminAuditEntry struct {
	ID           uint64 `json:"id,string"`
	HappenedAtMS int64  `json:"happenedAtMs"`
	Actor        string `json:"actor"`
	Action       string `json:"action"`
	TargetUserID uint64 `json:"targetUserId,string"`
	Detail       string `json:"detail"`
}

// AdminAuditPage is one page of the audit log, newest first; Next is the
// cursor of older entries, 0 at the end.
type AdminAuditPage struct {
	Entries []AdminAuditEntry `json:"entries"`
	Next    uint64            `json:"next,string"`
}

// AdminChannel holds the editable settings of a channel. ParentID 0 puts it
// at the top level. Bitrate is in bit/s (6000..472000, 0 = 24000);
// Application is ChannelVoice or
// ChannelMusic.
type AdminChannel struct {
	ParentID     uint64 `json:"parentId,string"`
	Name         string `json:"name"`
	Topic        string `json:"topic"`
	Description  string `json:"description"`
	Position     uint32 `json:"position"`
	MaxUsers     uint32 `json:"maxUsers"`
	MinJoinLevel uint16 `json:"minJoinLevel"`
	Bitrate      uint32 `json:"bitrate"`
	Application  string `json:"application"`
}

var errBadAdminResponse = errors.New("invalid server response")

func adminAccountFrom(a protocol.AdminAccount) AdminAccount {
	return AdminAccount{
		ID: a.ID, Name: a.Name, Fingerprint: hex.EncodeToString(a.Fingerprint[:]), JoinLevel: a.JoinLevel,
		Permissions: a.Permissions &^ protocol.PrivilegeOwner,
		Owner:       a.Flags&protocol.AdminAccountOwner != 0,
		Banned:      a.Flags&protocol.AdminAccountBanned != 0,
		Online:      a.Flags&protocol.AdminAccountOnline != 0,
		BanReason:   a.BanReason,
	}
}

func (c *Client) administerAccount(ctx context.Context, request protocol.AdminRequest) (AdminAccount, error) {
	response, err := c.core.Administer(ctx, request)
	if err != nil {
		return AdminAccount{}, err
	}
	if len(response.Accounts) != 1 {
		return AdminAccount{}, errBadAdminResponse
	}
	return adminAccountFrom(response.Accounts[0]), nil
}

// AdminAccounts returns the accounts after the account ID cursor (0 for the
// first page).
func (c *Client) AdminAccounts(ctx context.Context, cursor uint64) (AdminAccountPage, error) {
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminAccounts, Cursor: cursor})
	if err != nil {
		return AdminAccountPage{}, err
	}
	page := AdminAccountPage{Accounts: make([]AdminAccount, 0, len(response.Accounts)), Next: response.Next}
	for _, account := range response.Accounts {
		page.Accounts = append(page.Accounts, adminAccountFrom(account))
	}
	return page, nil
}

// AdminSetPermission grants or revokes one of PermissionKick, PermissionBan,
// PermissionDrag or PermissionAdmin.
func (c *Client) AdminSetPermission(ctx context.Context, accountID uint64, permission uint8, enabled bool) (AdminAccount, error) {
	switch permission {
	case PermissionKick, PermissionBan, PermissionDrag, PermissionAdmin:
	default:
		return AdminAccount{}, errors.New("unknown permission")
	}
	return c.administerAccount(ctx, protocol.AdminRequest{Operation: protocol.AdminSetPermission, TargetID: accountID, Permission: permission, Enabled: enabled})
}

// AdminSetJoinLevel sets the level that decides which channels the account
// may join (see AdminChannel.MinJoinLevel).
func (c *Client) AdminSetJoinLevel(ctx context.Context, accountID uint64, level uint16) (AdminAccount, error) {
	return c.administerAccount(ctx, protocol.AdminRequest{Operation: protocol.AdminSetJoinLevel, TargetID: accountID, Level: level})
}

// AdminSetBan bans the account (with a reason of at most MaxBanReasonBytes)
// or lifts its ban.
func (c *Client) AdminSetBan(ctx context.Context, accountID uint64, banned bool, reason string) (AdminAccount, error) {
	if !banned {
		reason = ""
	}
	if len(reason) > MaxBanReasonBytes {
		return AdminAccount{}, errors.New("ban reason is too long")
	}
	return c.administerAccount(ctx, protocol.AdminRequest{Operation: protocol.AdminSetBan, TargetID: accountID, Enabled: banned, Reason: reason})
}

// AdminDeleteAccount forgets an account and disconnects it; its key
// registers a new account on the next connection.
func (c *Client) AdminDeleteAccount(ctx context.Context, accountID uint64) error {
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminDeleteAccount, TargetID: accountID})
	return err
}

// AdminAudit returns audit entries older than the entry ID cursor (0 for the
// newest).
func (c *Client) AdminAudit(ctx context.Context, cursor uint64) (AdminAuditPage, error) {
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminAudit, Cursor: cursor})
	if err != nil {
		return AdminAuditPage{}, err
	}
	page := AdminAuditPage{Entries: make([]AdminAuditEntry, 0, len(response.Audit)), Next: response.Next}
	for _, e := range response.Audit {
		page.Entries = append(page.Entries, AdminAuditEntry{ID: e.ID, HappenedAtMS: e.HappenedAtMS, Actor: e.Actor, Action: e.Action, TargetUserID: e.TargetUserID, Detail: e.Detail})
	}
	return page, nil
}

func adminChannelToWire(input AdminChannel) (protocol.AdminChannel, error) {
	channel := protocol.AdminChannel{
		ParentID: input.ParentID, Position: input.Position, MaxUsers: input.MaxUsers, MinJoinLevel: input.MinJoinLevel,
		Bitrate: input.Bitrate, Name: strings.TrimSpace(input.Name), Topic: input.Topic, Description: input.Description,
	}
	if channel.Bitrate == 0 {
		channel.Bitrate = domain.DefaultAudioProfile().Bitrate
	}
	switch input.Application {
	case ChannelVoice, "":
		channel.Application = uint8(domain.OpusApplicationVoIP)
	case ChannelMusic:
		channel.Application = uint8(domain.OpusApplicationAudio)
	default:
		return protocol.AdminChannel{}, errors.New("unknown channel application")
	}
	if channel.Name == "" || len(channel.Name) > domain.MaxChannelNameBytes || len(channel.Topic) > domain.MaxChannelTopicBytes || len(channel.Description) > domain.MaxChannelDescriptionBytes {
		return protocol.AdminChannel{}, errors.New("invalid channel name, topic or description")
	}
	return channel, nil
}

// AdminCreateChannel creates a channel and returns its ID.
func (c *Client) AdminCreateChannel(ctx context.Context, input AdminChannel) (uint64, error) {
	channel, err := adminChannelToWire(input)
	if err != nil {
		return 0, err
	}
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminCreateChannel, Channel: channel})
	if err != nil {
		return 0, err
	}
	if response.Next == 0 {
		return 0, errBadAdminResponse
	}
	return response.Next, nil
}

// AdminUpdateChannel replaces the settings of a channel, including its
// parent and position.
func (c *Client) AdminUpdateChannel(ctx context.Context, channelID uint64, input AdminChannel) error {
	channel, err := adminChannelToWire(input)
	if err != nil {
		return err
	}
	_, err = c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminUpdateChannel, TargetID: channelID, Channel: channel})
	return err
}

// AdminSetChannelJoinLevel changes only the join level of a channel.
func (c *Client) AdminSetChannelJoinLevel(ctx context.Context, channelID uint64, level uint16) error {
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminSetChannelJoinLevel, TargetID: channelID, Level: level})
	return err
}

// AdminDeleteChannel removes a channel without subchannels; the server moves
// its members to the default channel.
func (c *Client) AdminDeleteChannel(ctx context.Context, channelID uint64) error {
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminDeleteChannel, TargetID: channelID})
	return err
}

// AdminServerPassword reports whether the server asks for a password. Owner
// only; the password itself is never returned.
func (c *Client) AdminServerPassword(ctx context.Context) (bool, error) {
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminServerPassword})
	return response.Next == 1, err
}

// AdminSetServerPassword sets the server password, or clears it with "".
// Owner only. The current session stays connected.
func (c *Client) AdminSetServerPassword(ctx context.Context, password string) error {
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminSetServerPassword, Password: password})
	return err
}

// FileRights returns the file permissions of an account (upload, delete and
// so on, as the server names them).
func (c *Client) FileRights(ctx context.Context, accountID uint64) (map[string]bool, error) {
	return c.core.FileTransfers().FileAccountRights(ctx, c.ChatContext(), strconv.FormatUint(accountID, 10))
}

// FileAdmin reads (input nil: GET, paged by cursor) or changes (POST input)
// the server's file settings and per-account file rights. The JSON follows
// the server's /files/v1/admin endpoint.
func (c *Client) FileAdmin(ctx context.Context, cursor uint64, input json.RawMessage) (json.RawMessage, error) {
	method, page := "GET", ""
	var body any
	if input != nil {
		method = "POST"
		if !json.Valid(input) {
			return nil, errors.New("invalid JSON")
		}
		body = input
	} else if cursor != 0 {
		page = strconv.FormatUint(cursor, 10)
	}
	out, err := c.core.FileTransfers().FileAdmin(ctx, c.ChatContext(), method, page, body)
	if err != nil || out == nil {
		return nil, err
	}
	return json.Marshal(out)
}
