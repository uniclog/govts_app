package sonoryx

import (
	"encoding/json"
	"errors"
	"strconv"

	"uniclog.io/sonoryx/sdk/admin"
)

// Administration. Pages take a cursor ("" for the first page) and return
// JSON with "next", "" or "0" at the end. Permission bits (State.permissions,
// account "permissions"): 1 kick, 2 ban, 4 drag, 8 admin, 16 owner.

func parseCursor(value string) (uint64, error) {
	if value == "" {
		return 0, nil
	}
	return parseID(value)
}

func (c *Client) AdminAccounts(cursor string) (string, error) {
	after, err := parseCursor(cursor)
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	page, err := c.sdk.Admin().Accounts(ctx, after)
	return jsonOrError(page, err)
}

// AdminSetPermission grants or revokes 1 (kick), 2 (ban), 4 (drag) or 8
// (admin) and returns the admin.Account as JSON.
func (c *Client) AdminSetPermission(accountID string, permission int, enabled bool) (string, error) {
	id, err := parseID(accountID)
	if err != nil {
		return "", err
	}
	if permission <= 0 || permission > 0xff {
		return "", errors.New("unknown permission")
	}
	ctx, cancel := timeout()
	defer cancel()
	account, err := c.sdk.Admin().SetPermission(ctx, id, uint8(permission), enabled)
	return jsonOrError(account, err)
}

func (c *Client) AdminSetJoinLevel(accountID string, level int) (string, error) {
	id, err := parseID(accountID)
	if err != nil {
		return "", err
	}
	if level < 0 || level > 0xffff {
		return "", errors.New("level must be 0..65535")
	}
	ctx, cancel := timeout()
	defer cancel()
	account, err := c.sdk.Admin().SetJoinLevel(ctx, id, uint16(level))
	return jsonOrError(account, err)
}

func (c *Client) AdminSetBan(accountID string, banned bool, reason string) (string, error) {
	id, err := parseID(accountID)
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	account, err := c.sdk.Admin().SetBan(ctx, id, banned, reason)
	return jsonOrError(account, err)
}

func (c *Client) AdminDeleteAccount(accountID string) error {
	id, err := parseID(accountID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().DeleteAccount(ctx, id)
}

func (c *Client) AdminAudit(cursor string) (string, error) {
	before, err := parseCursor(cursor)
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	page, err := c.sdk.Admin().Audit(ctx, before)
	return jsonOrError(page, err)
}

func adminChannel(value string) (admin.Channel, error) {
	var channel admin.Channel
	err := json.Unmarshal([]byte(value), &channel)
	return channel, err
}

// AdminCreateChannel takes admin.Channel as JSON and returns the new
// channel ID.
func (c *Client) AdminCreateChannel(channelJSON string) (string, error) {
	channel, err := adminChannel(channelJSON)
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	id, err := c.sdk.Admin().CreateChannel(ctx, channel)
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(id, 10), nil
}

func (c *Client) AdminUpdateChannel(channelID, channelJSON string) error {
	id, err := parseID(channelID)
	if err != nil {
		return err
	}
	channel, err := adminChannel(channelJSON)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().UpdateChannel(ctx, id, channel)
}

func (c *Client) AdminSetChannelJoinLevel(channelID string, level int) error {
	id, err := parseID(channelID)
	if err != nil {
		return err
	}
	if level < 0 || level > 0xffff {
		return errors.New("level must be 0..65535")
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().SetChannelJoinLevel(ctx, id, uint16(level))
}

func (c *Client) AdminDeleteChannel(channelID string) error {
	id, err := parseID(channelID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().DeleteChannel(ctx, id)
}

// AdminServerPassword reports whether the server asks for a password.
func (c *Client) AdminServerPassword() (bool, error) {
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().ServerPassword(ctx)
}

// AdminSetServerPassword sets the server password, or clears it with "".
func (c *Client) AdminSetServerPassword(password string) error {
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().SetServerPassword(ctx, password)
}

// FileRights returns an account's file permissions as a JSON object.
func (c *Client) FileRights(accountID string) (string, error) {
	id, err := parseID(accountID)
	if err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	rights, err := c.sdk.Admin().FileRights(ctx, id)
	return jsonOrError(rights, err)
}

// FileAdmin reads (inputJSON "") or changes the server's file settings, as
// the server's /files/v1/admin endpoint does.
func (c *Client) FileAdmin(cursor, inputJSON string) (string, error) {
	page, err := parseCursor(cursor)
	if err != nil {
		return "", err
	}
	var input json.RawMessage
	if inputJSON != "" {
		input = json.RawMessage(inputJSON)
	}
	ctx, cancel := timeout()
	defer cancel()
	out, err := c.sdk.Admin().FileSettings(ctx, page, input)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", nil
	}
	return string(out), nil
}

func jsonOrError(value any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return toJSON(value), nil
}
