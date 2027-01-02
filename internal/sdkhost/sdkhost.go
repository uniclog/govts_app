// Package sdkhost lets the applications of this repository build their
// client on package sdk while keeping what the public API leaves out: their
// own audio backend, the hooks that backend needs for device previews, the
// file proxy of the web gateway and the whole settings file, including fields
// only they use. It hands out no client core: everything else goes through
// the *sdk.Client.
//
// Package sdk registers the constructor when it is linked; import sdk
// alongside this package.
package sdkhost

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/fileapi"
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
	// IdentityPath and PinsPath replace DataDir/client.seed and
	// DataDir/voice-pins.json: the web gateway keeps each account's seed
	// where it was provisioned and shares one pin file between accounts.
	IdentityPath string
	PinsPath     string
}

// FileProxy passes the browser's file requests of the web gateway to the
// server: attachment downloads with their HTTP headers and resumable
// uploads in the chunks the page sends. expected is the account chat
// context (Client.Chat().Context()); a request fails when it changed.
type FileProxy interface {
	Request(ctx context.Context, expected, method, path string, body io.Reader, headers map[string]string) (*http.Response, func(), error)
	StartUpload(ctx context.Context, expected string, input fileapi.FileUpload) (fileapi.FileUpload, error)
	UploadStatus(ctx context.Context, expected, id string) (fileapi.FileUpload, error)
	WriteChunk(ctx context.Context, expected, id string, offset int64, chunk []byte) (fileapi.FileUpload, error)
	FinishUpload(ctx context.Context, expected, id string) (fileapi.FileUpload, error)
	CancelUpload(ctx context.Context, expected, id string) error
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
// test the microphone, play sound previews and signal calls.
type PreviewPipeline interface {
	AudioConnectionState() (active, connected, captureAvailable bool)
	RunMicrophonePreview(context.Context, func(audio.CodecConfig) (audio.Recorder, error)) error
	SetMonitor(func([]int16))
	SoundPreviewSettings() (string, float32)
	// CallCue returns PCM for local playback or nil when the mixer handles
	// the cue or the user's sound settings silence it.
	CallCue(phase string) []int16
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
	Files    FileProxy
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
