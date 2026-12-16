// Package sdkhost lets the applications of this repository build their
// client on package sdk while keeping what the public API leaves out: their
// own audio backend, the hooks that backend needs for device previews, and
// the whole settings file, including fields only they use. It hands out no
// client core: everything else goes through the *sdk.Client.
//
// Package sdk registers the constructor when it is linked; import sdk
// alongside this package.
package sdkhost

import (
	"context"
	"errors"
	"log"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/clientsettings"
)

// AudioBackend opens the devices of one voice session.
type AudioBackend interface {
	NewSession() audio.Session
}

// Config sets up a hosted client.
type Config struct {
	// DataDir holds client.seed, voice-pins.json, settings.json and
	// file-queue.json, in the formats the desktop has always used.
	DataDir string
	// Audio may be nil for a client without sound, as in tests.
	Audio             AudioBackend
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

// PreviewPipeline is what a native audio backend needs from the client to
// test the microphone and play sound previews on its own devices.
type PreviewPipeline interface {
	AudioConnectionState() (active, connected, captureAvailable bool)
	RunMicrophonePreview(context.Context, func(audio.CodecConfig) (audio.Recorder, error)) error
	SetMonitor(func([]int16))
	SoundPreviewSettings() (string, float32)
	PlaySoundPreviewInSession(context.Context, string) bool
	RenderSoundPreview(string, float32) [][]int16
	PlayAnnouncementPreviewInSession(context.Context) bool
	RenderAnnouncementPreview() [][]int16
	LogAudioDeviceChange()
}

// Host is a hosted client.
type Host struct {
	// Client is the *sdk.Client.
	Client   any
	Preview  PreviewPipeline
	Settings SettingsStore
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
