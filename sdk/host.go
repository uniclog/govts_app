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
// audio backend, the seed file the desktop has always used (or the paths the
// host names), and the settings file, the preview hooks and the file proxy
// handed back.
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
	if config.IdentityPath == "" {
		config.IdentityPath = filepath.Join(config.DataDir, "client.seed")
	}
	if config.PinsPath == "" {
		config.PinsPath = filepath.Join(config.DataDir, "voice-pins.json")
	}
	client := newClient(config.DataDir, config.Logger, nil, clientcore.Options{
		Audio:             config.Audio,
		Logger:            config.Logger,
		OnConnectionEnded: config.OnConnectionEnded,
		IdentityPath:      config.IdentityPath,
		PinsPath:          config.PinsPath,
	})
	return &sdkhost.Host{Client: client, Preview: client.core, Settings: hostStore{client.profile}, Files: client.core.FileTransfers()}, nil
}

// hostStore writes the host's own fields at once.
type hostStore struct{ *profile.Store }

func (s hostStore) Update(change func(*clientsettings.Settings)) error { return s.UpdateNow(change) }
