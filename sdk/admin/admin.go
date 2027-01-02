// Package admin is server administration for a Sonoryx client: accounts,
// permissions, bans, channels, the audit log, server modules, the server password
// and file rights. It needs the admin privilege (sdk.State.Permissions has
// PermissionAdmin); modules and the server password need the owner; Kick, Ban and Move
// need only their own permission bit. The server checks every request and
// writes it to the audit log. Get it from sdk.Client.Admin.
package admin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/sdk/internal/wire"
	"uniclog.io/sonoryx/sdk/modules"
)

// Permission bits of sdk.State.Permissions and Account.Permissions.
const (
	PermissionKick  = protocol.PrivilegeKick
	PermissionBan   = protocol.PrivilegeBan
	PermissionDrag  = protocol.PrivilegeDrag
	PermissionAdmin = protocol.PrivilegeAdmin
	PermissionOwner = protocol.PrivilegeOwner
)

// Opus modes of Channel.Application.
const (
	ChannelVoice = "voip"  // speech (default)
	ChannelMusic = "audio" // music and full-band sound
)

// MaxBanReasonBytes bounds SetBan's reason.
const MaxBanReasonBytes = protocol.MaxAdminReasonBytes

// Account is an account registered on the server.
type Account struct {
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

// AccountPage is one page of accounts; Next is the cursor of the
// following page, 0 at the end.
type AccountPage struct {
	Accounts []Account `json:"accounts"`
	Next     uint64    `json:"next,string"`
}

// AuditEntry is one administrative action.
type AuditEntry struct {
	ID           uint64 `json:"id,string"`
	HappenedAtMS int64  `json:"happenedAtMs"`
	Actor        string `json:"actor"`
	Action       string `json:"action"`
	TargetUserID uint64 `json:"targetUserId,string"`
	Detail       string `json:"detail"`
}

// AuditPage is one page of the audit log, newest first; Next is the
// cursor of older entries, 0 at the end.
type AuditPage struct {
	Entries []AuditEntry `json:"entries"`
	Next    uint64       `json:"next,string"`
}

// Channel holds the editable settings of a channel. ParentID 0 puts it
// at the top level. Bitrate is in bit/s (6000..472000, 0 = 24000);
// Application is ChannelVoice or ChannelMusic.
type Channel struct {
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

var errBadResponse = errors.New("invalid server response")

// Client sends administration requests over the connection of an
// sdk.Client.
type Client struct {
	core *clientcore.App
	// pinned, when set, is the chat context the file calls must match.
	pinned *string
}

// New is for package sdk.
func New(core *clientcore.App) *Client { return &Client{core: core} }

// WithContext returns a view of the client whose file calls (FileRights,
// FileSettings) fail once the server or account differs from the one
// expected names, a chat.Client.Context value read earlier.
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

func accountFrom(a protocol.AdminAccount) Account {
	return Account{
		ID: a.ID, Name: a.Name, Fingerprint: hex.EncodeToString(a.Fingerprint[:]), JoinLevel: a.JoinLevel,
		Permissions: a.Permissions &^ protocol.PrivilegeOwner,
		Owner:       a.Flags&protocol.AdminAccountOwner != 0,
		Banned:      a.Flags&protocol.AdminAccountBanned != 0,
		Online:      a.Flags&protocol.AdminAccountOnline != 0,
		BanReason:   a.BanReason,
	}
}

func (c *Client) account(ctx context.Context, request protocol.AdminRequest) (Account, error) {
	response, err := c.core.Administer(ctx, request)
	if err != nil {
		return Account{}, err
	}
	if len(response.Accounts) != 1 {
		return Account{}, errBadResponse
	}
	return accountFrom(response.Accounts[0]), nil
}

// Accounts returns the accounts after the account ID cursor (0 for the
// first page).
func (c *Client) Accounts(ctx context.Context, cursor uint64) (AccountPage, error) {
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminAccounts, Cursor: cursor})
	if err != nil {
		return AccountPage{}, err
	}
	page := AccountPage{Accounts: make([]Account, 0, len(response.Accounts)), Next: response.Next}
	for _, account := range response.Accounts {
		page.Accounts = append(page.Accounts, accountFrom(account))
	}
	return page, nil
}

// SetPermission grants or revokes one of PermissionKick, PermissionBan,
// PermissionDrag or PermissionAdmin.
func (c *Client) SetPermission(ctx context.Context, accountID uint64, permission uint8, enabled bool) (Account, error) {
	switch permission {
	case PermissionKick, PermissionBan, PermissionDrag, PermissionAdmin:
	default:
		return Account{}, errors.New("unknown permission")
	}
	return c.account(ctx, protocol.AdminRequest{Operation: protocol.AdminSetPermission, TargetID: accountID, Permission: permission, Enabled: enabled})
}

// SetJoinLevel sets the level that decides which channels the account
// may join (see Channel.MinJoinLevel).
func (c *Client) SetJoinLevel(ctx context.Context, accountID uint64, level uint16) (Account, error) {
	return c.account(ctx, protocol.AdminRequest{Operation: protocol.AdminSetJoinLevel, TargetID: accountID, Level: level})
}

// SetBan bans the account (with a reason of at most MaxBanReasonBytes)
// or lifts its ban.
func (c *Client) SetBan(ctx context.Context, accountID uint64, banned bool, reason string) (Account, error) {
	if !banned {
		reason = ""
	}
	if len(reason) > MaxBanReasonBytes {
		return Account{}, errors.New("ban reason is too long")
	}
	return c.account(ctx, protocol.AdminRequest{Operation: protocol.AdminSetBan, TargetID: accountID, Enabled: banned, Reason: reason})
}

// DeleteAccount forgets an account and disconnects it; its key
// registers a new account on the next connection.
func (c *Client) DeleteAccount(ctx context.Context, accountID uint64) error {
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminDeleteAccount, TargetID: accountID})
	return err
}

// Audit returns audit entries older than the entry ID cursor (0 for the
// newest).
func (c *Client) Audit(ctx context.Context, cursor uint64) (AuditPage, error) {
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminAudit, Cursor: cursor})
	if err != nil {
		return AuditPage{}, err
	}
	page := AuditPage{Entries: make([]AuditEntry, 0, len(response.Audit)), Next: response.Next}
	for _, e := range response.Audit {
		page.Entries = append(page.Entries, AuditEntry{ID: e.ID, HappenedAtMS: e.HappenedAtMS, Actor: e.Actor, Action: e.Action, TargetUserID: e.TargetUserID, Detail: e.Detail})
	}
	return page, nil
}

func channelToWire(input Channel) (protocol.AdminChannel, error) {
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

// CreateChannel creates a channel and returns its ID.
func (c *Client) CreateChannel(ctx context.Context, input Channel) (uint64, error) {
	channel, err := channelToWire(input)
	if err != nil {
		return 0, err
	}
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminCreateChannel, Channel: channel})
	if err != nil {
		return 0, err
	}
	if response.Next == 0 {
		return 0, errBadResponse
	}
	return response.Next, nil
}

// UpdateChannel replaces the settings of a channel, including its
// parent and position.
func (c *Client) UpdateChannel(ctx context.Context, channelID uint64, input Channel) error {
	channel, err := channelToWire(input)
	if err != nil {
		return err
	}
	_, err = c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminUpdateChannel, TargetID: channelID, Channel: channel})
	return err
}

// SetChannelJoinLevel changes only the join level of a channel.
func (c *Client) SetChannelJoinLevel(ctx context.Context, channelID uint64, level uint16) error {
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminSetChannelJoinLevel, TargetID: channelID, Level: level})
	return err
}

// DeleteChannel removes a channel without subchannels; the server moves
// its members to the default channel.
func (c *Client) DeleteChannel(ctx context.Context, channelID uint64) error {
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminDeleteChannel, TargetID: channelID})
	return err
}

// ServerPassword reports whether the server asks for a password. Owner
// only; the password itself is never returned.
func (c *Client) ServerPassword(ctx context.Context) (bool, error) {
	response, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminServerPassword})
	return response.Next == 1, err
}

// SetServerPassword sets the server password, or clears it with "".
// Owner only. The current session stays connected.
func (c *Client) SetServerPassword(ctx context.Context, password string) error {
	if err := auth.ValidatePassword(password); err != nil {
		return err
	}
	_, err := c.core.Administer(ctx, protocol.AdminRequest{Operation: protocol.AdminSetServerPassword, Password: password})
	return err
}

// FileRights returns the file permissions of an account (upload, delete and
// so on, as the server names them).
func (c *Client) FileRights(ctx context.Context, accountID uint64) (map[string]bool, error) {
	return c.core.FileTransfers().FileAccountRights(ctx, c.context(), wire.FormatID(accountID))
}

// FileSettings reads (input nil: GET, paged by cursor) or changes (POST input)
// the server's file settings and per-account file rights. The JSON follows
// the server's /files/v1/admin endpoint.
func (c *Client) FileSettings(ctx context.Context, cursor uint64, input json.RawMessage) (json.RawMessage, error) {
	method, page := "GET", ""
	var body any
	if input != nil {
		method = "POST"
		if !json.Valid(input) {
			return nil, errors.New("invalid JSON")
		}
		body = input
	} else if cursor != 0 {
		page = wire.FormatID(cursor)
	}
	out, err := c.core.FileTransfers().FileAdmin(ctx, c.context(), method, page, body)
	if err != nil || out == nil {
		return nil, err
	}
	return json.Marshal(out)
}

// Modules reads installed modules (nil request) or performs an owner-only
// install/save/test/remove action over the server's pinned file HTTPS endpoint.
func (c *Client) Modules(ctx context.Context, request *modules.Request) (modules.View, error) {
	return c.core.FileTransfers().Modules(ctx, c.context(), request)
}

// Kick removes a participant from the server.
func (c *Client) Kick(ctx context.Context, sessionID uint64) error {
	return c.core.Moderate(ctx, protocol.PacketKick, sessionID, 0)
}

// Ban removes a participant and bans the account.
func (c *Client) Ban(ctx context.Context, sessionID uint64) error {
	return c.core.Moderate(ctx, protocol.PacketBan, sessionID, 0)
}

// Move drags a participant (or the local user) to a channel.
func (c *Client) Move(ctx context.Context, sessionID, channelID uint64) error {
	return c.core.Moderate(ctx, protocol.PacketDrag, sessionID, domain.ChannelID(channelID))
}
