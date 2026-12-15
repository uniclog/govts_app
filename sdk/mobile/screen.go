package sonoryx

import (
	"context"
	"encoding/json"
	"time"

	"uniclog.io/sonoryx/sdk/screen"
)

// screenTimeout bounds a signaling request: the server negotiates WebRTC
// before it answers.
const screenTimeout = 20 * time.Second

func screenContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), screenTimeout)
}

// Screens use WebRTC in the app (libwebrtc on Android, WebRTC.framework on
// iOS). Session descriptions are JSON {"type": "offer", "sdp": "…"}, as
// RTCSessionDescription serializes them. Before the first screen on a
// server, show MediaIdentity's fingerprint and call TrustMediaServer.

// MediaIdentity returns screen.Identity as JSON.
func (c *Client) MediaIdentity() (string, error) {
	ctx, cancel := timeout()
	defer cancel()
	identity, err := c.sdk.Screen().Identity(ctx)
	if err != nil {
		return "", err
	}
	return toJSON(identity), nil
}

// TrustMediaServer pins the key of the screen.Identity JSON the user
// confirmed.
func (c *Client) TrustMediaServer(identityJSON string) error {
	var identity screen.Identity
	if err := json.Unmarshal([]byte(identityJSON), &identity); err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Screen().Trust(ctx, identity)
}

// ScreenCapabilities returns the server's screen settings as JSON.
func (c *Client) ScreenCapabilities() (string, error) {
	ctx, cancel := timeout()
	defer cancel()
	data, err := c.sdk.Screen().Capabilities(ctx)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func description(value string) (screen.SessionDescription, error) {
	var d screen.SessionDescription
	err := json.Unmarshal([]byte(value), &d)
	return d, err
}

// WatchScreen subscribes to a stream from State.screenStreams with a
// receive-only offer and returns the answer as JSON. subscriberID is a
// random ID the app picks per view.
func (c *Client) WatchScreen(streamID, subscriberID, offerJSON string) (string, error) {
	id, err := parseID(streamID)
	if err != nil {
		return "", err
	}
	offer, err := description(offerJSON)
	if err != nil {
		return "", err
	}
	ctx, cancel := screenContext()
	defer cancel()
	answer, err := c.sdk.Screen().Watch(ctx, id, subscriberID, offer)
	if err != nil {
		return "", err
	}
	return toJSON(answer), nil
}

func (c *Client) StopWatching(streamID, subscriberID string) error {
	id, err := parseID(streamID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Screen().StopWatching(ctx, id, subscriberID)
}

// ShareScreen publishes the screen from a send-only offer and returns
// {"streamId": "…", "answer": {…}} as JSON.
func (c *Client) ShareScreen(offerJSON string) (string, error) {
	offer, err := description(offerJSON)
	if err != nil {
		return "", err
	}
	ctx, cancel := screenContext()
	defer cancel()
	id, answer, err := c.sdk.Screen().Share(ctx, offer)
	if err != nil {
		return "", err
	}
	return toJSON(struct {
		StreamID uint64                    `json:"streamId,string"`
		Answer   screen.SessionDescription `json:"answer"`
	}{id, answer}), nil
}

func (c *Client) StopSharing(streamID string) error {
	id, err := parseID(streamID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Screen().StopSharing(ctx, id)
}
