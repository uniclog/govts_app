//go:build !noscreen

package wailsui

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/internal/mediasignal"
	"uniclog.io/sonoryx/sdk/screen"
)

type MediaTrustDTO struct {
	sessionID           uint64
	Fingerprint         string `json:"fingerprint"`
	Trusted             bool   `json:"trusted"`
	Known               bool   `json:"known"`
	Server              string `json:"server"`
	SessionID           string `json:"sessionId"`
	Context             string `json:"context"`
	PreviousFingerprint string `json:"previousFingerprint"`
}

func (s *Service) MediaServerIdentity() (MediaTrustDTO, error) {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	return s.mediaServerIdentity()
}

// mediaServerIdentity asks the media server for its TLS key through the
// SDK, which compares it with the pin it keeps for this server.
func (s *Service) mediaServerIdentity() (MediaTrustDTO, error) {
	chatContext := s.sdk.Screen().Context()
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	identity, err := s.sdk.Screen().Identity(ctx)
	if err != nil {
		return MediaTrustDTO{}, err
	}
	if s.sdk.Screen().Context() != chatContext {
		return MediaTrustDTO{}, errors.New("media-key-confirmation-expired")
	}
	log.Printf("media trust check: server=%s session_id=%d saved=%q presented=%s trusted=%t", identity.Server, identity.SessionID, identity.PreviousFingerprint, identity.Fingerprint, identity.Trusted)
	return MediaTrustDTO{
		sessionID: identity.SessionID, Fingerprint: identity.Fingerprint, Trusted: identity.Trusted, Known: identity.Known,
		Server: identity.Server, SessionID: formatUint64(identity.SessionID), Context: chatContext, PreviousFingerprint: identity.PreviousFingerprint,
	}, nil
}

// TrustMediaServer retains first-use compatibility. Replacing an existing pin
// requires the server, session and previous fingerprint shown in the dialog.
func (s *Service) TrustMediaServer(fingerprint string) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	identity, err := s.mediaServerIdentity()
	if err != nil {
		return err
	}
	if identity.Fingerprint != strings.TrimSpace(fingerprint) {
		return errors.New("media-key-changed-again")
	}
	if identity.Known && !identity.Trusted {
		return errors.New("media-key-confirmation-required")
	}
	return s.confirmMediaServerIdentity(identity)
}

func (s *Service) ConfirmMediaServerIdentity(request MediaTrustDTO) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	return s.confirmMediaServerIdentity(request)
}

// confirmMediaServerIdentity pins the key the user saw. The SDK refuses it
// when the session, the pin or the presented key changed since.
func (s *Service) confirmMediaServerIdentity(request MediaTrustDTO) error {
	sessionID, err := parseUint64(request.SessionID, "sessionId", false)
	if err != nil || request.Context != s.sdk.Screen().Context() {
		return errors.New("media-key-confirmation-expired")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Screen().Trust(ctx, screen.Identity{
		Server: request.Server, SessionID: sessionID, Fingerprint: request.Fingerprint, PreviousFingerprint: request.PreviousFingerprint,
	})
}

// The screen calls below go through the SDK, which checks the presented
// media key against the pin right before publishing or subscribing, and
// sends stop requests with the pinned key.

func (s *Service) ScreenCapabilities() (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return s.sdk.Screen().Capabilities(ctx)
}

func (s *Service) PublishScreen(offer mediasignal.SessionDescription) (MediaPublishResult, error) {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	id, answer, err := s.sdk.Screen().Share(ctx, screen.SessionDescription(offer))
	if err != nil {
		return MediaPublishResult{}, err
	}
	return MediaPublishResult{StreamID: formatUint64(id), Answer: mediasignal.SessionDescription(answer)}, nil
}

func (s *Service) SubscribeScreen(streamID, subscriberID string, offer mediasignal.SessionDescription) (MediaSubscribeResult, error) {
	id, err := parseUint64(streamID, "streamId", false)
	if err != nil {
		return MediaSubscribeResult{}, err
	}
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	answer, err := s.sdk.Screen().Watch(ctx, id, subscriberID, screen.SessionDescription(offer))
	if err != nil {
		return MediaSubscribeResult{}, err
	}
	return MediaSubscribeResult{Answer: mediasignal.SessionDescription(answer)}, nil
}

func (s *Service) StopScreen(streamID string) error {
	id, err := parseUint64(streamID, "streamId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Screen().StopSharing(ctx, id)
}

func (s *Service) UnsubscribeScreen(streamID, subscriberID string) error {
	id, err := parseUint64(streamID, "streamId", false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.Screen().StopWatching(ctx, id, subscriberID)
}

func (s *Service) OpenScreenWindow(streamID, ownerName string) error {
	if _, err := parseUint64(streamID, "streamId", false); err != nil {
		return err
	}
	app := application.Get()
	if app == nil {
		return errors.New("application is not ready")
	}
	name := "screen-" + streamID
	if existing, ok := app.Window.Get(name); ok {
		existing.Focus()
		return nil
	}
	ownerName = strings.TrimSpace(ownerName)
	if ownerName == "" {
		ownerName = "Участник"
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             name,
		Title:            "Демонстрация экрана — " + ownerName,
		Width:            1280,
		Height:           800,
		MinWidth:         640,
		MinHeight:        420,
		BackgroundColour: application.NewRGB(8, 12, 20),
		URL:              "/?screen=" + url.QueryEscape(streamID) + "&owner=" + url.QueryEscape(ownerName) + "&nonce=" + strconv.FormatInt(time.Now().UnixNano(), 10),
	})
	return nil
}

// without asking the server, for stop requests.

// MediaPublishResult is the media server's answer to a screen share.
type MediaPublishResult struct {
	StreamID string                         `json:"streamId"`
	Answer   mediasignal.SessionDescription `json:"answer"`
}

// MediaSubscribeResult is the media server's answer to watching a stream.
type MediaSubscribeResult struct {
	Answer mediasignal.SessionDescription `json:"answer"`
}
