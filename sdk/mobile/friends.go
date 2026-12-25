package sonoryx

import (
	"uniclog.io/sonoryx/sdk/network/friends"
)

// FriendsListener receives changes of personal messages.
type FriendsListener interface {
	// OnFriendsEvent receives friends.Event as JSON after the change is saved.
	// Calls come one at a time from a Go thread; they may use Friends, except
	// Close.
	OnFriendsEvent(eventJSON string)
}

// Friends is personal messages over the Sonoryx network. It works without a
// Client and without a connection to a voice space. The structures are those
// of package friends as JSON. A person is a "sono:…" contact, a server is
// "sono-relay:host:port#key" (Client.ServerNetworkAddress).
type Friends struct{ core *friends.Client }

func friendsConfig(dataDir string, keys KeyStore) friends.Config {
	config := friends.Config{DataDir: dataDir}
	if keys != nil {
		config.Identity = keyStore{keys}
	}
	return config
}

// NewFriends opens the messages in dataDir and connects in the background.
// dataDir and keys must be those of Client. Only one Friends may be open.
// listener may be null.
func NewFriends(dataDir string, keys KeyStore, listener FriendsListener) (*Friends, error) {
	config := friendsConfig(dataDir, keys)
	if listener != nil {
		config.Event = func(event friends.Event) { listener.OnFriendsEvent(toJSON(event)) }
	}
	core, err := friends.Open(config)
	if err != nil {
		return nil, err
	}
	return &Friends{core}, nil
}

// RestoreFriends puts a copy made by Backup on this device. Close Friends and
// Client first. When the device already has another key, it fails with "the
// device has another key" unless replace is true; keys must then overwrite the
// saved seed.
func RestoreFriends(dataDir string, keys KeyStore, copied []byte, password string, replace bool) error {
	return friends.Restore(friendsConfig(dataDir, keys), copied, password, replace)
}

// ServerNetworkAddress returns "sono-relay:…" of a server from the history,
// for Friends.AddServer.
func (c *Client) ServerNetworkAddress(address string) (string, error) {
	return c.sdk.Servers().NetworkAddress(address)
}

// CheckContact fails when a "sono:…" string is wrong or incomplete.
func CheckContact(contact string) error { return friends.CheckContact(contact) }

// Close stops the client. Unsent messages leave after the next NewFriends.
func (f *Friends) Close() error { return f.core.Close() }

// Contact returns the user's own contact, to give to friends.
func (f *Friends) Contact() string { return f.core.Contact() }

// Name is what the user calls themselves in messages.
func (f *Friends) Name() (string, error) { return f.core.Name() }

func (f *Friends) SetName(name string) error { return f.core.SetName(name) }

// State returns friends.State as JSON.
func (f *Friends) State() string { return toJSON(f.core.State()) }

func (f *Friends) AddServer(server string) error { return f.core.AddServer(server) }

func (f *Friends) RemoveServer(server string) error { return f.core.RemoveServer(server) }

// TakeOver makes this the device where the key works.
func (f *Friends) TakeOver() error { return f.core.TakeOver() }

// Contacts returns []friends.Contact as JSON.
func (f *Friends) Contacts() (string, error) {
	all, err := f.core.Contacts()
	if err != nil {
		return "", err
	}
	return toJSON(all), nil
}

// AddContact adds a friend, accepts a request or unblocks.
func (f *Friends) AddContact(contact, name string) error { return f.core.AddContact(contact, name) }

func (f *Friends) RenameContact(contact, name string) error {
	return f.core.RenameContact(contact, name)
}

// RemoveContact forgets a friend or declines a request, with the history.
func (f *Friends) RemoveContact(contact string) error { return f.core.RemoveContact(contact) }

func (f *Friends) Block(contact string) error { return f.core.Block(contact) }

func (f *Friends) Unblock(contact string) error { return f.core.Unblock(contact) }

// Send saves a text, sends it when it can and returns friends.Message as JSON.
func (f *Friends) Send(contact, text string) (string, error) {
	message, err := f.core.Send(contact, text)
	if err != nil {
		return "", err
	}
	return toJSON(message), nil
}

// Resend tries a failed message once more.
func (f *Friends) Resend(number int64) error { return f.core.Resend(number) }

// History returns []friends.Message as JSON: up to limit messages before the
// one with this number, the newest first. Zero starts from the end.
func (f *Friends) History(contact string, before int64, limit int) (string, error) {
	all, err := f.core.History(contact, before, limit)
	if err != nil {
		return "", err
	}
	return toJSON(all), nil
}

func (f *Friends) MarkRead(contact string) error { return f.core.MarkRead(contact) }

// DeleteMessage removes a message from this device only.
func (f *Friends) DeleteMessage(number int64) error { return f.core.DeleteMessage(number) }

func (f *Friends) DeleteHistory(contact string) error { return f.core.DeleteHistory(contact) }

// Backup returns the key, contacts and servers, encrypted with a password.
func (f *Friends) Backup(password string) ([]byte, error) { return f.core.Backup(password) }
