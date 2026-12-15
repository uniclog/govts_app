package sonoryx

import (
	"context"
	"encoding/json"

	"uniclog.io/sonoryx/sdk"
)

// Preferences returns sdk.Preferences as JSON. The client keeps them in
// dataDir and applies them on start.
func (c *Client) Preferences() string { return toJSON(c.sdk.Preferences()) }

// FlushPreferences writes settings still waiting for their delayed save.
// Call it when the app goes to the background.
func (c *Client) FlushPreferences() error { return c.sdk.FlushPreferences() }

// SetDisplayName saves the name Connect uses when its name is empty.
func (c *Client) SetDisplayName(name string) error { return c.sdk.SetDisplayName(name) }

// SetLocale saves the interface language (ru, en, ky, …).
func (c *Client) SetLocale(locale string) error { return c.sdk.SetLocale(locale) }

// SetAnnouncements takes sdk.Announcements as JSON.
func (c *Client) SetAnnouncements(announcementsJSON string) error {
	var value sdk.Announcements
	if err := json.Unmarshal([]byte(announcementsJSON), &value); err != nil {
		return err
	}
	return c.sdk.SetAnnouncements(value)
}

// SetRememberVolumes turns saving of participant volumes on or off.
func (c *Client) SetRememberVolumes(remember bool) { c.sdk.SetRememberVolumes(remember) }

// Servers returns the server history, []sdk.RecentServer, as JSON.
func (c *Client) Servers() string { return toJSON(c.sdk.Servers()) }

func (c *Client) SetServerFavorite(address string, favorite bool) error {
	return c.sdk.SetServerFavorite(address, favorite)
}

func (c *Client) SetServerAlias(address, alias string) error {
	return c.sdk.SetServerAlias(address, alias)
}

func (c *Client) DeleteServer(address string) error { return c.sdk.DeleteServer(address) }

// QueryServer returns sdk.ServerStatus as JSON within two seconds, without
// connecting. Call it off the UI thread.
func QueryServer(address string) (string, error) {
	status, err := sdk.QueryServer(context.Background(), address)
	if err != nil {
		return "", err
	}
	return toJSON(status), nil
}

// SoundCues returns the cue IDs of SetSoundCue as a JSON array.
func SoundCues() string { return toJSON(sdk.SoundCues()) }
