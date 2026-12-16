// Package screen is screen sharing signaling for a Sonoryx client. The app
// runs the WebRTC peer; this package checks the media server's TLS key
// against the pinned one and exchanges offers and answers. Get it from
// sdk.Client.Screen.
package screen

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/mediasignal"
	"uniclog.io/sonoryx/sdk/internal/profile"
	"uniclog.io/sonoryx/sdk/internal/wire"
)

// SessionDescription is a WebRTC offer or answer.
type SessionDescription struct {
	Type string `json:"type"` // "offer" or "answer"
	SDP  string `json:"sdp"`
}

// Identity is the media server's TLS key as presented now and as pinned.
type Identity struct {
	Server    string `json:"server"`
	SessionID uint64 `json:"sessionId,string"`
	// Fingerprint is the key the server presents now.
	Fingerprint string `json:"fingerprint"`
	// PreviousFingerprint is the pinned key, "" when the server is new.
	PreviousFingerprint string `json:"previousFingerprint"`
	// Trusted: the presented key is the pinned one; screens work.
	Trusted bool `json:"trusted"`
	// Known: a key was pinned before. Known and not Trusted means the key
	// changed: ask the user before Trust.
	Known bool `json:"known"`
}

// Media key errors. Their texts are stable codes an app may translate.
var (
	// ErrExpired: the session, the server or the pinned key changed since
	// the identity was read; read it again.
	ErrExpired = errors.New("media-key-confirmation-expired")
	// ErrKeyChanged: the server presents another key than the one shown.
	ErrKeyChanged = errors.New("media-key-changed-again")
	// ErrUntrusted: the presented key is not the pinned one; ask the user
	// and call Trust.
	ErrUntrusted = errors.New("media-key-confirmation-required")
)

// Client signals screen streams over the connection of an sdk.Client.
type Client struct {
	core    *clientcore.App
	profile *profile.Store
	server  func() string
}

// New is for package sdk. server returns the current server's history key.
func New(core *clientcore.App, store *profile.Store, server func() string) *Client {
	return &Client{core: core, profile: store, server: server}
}

func toWire(d SessionDescription) mediasignal.SessionDescription {
	return mediasignal.SessionDescription{Type: d.Type, SDP: d.SDP}
}

func fromWire(d mediasignal.SessionDescription) SessionDescription {
	return SessionDescription{Type: d.Type, SDP: d.SDP}
}

// state is the session and pin the identity check binds to.
func (c *Client) state() (Identity, error) {
	session := c.core.ConnectedSession()
	if session == 0 {
		return Identity{}, ErrExpired
	}
	server := c.server()
	return Identity{Server: server, SessionID: session, PreviousFingerprint: c.profile.MediaPin(server)}, nil
}

func sameState(a, b Identity) bool {
	return a.Server == b.Server && a.SessionID == b.SessionID && a.PreviousFingerprint == b.PreviousFingerprint
}

// Identity asks the media server for its key and compares it with the
// pinned one.
func (c *Client) Identity(ctx context.Context) (Identity, error) {
	identity, err := c.state()
	if err != nil {
		return Identity{}, err
	}
	signaling, err := c.core.MediaSignaling(identity.SessionID)
	if err != nil {
		return Identity{}, err
	}
	fingerprint, err := signaling.Fingerprint(ctx)
	if err != nil {
		return Identity{}, err
	}
	current, err := c.state()
	if err != nil || !sameState(identity, current) {
		return Identity{}, ErrExpired
	}
	identity.Fingerprint = fingerprint
	identity.Trusted = identity.PreviousFingerprint == fingerprint
	identity.Known = identity.PreviousFingerprint != ""
	return identity, nil
}

// Trust pins the key of identity, as Identity returned it
// and the user confirmed it. It fails if the session, the pin or the
// presented key changed meanwhile.
func (c *Client) Trust(ctx context.Context, identity Identity) error {
	actual, err := c.Identity(ctx)
	if err != nil {
		return err
	}
	if !sameState(identity, actual) {
		return ErrExpired
	}
	if actual.Fingerprint != identity.Fingerprint {
		return ErrKeyChanged
	}
	if !c.core.WithCurrentSession(actual.SessionID, func() {
		c.profile.Update(func(s *clientsettings.Settings) {
			s.TrustedMediaKeys = clientsettings.SetMediaPin(s.TrustedMediaKeys, actual.Server, actual.Fingerprint)
		})
	}) {
		return ErrExpired
	}
	return c.profile.Flush()
}

// verifiedMedia checks the presented key against the pin right before a
// publish or subscribe.
func (c *Client) verifiedMedia(ctx context.Context) (Identity, error) {
	identity, err := c.Identity(ctx)
	if err != nil {
		return Identity{}, err
	}
	if !identity.Trusted {
		return Identity{}, ErrUntrusted
	}
	return identity, nil
}

// pinnedMedia returns the session and the single pinned key, without asking
// the server, for stop requests.
func (c *Client) pinnedMedia() (uint64, string, error) {
	state, err := c.state()
	if err != nil {
		return 0, "", err
	}
	if state.PreviousFingerprint == "" || strings.Contains(state.PreviousFingerprint, "\n") {
		return 0, "", ErrUntrusted
	}
	return state.SessionID, state.PreviousFingerprint, nil
}

// Capabilities returns the server's screen settings (codecs, limits)
// as JSON.
func (c *Client) Capabilities(ctx context.Context) (json.RawMessage, error) {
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

// Watch subscribes to another participant's screen stream (an ID from
// State.ScreenStreams). subscriberID names this viewer; pick a new random one
// per view. The app applies the returned answer to its peer connection.
func (c *Client) Watch(ctx context.Context, streamID uint64, subscriberID string, offer SessionDescription) (SessionDescription, error) {
	identity, err := c.verifiedMedia(ctx)
	if err != nil {
		return SessionDescription{}, err
	}
	signaling, err := c.core.MediaSignaling(identity.SessionID)
	if err != nil {
		return SessionDescription{}, err
	}
	result, err := signaling.Subscribe(ctx, wire.FormatID(streamID), subscriberID, toWire(offer), identity.Fingerprint)
	if err != nil {
		return SessionDescription{}, err
	}
	return fromWire(result.Answer), nil
}

// StopWatching ends a Watch subscription.
func (c *Client) StopWatching(ctx context.Context, streamID uint64, subscriberID string) error {
	session, pin, err := c.pinnedMedia()
	if err != nil {
		return err
	}
	signaling, err := c.core.MediaSignaling(session)
	if err != nil {
		return err
	}
	return signaling.Unsubscribe(ctx, wire.FormatID(streamID), subscriberID, pin)
}

// Share publishes the local screen. The offer must carry the video
// track (and optionally audio); the app applies the returned answer.
func (c *Client) Share(ctx context.Context, offer SessionDescription) (uint64, SessionDescription, error) {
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
	id, err := strconv.ParseUint(result.StreamID, 10, 64)
	if err != nil {
		return 0, SessionDescription{}, errors.New("server returned an invalid stream ID")
	}
	return id, fromWire(result.Answer), nil
}

// StopSharing ends a Share stream.
func (c *Client) StopSharing(ctx context.Context, streamID uint64) error {
	session, pin, err := c.pinnedMedia()
	if err != nil {
		return err
	}
	return c.core.StopScreen(ctx, session, wire.FormatID(streamID), pin)
}

// Context names the connected server for media checks: it changes with the
// server, not with the account. Pass it back to compare after a dialog.
func (c *Client) Context() string { return c.core.ChatContext() }
