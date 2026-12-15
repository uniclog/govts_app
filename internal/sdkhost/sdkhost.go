// Package sdkhost lets the applications of this repository build their
// client on package sdk while keeping what the public API leaves out: their
// own audio backend, the client core for platform features (native audio
// previews, hotkeys, windows) and the whole settings file, including fields
// only they use.
//
// Package sdk registers the constructor when it is linked; import sdk
// alongside this package.
package sdkhost

import (
	"errors"
	"log"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/filequeue"
)

// Config sets up a hosted client.
type Config struct {
	// DataDir holds client.seed, voice-pins.json, settings.json and
	// file-queue.json, in the formats the desktop has always used.
	DataDir string
	// Audio may be nil for a client without sound, as in tests.
	Audio             clientcore.AudioBackend
	OnConnectionEnded func()
	Logger            *log.Logger
}

// SettingsStore reads and writes settings.json through the client's own
// copy, so the SDK and the host never overwrite each other. Load returns an
// error matching os.ErrNotExist when there was no file at start. Update
// changes fields in place under the client's lock and writes at once.
type SettingsStore interface {
	Load() (clientsettings.Settings, error)
	Update(change func(*clientsettings.Settings)) error
}

// Host is a hosted client.
type Host struct {
	// Client is the *sdk.Client.
	Client   any
	Core     *clientcore.App
	Files    *filequeue.FileQueue
	Settings SettingsStore
	// SaveAudio records the core's audio settings (gain, VAD, sounds,
	// deafen, announcements) after the host changed them on the core.
	SaveAudio func()
}

var open func(Config) (*Host, error)

// Register is called by package sdk.
func Register(constructor func(Config) (*Host, error)) { open = constructor }

// Open creates a hosted client.
func Open(config Config) (*Host, error) {
	if open == nil {
		return nil, errors.New("sdkhost: package sdk is not linked")
	}
	return open(config)
}
