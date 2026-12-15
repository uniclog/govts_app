package wailsui

import (
	"errors"

	"uniclog.io/sonoryx/internal/clientsettings"
)

// connectionMu must be held. Verify the current TLS key immediately before
// publishing or subscribing, including callers that bypass the frontend check.
func (s *Service) verifiedMediaPin() (MediaTrustDTO, error) {
	identity, err := s.mediaServerIdentity()
	if err != nil {
		return MediaTrustDTO{}, err
	}
	if !identity.Trusted {
		return MediaTrustDTO{}, errors.New("media-key-confirmation-required")
	}
	return identity, nil
}

func mediaTrustServerKey(server string) string { return clientsettings.ServerKey(server) }

// settingsMu must be held. Conflicting legacy aliases deliberately produce a
// value that cannot match a single TLS fingerprint, requiring confirmation.
func (s *Service) mediaPinStateLocked(server string) string {
	return clientsettings.MediaPin(s.trustedMediaKeys, server)
}
