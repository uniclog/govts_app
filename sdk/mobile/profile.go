package sonoryx

import (
	"context"
	"encoding/json"

	"uniclog.io/sonoryx/sdk/servers"
	"uniclog.io/sonoryx/sdk/sound"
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

// SetAnnouncements takes sound.Announcements as JSON.
func (c *Client) SetAnnouncements(announcementsJSON string) error {
	var value sound.Announcements
	if err := json.Unmarshal([]byte(announcementsJSON), &value); err != nil {
		return err
	}
	return c.sdk.Sound().SetAnnouncements(value)
}

// SetRememberVolumes turns saving of participant volumes on or off.
func (c *Client) SetRememberVolumes(remember bool) { c.sdk.Voice().SetRememberVolumes(remember) }

// Servers returns the server history, []servers.Server, as JSON.
func (c *Client) Servers() string { return toJSON(c.sdk.Servers().List()) }

func (c *Client) SetServerFavorite(address string, favorite bool) error {
	return c.sdk.Servers().SetFavorite(address, favorite)
}

func (c *Client) SetServerAlias(address, alias string) error {
	return c.sdk.Servers().SetAlias(address, alias)
}

func (c *Client) DeleteServer(address string) error { return c.sdk.Servers().Delete(address) }

// QueryServer returns servers.Status as JSON within two seconds, without
// connecting. Call it off the UI thread.
func QueryServer(address string) (string, error) {
	status, err := servers.Query(context.Background(), address)
	if err != nil {
		return "", err
	}
	return toJSON(status), nil
}

// SoundCues returns the cue IDs of SetSoundCue as a JSON array.
func SoundCues() string { return toJSON(sound.Cues()) }
