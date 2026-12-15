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
	clientapp "uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/mediasignal"
	"uniclog.io/sonoryx/sdk"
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
	chatContext := s.client.ChatContext()
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	identity, err := s.sdk.MediaIdentity(ctx)
	if err != nil {
		return MediaTrustDTO{}, err
	}
	if s.client.ChatContext() != chatContext {
		return MediaTrustDTO{}, errors.New("media-key-confirmation-expired")
	}
	log.Printf("media trust check: server=%s session_id=%d saved=%q presented=%s trusted=%t", identity.Server, identity.SessionID, identity.PreviousFingerprint, identity.Fingerprint, identity.Trusted)
	return MediaTrustDTO{
		sessionID: identity.SessionID, Fingerprint: identity.Fingerprint, Trusted: identity.Trusted, Known: identity.Known,
		Server: identity.Server, SessionID: formatUint64(identity.SessionID), Context: chatContext, PreviousFingerprint: identity.PreviousFingerprint,
	}, nil
}

// verifiedMediaPin checks the presented key right before publishing or
// subscribing, including callers that bypass the frontend check.
// connectionMu must be held.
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
	if err != nil || request.Context != s.client.ChatContext() {
		return errors.New("media-key-confirmation-expired")
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.sdk.TrustMediaServer(ctx, sdk.MediaIdentity{
		Server: request.Server, SessionID: sessionID, Fingerprint: request.Fingerprint, PreviousFingerprint: request.PreviousFingerprint,
	})
}

func (s *Service) ScreenCapabilities() (json.RawMessage, error) {
	sessionID, pin, err := s.mediaPin()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	signaling, err := s.client.MediaSignaling(sessionID)
	if err != nil {
		return nil, err
	}
	return signaling.Capabilities(ctx, pin)
}

func (s *Service) PublishScreen(offer mediasignal.SessionDescription) (clientapp.MediaPublishResult, error) {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	trust, err := s.verifiedMediaPin()
	if err != nil {
		return clientapp.MediaPublishResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	signaling, err := s.client.MediaSignaling(trust.sessionID)
	if err != nil {
		return clientapp.MediaPublishResult{}, err
	}
	return signaling.Publish(ctx, offer, trust.Fingerprint)
}

func (s *Service) SubscribeScreen(streamID, subscriberID string, offer mediasignal.SessionDescription) (clientapp.MediaSubscribeResult, error) {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	trust, err := s.verifiedMediaPin()
	if err != nil {
		return clientapp.MediaSubscribeResult{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	signaling, err := s.client.MediaSignaling(trust.sessionID)
	if err != nil {
		return clientapp.MediaSubscribeResult{}, err
	}
	return signaling.Subscribe(ctx, streamID, subscriberID, offer, trust.Fingerprint)
}

func (s *Service) StopScreen(streamID string) error {
	sessionID, pin, err := s.mediaPin()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	return s.client.StopScreen(ctx, sessionID, streamID, pin)
}
func (s *Service) UnsubscribeScreen(streamID, subscriberID string) error {
	sessionID, pin, err := s.mediaPin()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), operationTimeout)
	defer cancel()
	signaling, err := s.client.MediaSignaling(sessionID)
	if err != nil {
		return err
	}
	return signaling.Unsubscribe(ctx, streamID, subscriberID, pin)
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

// mediaPin is the session and the single pinned key of the current server,
// without asking the server, for stop requests.
func (s *Service) mediaPin() (uint64, string, error) {
	sessionID := s.client.Snapshot().SessionID
	settings, _ := s.settings.Load()
	s.settingsMu.RLock()
	pin := clientsettings.MediaPin(settings.TrustedMediaKeys, s.serverAddress)
	s.settingsMu.RUnlock()
	if strings.Contains(pin, "\n") {
		return 0, "", errors.New("media-key-confirmation-required")
	}
	if pin == "" {
		return 0, "", errors.New("media-сервер ещё не подтверждён")
	}
	return sessionID, pin, nil
}
