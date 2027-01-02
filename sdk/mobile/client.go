// Package sonoryx is the Sonoryx client SDK for Android and iOS, built with
// gomobile bind:
//
//	gomobile bind -target=android -androidapi 26 -javapkg io.uniclog -o sonoryx.aar ./sdk/mobile
//	gomobile bind -target=ios -o Sonoryx.xcframework ./sdk/mobile
//
// The API uses only types gomobile can bind. Structured data travels as JSON
// in the shapes of package sdk and its feature packages (sdk.State,
// chat.Page, files.Task, …); 64-bit IDs are
// decimal strings, because session IDs use the whole unsigned range.
//
// The guide for Android developers is docs/android-sdk.md.
package sonoryx

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/servers"
	"uniclog.io/sonoryx/sdk/voice"
)

// operationTimeout bounds a request to the server made from the app.
const operationTimeout = 10 * time.Second

// stateInterval is the shortest time between two OnStateChanged calls:
// speaking indicators change every frame, the UI needs far fewer updates.
const stateInterval = 50 * time.Millisecond

// filesInterval is the shortest time between two OnFilesChanged calls: a
// transfer reports every chunk.
const filesInterval = 200 * time.Millisecond

// KeyStore keeps the client's 32-byte Ed25519 seed, for example wrapped by
// the Android Keystore or in the iOS Keychain. LoadSeed returns null (or an
// empty array) when there is none yet.
type KeyStore interface {
	LoadSeed() ([]byte, error)
	SaveSeed(seed []byte) error
}

// Listener receives changes. Calls come from Go threads, one at a time per
// kind; post them to the UI thread.
type Listener interface {
	// OnStateChanged receives sdk.State as JSON.
	OnStateChanged(stateJSON string)
	// OnEvent receives one diag.Event (an event log entry) as JSON.
	OnEvent(eventJSON string)
	// OnMemberJoined receives sdk.MemberEvent as JSON: someone else entered
	// the local channel.
	OnMemberJoined(eventJSON string)
	// OnServerKeyChanged receives sdk.ServerKeyChange as JSON. The
	// connection waits until TrustServerKey or Disconnect.
	OnServerKeyChanged(changeJSON string)
	// OnFilesChanged receives the transfers of this server and account,
	// []files.Task, as JSON after one is added, advances, finishes or is
	// removed; at most every 200 ms.
	OnFilesChanged(tasksJSON string)
}

// Client is a connection to one server at a time.
type Client struct {
	sdk    *sdk.Client
	audio  *deviceAdapter
	cancel context.CancelFunc
	wg     sync.WaitGroup

	previews previews
}

type keyStore struct{ KeyStore }

func (s keyStore) LoadSeed() ([]byte, error) {
	seed, err := s.KeyStore.LoadSeed()
	if len(seed) == 0 {
		return nil, err
	}
	return seed, err
}

// NewClient creates a client. dataDir is a private app directory (Android:
// Context.getFilesDir(); iOS: Application Support). keys may be null to keep
// the seed in dataDir. listener may be null.
func NewClient(dataDir string, audio AudioDevice, keys KeyStore, listener Listener) (*Client, error) {
	if audio == nil {
		return nil, errors.New("audio device is required")
	}
	adapter := &deviceAdapter{device: audio}
	config := sdk.Config{DataDir: dataDir, Audio: adapter}
	if keys != nil {
		config.Identity = keyStore{keys}
	}
	client, err := sdk.New(config)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{sdk: client, audio: adapter, cancel: cancel}
	if listener != nil {
		c.listen(ctx, listener)
	}
	return c, nil
}

func (c *Client) listen(ctx context.Context, listener Listener) {
	states, stopStates := c.sdk.Subscribe(ctx)
	events, stopEvents := c.sdk.Diag().SubscribeEvents(ctx)
	members, stopMembers := c.sdk.SubscribeMembers(ctx)
	files, stopFiles := c.sdk.Files().Subscribe(ctx)
	c.wg.Add(4)
	go func() {
		defer c.wg.Done()
		defer stopFiles()
		for range files {
			listener.OnFilesChanged(toJSON(c.sdk.Files().List()))
			select {
			case <-ctx.Done():
				return
			case <-time.After(filesInterval):
			}
		}
	}()
	go func() {
		defer c.wg.Done()
		defer stopStates()
		for range states {
			listener.OnStateChanged(toJSON(c.sdk.State()))
			select {
			case <-ctx.Done():
				return
			case <-time.After(stateInterval):
			}
		}
	}()
	go func() {
		defer c.wg.Done()
		defer stopEvents()
		var last uint64
		var announcedKey string
		for range events {
			for _, event := range c.sdk.Diag().Events(last) {
				last = event.Sequence
				listener.OnEvent(toJSON(event))
			}
			// The core records a key change in the log as it starts waiting.
			if change := c.sdk.PendingServerKey(); change != nil && change.NewFingerprint != announcedKey {
				announcedKey = change.NewFingerprint
				listener.OnServerKeyChanged(toJSON(change))
			} else if change == nil {
				announcedKey = ""
			}
		}
	}()
	go func() {
		defer c.wg.Done()
		defer stopMembers()
		for event := range members {
			listener.OnMemberJoined(toJSON(event))
		}
	}()
}

func toJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return "null"
	}
	return string(data)
}

func parseID(value string) (uint64, error) {
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, errors.New("ID must be a decimal number")
	}
	return id, nil
}

func timeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), operationTimeout)
}

// Version is the client version reported to servers.
func Version() string { return sdk.Version() }

// NoiseSuppressionAvailable reports whether this build carries RNNoise.
func NoiseSuppressionAvailable() bool { return voice.NoiseSuppressionAvailable() }

// ValidateServerAddress checks an IP or DNS name with an optional port, without DNS lookup.
func ValidateServerAddress(server string) error { return servers.Validate(server) }

// Connect starts connecting and returns at once; OnStateChanged reports the
// progress and LastError why a connection ended. An empty name uses the
// saved display name; the server joins the history (Servers).
func (c *Client) Connect(name, server, password string) error {
	return c.sdk.Connect(sdk.ConnectOptions{Name: name, Server: server, Password: password})
}

// Disconnect ends the connection.
func (c *Client) Disconnect() error {
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Disconnect(ctx)
}

// Close disconnects, stops the listener and releases the client.
func (c *Client) Close() error {
	ctx, cancel := timeout()
	defer cancel()
	c.previews.stopAll()
	err := c.sdk.Close(ctx)
	c.cancel()
	c.wg.Wait()
	return err
}

// NetworkChanged reconnects on a new socket and returns to the same channel.
// Call it from the platform's network callback (Android
// ConnectivityManager.NetworkCallback, iOS NWPathMonitor) when the default
// network changes.
func (c *Client) NetworkChanged() error {
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.NetworkChanged(ctx)
}

// SetMicrophoneAvailable tells the session that the microphone was lost
// (permission revoked, device gone) or came back; while it is lost the
// client sends no voice instead of failing.
func (c *Client) SetMicrophoneAvailable(available bool) { c.audio.setCaptureAvailable(available) }

// State returns sdk.State as JSON.
func (c *Client) State() string { return toJSON(c.sdk.State()) }

// Stats returns diag.Stats as JSON.
func (c *Client) Stats() string { return toJSON(c.sdk.Diag().Stats()) }

// AudioMeter returns diag.AudioMeter as JSON; poll it for a level indicator.
func (c *Client) AudioMeter() string { return toJSON(c.sdk.Diag().AudioMeter()) }

// LastError is why the last connection ended, or "".
func (c *Client) LastError() string { return c.sdk.LastError() }

// PendingServerKey returns the awaited sdk.ServerKeyChange as JSON, or "".
func (c *Client) PendingServerKey() string {
	change := c.sdk.PendingServerKey()
	if change == nil {
		return ""
	}
	return toJSON(change)
}

// TrustServerKey accepts the new server key after the user compared the
// fingerprints.
func (c *Client) TrustServerKey(endpoint, fingerprint string) error {
	return c.sdk.TrustServerKey(endpoint, fingerprint)
}

func (c *Client) JoinChannel(channelID string) error {
	id, err := parseID(channelID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.JoinChannel(ctx, id)
}

func (c *Client) SetMuted(muted bool) error       { return c.sdk.Voice().SetMuted(muted) }
func (c *Client) SetDeafened(deafened bool) error { return c.sdk.Voice().SetDeafened(deafened) }

func (c *Client) SetAway(away bool) error {
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Voice().SetAway(ctx, away)
}

func (c *Client) Wake(sessionID string) error {
	id, err := parseID(sessionID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Voice().Wake(ctx, id)
}

func (c *Client) Kick(sessionID string) error {
	id, err := parseID(sessionID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().Kick(ctx, id)
}

func (c *Client) Ban(sessionID string) error {
	id, err := parseID(sessionID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().Ban(ctx, id)
}

func (c *Client) Move(sessionID, channelID string) error {
	session, err := parseID(sessionID)
	if err != nil {
		return err
	}
	channel, err := parseID(channelID)
	if err != nil {
		return err
	}
	ctx, cancel := timeout()
	defer cancel()
	return c.sdk.Admin().Move(ctx, session, channel)
}

func (c *Client) SetParticipantVolume(sessionID string, volume float32) error {
	id, err := parseID(sessionID)
	if err != nil {
		return err
	}
	return c.sdk.Voice().SetParticipantVolume(id, volume)
}

func (c *Client) SetNoiseSuppression(enabled bool)     { c.sdk.Voice().SetNoiseSuppression(enabled) }
func (c *Client) SetNoiseStrength(value float32) error { return c.sdk.Voice().SetNoiseStrength(value) }
func (c *Client) SetMicrophoneGain(value float32) error {
	return c.sdk.Voice().SetMicrophoneGain(value)
}
func (c *Client) SetVADEnabled(enabled bool)   { c.sdk.Voice().SetVADEnabled(enabled) }
func (c *Client) SetVADMode(mode string) error { return c.sdk.Voice().SetVADMode(mode) }
func (c *Client) SetVADSensitivity(value float32) error {
	return c.sdk.Voice().SetVADSensitivity(value)
}
func (c *Client) SetSoundPack(id string) error         { return c.sdk.Sound().SetPack(id) }
func (c *Client) SetSoundVolume(value float32) error   { return c.sdk.Sound().SetVolume(value) }
func (c *Client) SetSoundCue(id string, on bool) error { return c.sdk.Sound().SetCue(id, on) }
func (c *Client) SetMuteOnAway(value bool)             { c.sdk.Voice().SetMuteOnAway(value) }
func (c *Client) SetDeafenOnAway(value bool)           { c.sdk.Voice().SetDeafenOnAway(value) }
func (c *Client) SetVoiceReserveKiB(value int) error   { return c.sdk.Voice().SetVoiceReserveKiB(value) }

// ChatContext identifies server and account for a chat cache; see
// chat.Request.Context.
func (c *Client) ChatContext() string { return c.sdk.Chat().Context() }

// Chat performs an chat.Request given as JSON and returns the chat.Page
// as JSON.
func (c *Client) Chat(requestJSON string) (string, error) {
	var request chat.Request
	if err := json.Unmarshal([]byte(requestJSON), &request); err != nil {
		return "", err
	}
	ctx, cancel := timeout()
	defer cancel()
	page, err := c.sdk.Chat().Do(ctx, request)
	if err != nil {
		return "", err
	}
	return toJSON(page), nil
}

// SendChat sends text to a channel ("channel") or a user ("direct") and
// returns the chat.Page as JSON.
func (c *Client) SendChat(kind, targetID, text string) (string, error) {
	id, err := strconv.ParseInt(targetID, 10, 64)
	if err != nil {
		return "", errors.New("ID must be a decimal number")
	}
	ctx, cancel := timeout()
	defer cancel()
	page, err := c.sdk.Chat().Send(ctx, chat.Target{Kind: chat.Kind(kind), ID: id}, text)
	if err != nil {
		return "", err
	}
	return toJSON(page), nil
}

// MessageReceived plays the incoming message cue.
func (c *Client) MessageReceived() { c.sdk.Chat().MessageReceived() }
