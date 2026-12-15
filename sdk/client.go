package sdk

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/filequeue"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/sdk/admin"
	"uniclog.io/sonoryx/sdk/chat"
	"uniclog.io/sonoryx/sdk/files"
	"uniclog.io/sonoryx/sdk/internal/profile"
	"uniclog.io/sonoryx/sdk/screen"
)

var (
	ErrAlreadyConnected = clientcore.ErrAlreadyConnected
	ErrNotConnected     = clientcore.ErrNotConnected
	ErrClosed           = clientcore.ErrClosed
)

// ServerErrorMessage returns the server's own message when err is a refusal
// the server sent for a request.
func ServerErrorMessage(err error) (string, bool) {
	var serverErr *clientcore.ServerRequestError
	if errors.As(err, &serverErr) {
		return serverErr.Message, true
	}
	return "", false
}

// Version is the client version the SDK reports to servers.
func Version() string { return appversion.ClientVersion }

// Config sets up a Client.
type Config struct {
	// DataDir is a private directory for server key pins, settings.json, the
	// file queue and, when Identity is nil, the client seed. Required: mobile
	// platforms have no user config directory to fall back to.
	DataDir string
	// Audio opens microphone and speaker streams. Use NullAudio for a client
	// without sound.
	Audio AudioDevice
	// Identity keeps the client seed. Nil stores it in DataDir/client.seed.
	Identity IdentityStore
	// Logger receives diagnostic lines. Nil discards them.
	Logger *log.Logger
}

// ConnectOptions name the user and the server.
type ConnectOptions struct {
	// Name is the display name; empty uses the saved one (SetDisplayName).
	// A connection that starts saves its name.
	Name string
	// Server is "IP" (port 9000) or "IP:port"; IPv6 as "[IP]:port".
	Server   string
	Password string
	// SkipHistory keeps the server out of the server history.
	SkipHistory bool
	// MinServerVersion refuses servers older than this version ("1.2.3");
	// empty accepts any.
	MinServerVersion string
}

// Client is a connection to one Sonoryx server at a time. It reconnects on
// its own after a lost session. All methods are safe for concurrent use.
type Client struct {
	core    *clientcore.App
	queue   *filequeue.FileQueue
	profile *profile.Store
	audio   AudioDevice

	admin  *admin.Client
	chat   *chat.Client
	files  *files.Client
	screen *screen.Client

	mu         sync.Mutex
	options    ConnectOptions
	rejoin     context.CancelFunc
	stopVisits context.CancelFunc
	// micTest is the running TestMicrophone; Connect stops it first.
	micTest *micTest
}

// New creates a client. Close it when done.
func New(config Config) (*Client, error) {
	if config.DataDir == "" {
		return nil, errors.New("sdk: DataDir is required")
	}
	if config.Audio == nil {
		return nil, errors.New("sdk: Audio is required; use NullAudio for a client without sound")
	}
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return nil, err
	}
	if config.Identity == nil {
		config.Identity = FileIdentityStore{Path: filepath.Join(config.DataDir, "client.seed")}
	}
	if config.Logger == nil {
		config.Logger = log.New(io.Discard, "", 0)
	}
	store := config.Identity
	client := newClient(config.DataDir, config.Logger, clientcore.Options{
		Audio:    coreAudio{device: config.Audio},
		Logger:   config.Logger,
		PinsPath: filepath.Join(config.DataDir, "voice-pins.json"),
		Identity: func() (ed25519.PrivateKey, error) { return loadIdentity(store) },
	})
	client.audio = config.Audio
	return client, nil
}

// newClient builds a client on a core with options; the caller has made
// dataDir.
func newClient(dataDir string, logger *log.Logger, options clientcore.Options) *Client {
	core := clientcore.New(options)
	c := &Client{
		core:    core,
		queue:   filequeue.New(core.FileTransfers(), dataDir),
		profile: profile.Open(dataDir, core, logger.Printf),
		admin:   admin.New(core),
	}
	c.files = files.New(core, c.queue)
	c.chat = chat.New(core, c.files.MarkSent)
	c.screen = screen.New(core, c.profile, c.currentServer)
	return c
}

// Admin administers the connected server.
func (c *Client) Admin() *admin.Client { return c.admin }

// Chat sends and reads messages on the connected server.
func (c *Client) Chat() *chat.Client { return c.chat }

// Files queues uploads and downloads for the connected server.
func (c *Client) Files() *files.Client { return c.files }

// Screen signals screen sharing on the connected server.
func (c *Client) Screen() *screen.Client { return c.screen }

// ValidateServerAddress checks a server address as Connect will parse it.
func ValidateServerAddress(server string) error {
	_, err := clientcore.ParseServerEndpoint(server)
	return err
}

// ValidatePassword checks a server password as Connect will.
func ValidatePassword(password string) error { return auth.ValidatePassword(password) }

// Connect starts connecting in the background and returns at once; watch
// State or Subscribe for the outcome and LastError for why it ended.
func (c *Client) Connect(options ConnectOptions) error {
	options.Name = strings.TrimSpace(options.Name)
	saved := c.profile.Read().DisplayName
	if options.Name == "" {
		options.Name = saved
	}
	c.stopMicTest()
	// The server is known before the core starts, so saved volumes apply to
	// the first participants of the session.
	c.mu.Lock()
	previous := c.options
	c.options = options
	c.mu.Unlock()
	c.pushVolumes()
	err := c.core.Connect(clientcore.ConnectOptions{Name: options.Name, Server: options.Server, Password: options.Password, MinServerVersion: strings.TrimSpace(options.MinServerVersion)})
	if err != nil {
		// A refused Connect leaves the running connection as it was.
		c.mu.Lock()
		c.options = previous
		c.mu.Unlock()
		c.pushVolumes()
		return err
	}
	// Watchers of an earlier connection that ended on its own would act on
	// this one.
	c.stopWatchers()
	if options.Name != saved {
		c.profile.Update(func(s *clientsettings.Settings) { s.DisplayName = options.Name })
	}
	if !options.SkipHistory {
		c.recordVisits(serverKey(options.Server))
	}
	return nil
}

// Disconnect ends the connection and waits until it has stopped.
func (c *Client) Disconnect(ctx context.Context) error {
	c.stopWatchers()
	return c.core.Disconnect(ctx)
}

// Close disconnects, saves pending settings and releases the client for good.
func (c *Client) Close(ctx context.Context) error {
	c.stopWatchers()
	// Running transfers stop first: they use the connection the core closes.
	return errors.Join(c.queue.Close(ctx), c.core.Close(ctx), c.profile.Flush())
}

// FlushPreferences writes settings still waiting for their delayed save.
// Mobile apps call it when they go to the background.
func (c *Client) FlushPreferences() error { return c.profile.Flush() }

// Wait blocks until the current connection ends.
func (c *Client) Wait(ctx context.Context) error { return c.core.Wait(ctx) }

// LastError is why the last connection ended, or "".
func (c *Client) LastError() string { return c.core.LastError() }

// NetworkChanged restarts the connection on a new socket. Call it when the
// device switches networks (Wi-Fi to mobile data): the server knows a
// session by its address, so the old one cannot continue, and waiting for
// heartbeats to fail takes seconds. The client returns to the channel it
// was in. Without an active connection it does nothing.
func (c *Client) NetworkChanged(ctx context.Context) error {
	if active, _, _ := c.core.AudioConnectionState(); !active {
		return nil
	}
	c.mu.Lock()
	options := c.options
	c.mu.Unlock()
	channel := c.core.Snapshot().ChannelID
	if err := c.Disconnect(ctx); err != nil {
		return err
	}
	if err := c.Connect(options); err != nil {
		return err
	}
	if channel != 0 {
		c.rejoinWhenConnected(channel)
	}
	return nil
}

const rejoinTimeout = 30 * time.Second

// rejoinWhenConnected returns to channel once the new session is up.
func (c *Client) rejoinWhenConnected(channel domain.ChannelID) {
	ctx, cancel := context.WithTimeout(context.Background(), rejoinTimeout)
	c.mu.Lock()
	if c.rejoin != nil {
		c.rejoin()
	}
	c.rejoin = cancel
	c.mu.Unlock()
	changes, unsubscribe := c.core.Subscribe(ctx)
	go func() {
		defer cancel()
		defer unsubscribe()
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-changes:
				if !ok {
					return
				}
			}
			view := c.core.Snapshot()
			if view.ConnectionStatus != clientcore.ConnectionConnected || view.ChannelID == 0 {
				continue
			}
			if view.ChannelID != channel && channelExists(view.Channels, channel) {
				_ = c.core.JoinChannel(ctx, channel)
			}
			return
		}
	}()
}

func channelExists(channels []domain.Channel, id domain.ChannelID) bool {
	for _, channel := range channels {
		if channel.ID == id {
			return true
		}
	}
	return false
}

// stopWatchers ends the goroutines that wait for the connection.
func (c *Client) stopWatchers() {
	c.mu.Lock()
	for _, stop := range []*context.CancelFunc{&c.rejoin, &c.stopVisits} {
		if *stop != nil {
			(*stop)()
			*stop = nil
		}
	}
	c.mu.Unlock()
}

// State returns the current view of the client.
func (c *Client) State() State { return c.stateFrom(c.core.Snapshot()) }

// Subscribe signals on every state change until ctx ends or the returned
// function is called. Signals coalesce: read State after each one.
func (c *Client) Subscribe(ctx context.Context) (<-chan struct{}, func()) {
	return c.core.Subscribe(ctx)
}

// Stats returns network figures of the current session.
func (c *Client) Stats() ConnectionStats {
	s := c.core.ConnectionStats()
	return ConnectionStats{
		PingMS: s.PingMS, PingVariationMS: s.PingVariationMS, PingAvailable: s.PingAvailable,
		IncomingLoss: s.IncomingLoss, IncomingKnown: s.IncomingKnown,
		OutgoingLoss: s.OutgoingLoss, OutgoingKnown: s.OutgoingKnown,
		RecoveredLoss: s.RecoveredLoss, ConcealedLoss: s.ConcealedLoss,
	}
}

// AudioMeter returns the latest microphone levels.
func (c *Client) AudioMeter() AudioMeter {
	m := c.core.AudioMeterSnapshot()
	return AudioMeter{Input: m.Input, Processed: m.Processed, Transmitted: m.Transmitted}
}

// Events returns log entries with a sequence greater than after.
func (c *Client) Events(after uint64) []Event {
	entries := c.core.EventsAfter(after)
	result := make([]Event, 0, len(entries))
	for _, e := range entries {
		result = append(result, Event{Sequence: e.Sequence, TimeMS: e.Time.UnixMilli(), Kind: e.Kind, Code: e.Code, Params: maps.Clone(e.Params), Message: e.Message, Revision: e.Revision})
	}
	return result
}

// SubscribeEvents signals when the event log grows; read Events after each.
func (c *Client) SubscribeEvents(ctx context.Context) (<-chan struct{}, func()) {
	return c.core.SubscribeEvents(ctx)
}

// SubscribeMembers delivers events about other members of the local channel.
// A subscriber that falls behind loses the oldest waiting events.
func (c *Client) SubscribeMembers(ctx context.Context) (<-chan MemberEvent, func()) {
	ctx, cancel := context.WithCancel(ctx)
	source, unsubscribe := c.core.SubscribeMembers(ctx)
	out := make(chan MemberEvent, 32)
	go func() {
		defer close(out)
		for event := range source {
			if event.Kind != clientcore.MemberJoined {
				continue
			}
			converted := MemberEvent{Kind: MemberJoined, SessionID: event.SessionID, Name: event.Name, ChannelID: uint64(event.ChannelID)}
			select {
			case out <- converted:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, func() { cancel(); unsubscribe() }
}

// PendingServerKey is the server key change the connection waits on, or nil.
func (c *Client) PendingServerKey() *ServerKeyChange {
	change := c.core.ServerIdentityChange()
	if change == nil {
		return nil
	}
	return &ServerKeyChange{Endpoint: change.Endpoint, PreviousFingerprint: change.PreviousFingerprint, NewFingerprint: change.NewFingerprint}
}

// TrustServerKey pins the new key of a PendingServerKey and lets the
// connection continue. Show the fingerprints to the user first: a changed
// key can mean someone else answers at that address.
func (c *Client) TrustServerKey(endpoint, fingerprint string) error {
	return c.core.TrustServerIdentity(endpoint, fingerprint)
}

// JoinChannel moves the local user to a channel.
func (c *Client) JoinChannel(ctx context.Context, channelID uint64) error {
	return c.core.JoinChannel(ctx, domain.ChannelID(channelID))
}

// SetAway marks the user away or back; with MuteOnAway/DeafenOnAway it also
// mutes or deafens until the user returns.
func (c *Client) SetAway(ctx context.Context, away bool) error { return c.core.SetAway(ctx, away) }

// Wake asks another participant to come back with a sound cue.
func (c *Client) Wake(ctx context.Context, sessionID uint64) error {
	return c.core.Wake(ctx, sessionID)
}

// Kick removes a participant from the server.
func (c *Client) Kick(ctx context.Context, sessionID uint64) error {
	return c.core.Moderate(ctx, protocol.PacketKick, sessionID, 0)
}

// Ban removes a participant and bans the account.
func (c *Client) Ban(ctx context.Context, sessionID uint64) error {
	return c.core.Moderate(ctx, protocol.PacketBan, sessionID, 0)
}

// Move drags a participant (or the local user) to a channel.
func (c *Client) Move(ctx context.Context, sessionID, channelID uint64) error {
	return c.core.Moderate(ctx, protocol.PacketDrag, sessionID, domain.ChannelID(channelID))
}
