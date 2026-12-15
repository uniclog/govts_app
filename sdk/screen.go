package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"

	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/mediasignal"
)

// Screen sharing runs over WebRTC between the app and the server's SFU. The
// SDK does the signaling: the app creates the peer connection (libwebrtc on
// Android, WebRTC.framework on iOS, Pion in Go), passes its offer here and
// applies the answer. The media server proves itself with a TLS key that the
// user pins once per server (MediaIdentity, TrustMediaServer).

// SessionDescription is a WebRTC offer or answer.
type SessionDescription struct {
	Type string `json:"type"` // "offer" or "answer"
	SDP  string `json:"sdp"`
}

// MediaIdentity is the media server's TLS key as presented now and as pinned.
type MediaIdentity struct {
	Server    string `json:"server"`
	SessionID uint64 `json:"sessionId,string"`
	// Fingerprint is the key the server presents now.
	Fingerprint string `json:"fingerprint"`
	// PreviousFingerprint is the pinned key, "" when the server is new.
	PreviousFingerprint string `json:"previousFingerprint"`
	// Trusted: the presented key is the pinned one; screens work.
	Trusted bool `json:"trusted"`
	// Known: a key was pinned before. Known and not Trusted means the key
	// changed: ask the user before TrustMediaServer.
	Known bool `json:"known"`
}

var (
	errMediaExpired   = errors.New("media-key-confirmation-expired")
	errMediaChanged   = errors.New("media-key-changed-again")
	errMediaUntrusted = errors.New("media-key-confirmation-required")
)

func toWire(d SessionDescription) mediasignal.SessionDescription {
	return mediasignal.SessionDescription{Type: d.Type, SDP: d.SDP}
}

func fromWire(d mediasignal.SessionDescription) SessionDescription {
	return SessionDescription{Type: d.Type, SDP: d.SDP}
}

// pinnedMediaKey is the saved fingerprint of server. Old entries under other
// spellings of the same address count too; disagreeing ones yield a value no
// key matches, so the user confirms again.
func pinnedMediaKey(saved map[string]string, server string) string {
	unique := map[string]struct{}{}
	for address, fingerprint := range saved {
		if fingerprint != "" && serverKey(address) == server {
			unique[fingerprint] = struct{}{}
		}
	}
	list := make([]string, 0, len(unique))
	for fingerprint := range unique {
		list = append(list, fingerprint)
	}
	sort.Strings(list)
	return strings.Join(list, "\n")
}

// mediaState is the session and pin the identity check binds to.
func (c *Client) mediaState() (MediaIdentity, error) {
	view := c.core.Snapshot()
	if statusFrom(view.ConnectionStatus) != StatusConnected || view.SessionID == 0 {
		return MediaIdentity{}, errMediaExpired
	}
	server := c.currentServer()
	return MediaIdentity{Server: server, SessionID: view.SessionID, PreviousFingerprint: pinnedMediaKey(c.profile.read().TrustedMediaKeys, server)}, nil
}

func sameMediaState(a, b MediaIdentity) bool {
	return a.Server == b.Server && a.SessionID == b.SessionID && a.PreviousFingerprint == b.PreviousFingerprint
}

// MediaIdentity asks the media server for its key and compares it with the
// pinned one.
func (c *Client) MediaIdentity(ctx context.Context) (MediaIdentity, error) {
	identity, err := c.mediaState()
	if err != nil {
		return MediaIdentity{}, err
	}
	signaling, err := c.core.MediaSignaling(identity.SessionID)
	if err != nil {
		return MediaIdentity{}, err
	}
	fingerprint, err := signaling.Fingerprint(ctx)
	if err != nil {
		return MediaIdentity{}, err
	}
	current, err := c.mediaState()
	if err != nil || !sameMediaState(identity, current) {
		return MediaIdentity{}, errMediaExpired
	}
	identity.Fingerprint = fingerprint
	identity.Trusted = identity.PreviousFingerprint == fingerprint
	identity.Known = identity.PreviousFingerprint != ""
	return identity, nil
}

// TrustMediaServer pins the key of identity, as MediaIdentity returned it
// and the user confirmed it. It fails if the session, the pin or the
// presented key changed meanwhile.
func (c *Client) TrustMediaServer(ctx context.Context, identity MediaIdentity) error {
	actual, err := c.MediaIdentity(ctx)
	if err != nil {
		return err
	}
	if !sameMediaState(identity, actual) {
		return errMediaExpired
	}
	if actual.Fingerprint != identity.Fingerprint {
		return errMediaChanged
	}
	if !c.core.WithCurrentSession(actual.SessionID, func() {
		c.profile.update(func(s *clientsettings.Settings) {
			if s.TrustedMediaKeys == nil {
				s.TrustedMediaKeys = make(map[string]string)
			}
			for address := range s.TrustedMediaKeys {
				if serverKey(address) == actual.Server {
					delete(s.TrustedMediaKeys, address)
				}
			}
			s.TrustedMediaKeys[actual.Server] = actual.Fingerprint
		})
	}) {
		return errMediaExpired
	}
	return c.profile.flush()
}

// verifiedMedia checks the presented key against the pin right before a
// publish or subscribe.
func (c *Client) verifiedMedia(ctx context.Context) (MediaIdentity, error) {
	identity, err := c.MediaIdentity(ctx)
	if err != nil {
		return MediaIdentity{}, err
	}
	if !identity.Trusted {
		return MediaIdentity{}, errMediaUntrusted
	}
	return identity, nil
}

// pinnedMedia returns the session and the single pinned key, without asking
// the server, for stop requests.
func (c *Client) pinnedMedia() (uint64, string, error) {
	state, err := c.mediaState()
	if err != nil {
		return 0, "", err
	}
	if state.PreviousFingerprint == "" || strings.Contains(state.PreviousFingerprint, "\n") {
		return 0, "", errMediaUntrusted
	}
	return state.SessionID, state.PreviousFingerprint, nil
}

// ScreenCapabilities returns the server's screen settings (codecs, limits)
// as JSON.
func (c *Client) ScreenCapabilities(ctx context.Context) (json.RawMessage, error) {
	session, pin, err := c.pinnedMedia()
	if err != nil {
		return nil, err
	}
	signaling, err := c.core.MediaSignaling(session)
	if err != nil {
		return nil, err
	}
	return signaling.Capabilities(ctx, pin)
}

// WatchScreen subscribes to another participant's screen stream (an ID from
// State.ScreenStreams). subscriberID names this viewer; pick a new random one
// per view. The app applies the returned answer to its peer connection.
func (c *Client) WatchScreen(ctx context.Context, streamID uint64, subscriberID string, offer SessionDescription) (SessionDescription, error) {
	identity, err := c.verifiedMedia(ctx)
	if err != nil {
		return SessionDescription{}, err
	}
	signaling, err := c.core.MediaSignaling(identity.SessionID)
	if err != nil {
		return SessionDescription{}, err
	}
	result, err := signaling.Subscribe(ctx, formatID(streamID), subscriberID, toWire(offer), identity.Fingerprint)
	if err != nil {
		return SessionDescription{}, err
	}
	return fromWire(result.Answer), nil
}

// StopWatching ends a WatchScreen subscription.
func (c *Client) StopWatching(ctx context.Context, streamID uint64, subscriberID string) error {
	session, pin, err := c.pinnedMedia()
	if err != nil {
		return err
	}
	signaling, err := c.core.MediaSignaling(session)
	if err != nil {
		return err
	}
	return signaling.Unsubscribe(ctx, formatID(streamID), subscriberID, pin)
}

// ShareScreen publishes the local screen. The offer must carry the video
// track (and optionally audio); the app applies the returned answer.
func (c *Client) ShareScreen(ctx context.Context, offer SessionDescription) (uint64, SessionDescription, error) {
	identity, err := c.verifiedMedia(ctx)
	if err != nil {
		return 0, SessionDescription{}, err
	}
	signaling, err := c.core.MediaSignaling(identity.SessionID)
	if err != nil {
		return 0, SessionDescription{}, err
	}
	result, err := signaling.Publish(ctx, toWire(offer), identity.Fingerprint)
	if err != nil {
		return 0, SessionDescription{}, err
	}
	id, err := parseID(result.StreamID)
	if err != nil {
		return 0, SessionDescription{}, errors.New("server returned an invalid stream ID")
	}
	return id, fromWire(result.Answer), nil
}

// StopSharing ends a ShareScreen stream.
func (c *Client) StopSharing(ctx context.Context, streamID uint64) error {
	session, pin, err := c.pinnedMedia()
	if err != nil {
		return err
	}
	return c.core.StopScreen(ctx, session, formatID(streamID), pin)
}
