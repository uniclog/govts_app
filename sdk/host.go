package sdk

import (
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk/internal/profile"
)

func init() { sdkhost.Register(openHosted) }

// openHosted builds a client for an application of this repository: its own
// audio backend, the seed file the desktop has always used, and the core and
// settings handed back for what the public API leaves out.
func openHosted(config sdkhost.Config) (*sdkhost.Host, error) {
	if config.DataDir == "" {
		return nil, errors.New("sdkhost: DataDir is required")
	}
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return nil, err
	}
	if config.Logger == nil {
		config.Logger = log.New(io.Discard, "", 0)
	}
	client := newClient(config.DataDir, config.Logger, clientcore.Options{
		Audio:             config.Audio,
		Logger:            config.Logger,
		OnConnectionEnded: config.OnConnectionEnded,
		IdentityPath:      filepath.Join(config.DataDir, "client.seed"),
		PinsPath:          filepath.Join(config.DataDir, "voice-pins.json"),
	})
	return &sdkhost.Host{Client: client, Core: client.core, Files: client.queue, Settings: hostStore{client.profile}, SaveAudio: client.saveAudio}, nil
}

// hostStore writes the host's own fields at once.
type hostStore struct{ *profile.Store }

func (s hostStore) Update(change func(*clientsettings.Settings)) error { return s.UpdateNow(change) }
