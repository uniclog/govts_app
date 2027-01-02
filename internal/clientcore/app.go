package clientcore

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/voicegate"
	"uniclog.io/sonoryx/internal/auth"
	voiceclient "uniclog.io/sonoryx/internal/clientcore/internal/live"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/fileclient"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/serveraddr"
	"uniclog.io/sonoryx/internal/soundprefs"
	"uniclog.io/sonoryx/internal/transport/udp"
)

const (
	handshakeAttemptTimeout = time.Second
	handshakeAttempts       = 3
)

var (
	ErrAlreadyConnected = errors.New("a connection is already active")
	ErrNotConnected     = errors.New("client is not connected")
	ErrClosed           = errors.New("client application is closed")
)

type Options struct {
	OnConnectionEnded func()
	// OnVoiceLate receives local receiver diagnostics on the jitter loop.
	OnVoiceLate func(VoiceLateEvent)
	// OnVoicePlayoutTiming receives per-source software tick timings on the jitter loop.
	OnVoicePlayoutTiming func(VoicePlayoutTiming)
	Audio                AudioBackend
	Logger               *log.Logger
	IdentityPath         string
	PinsPath             string
	// Identity, when set, supplies the client key instead of IdentityPath, so
	// a platform can keep the seed in its own secure storage.
	Identity func() (ed25519.PrivateKey, error)
}

type VoiceLateEvent = voiceclient.VoiceLateEvent
type VoicePlayoutTiming = voiceclient.VoicePlayoutTiming

type ConnectOptions struct {
	Name             string
	Server           string
	Password         string
	MinServerVersion string
}

type App struct {
	fileTransfers     *fileclient.Client
	lifetimeCtx       context.Context
	cancelLifetime    context.CancelFunc
	state             *voiceclient.State
	events            *EventLog
	logger            *log.Logger
	identityPath      string
	pinsPath          string
	identity          func() (ed25519.PrivateKey, error)
	audio             AudioBackend
	onConnectionEnded func()
	// presenceMu orders Away and Back, so Back sees what Away turned off.
	presenceMu sync.Mutex
	// awayNow is the presence last requested. The participant flag arrives
	// later, with the server event, so a second request cannot trust it.
	awayNow     bool
	awayTracked bool

	mu                 sync.Mutex
	closed             bool
	active             bool
	runCancel          context.CancelFunc
	runDone            chan struct{}
	connectionPassword string // In-memory credential for automatic reconnection; guarded by mu.
	currentConn        *udp.ClientPacketConn
	chatSession        *chatSession
	serverEndpoint     netip.AddrPort
	chatServerIdentity string
	chatClientIdentity string
	lastError          string
	pendingServerKey   *pendingServerKey
	call               *DirectCall
}

func New(options Options) *App {
	ctx, cancel := context.WithCancel(context.Background())
	state := voiceclient.NewState(0, "")
	state.OnVoiceLate = options.OnVoiceLate
	state.OnVoicePlayoutTiming = options.OnVoicePlayoutTiming
	state.SetConnectionStatus(voiceclient.ConnectionDisconnected)
	if options.Logger == nil {
		options.Logger = log.New(io.Discard, "", 0)
	}
	events := newEventLog()
	events.logger = options.Logger
	a := &App{
		lifetimeCtx:       ctx,
		cancelLifetime:    cancel,
		state:             state,
		events:            events,
		logger:            options.Logger,
		identityPath:      options.IdentityPath,
		pinsPath:          options.PinsPath,
		identity:          options.Identity,
		audio:             options.Audio,
		onConnectionEnded: options.OnConnectionEnded,
	}
	a.fileTransfers = fileclient.New(a.fileSession)
	return a
}

func (a *App) Connect(options ConnectOptions) error {
	if err := auth.ValidatePassword(options.Password); err != nil {
		return err
	}
	if options.Name == "" {
		return errors.New("display name is required")
	}
	if options.MinServerVersion == "" {
		options.MinServerVersion = appversion.MinimumServerVersion
	}
	if _, err := appversion.Parse(options.MinServerVersion); err != nil {
		return fmt.Errorf("invalid minimum server version: %w", err)
	}
	endpoint, err := ParseServerEndpoint(options.Server)
	if err != nil {
		return err
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return ErrClosed
	}
	if a.active {
		a.mu.Unlock()
		return ErrAlreadyConnected
	}
	if err := a.state.PrepareConnection(); err != nil {
		a.mu.Unlock()
		return err
	}
	defer a.mu.Unlock()
	runCtx, cancel := context.WithCancel(a.lifetimeCtx)
	done := make(chan struct{})
	a.active = true
	a.runCancel = cancel
	a.runDone = done
	a.lastError = ""
	a.serverEndpoint = endpoint
	a.connectionPassword = options.Password
	a.events.clear()
	a.events.append("connection", EventConnecting, "Подключение к "+endpoint.String(), 0, "server", endpoint.String())
	go a.run(runCtx, done, endpoint, options)
	return nil
}

func (a *App) run(ctx context.Context, done chan struct{}, endpoint netip.AddrPort, options ConnectOptions) {
	err := a.runConnection(ctx, endpoint, options.Name, options.MinServerVersion, options.Password)

	a.mu.Lock()
	a.currentConn = nil
	a.connectionPassword = ""
	a.active = false
	a.runCancel = nil
	if err != nil && !errors.Is(err, context.Canceled) {
		a.lastError = err.Error()
	}
	a.mu.Unlock()
	a.state.SetConnectionStatus(voiceclient.ConnectionDisconnected)
	a.state.Audio.ReleaseAway()
	a.clearAway()
	if err != nil && !errors.Is(err, context.Canceled) {
		a.events.append("error", EventFailed, err.Error(), 0, "error", err.Error())
	} else {
		a.events.append("connection", EventDisconnected, "Отключено", 0)
	}
	if a.onConnectionEnded != nil {
		a.onConnectionEnded()
	}
	close(done)
}

func (a *App) runConnection(ctx context.Context, endpoint netip.AddrPort, name, minServerVersion string, passwords ...string) (runErr error) {
	if len(passwords) > 0 {
		a.mu.Lock()
		a.connectionPassword = passwords[0]
		a.mu.Unlock()
	}
	private, err := a.loadClientIdentity()
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.chatClientIdentity = fmt.Sprintf("%x", private.Public())
	a.mu.Unlock()
	conn, codec, err := openClientPacketConn(endpoint)
	if err != nil {
		return err
	}
	defer func() {
		if err := conn.Close(); err != nil && !shouldReplaceClientSocket(err) {
			runErr = errors.Join(runErr, fmt.Errorf("close UDP connection: %w", err))
		}
	}()

	backoff := newReconnectBackoff()
	everConnected := false
	// The channel the client was in when the last session ended; a reconnect
	// tries to return there instead of the default channel.
	var previousChannel domain.ChannelID
	attempt := 0
	failedHandshakes := 0
	for {
		if ctx.Err() != nil {
			return nil
		}
		if !everConnected {
			a.state.SetConnectionStatus(voiceclient.ConnectionConnecting)
		} else {
			a.state.SetConnectionStatus(voiceclient.ConnectionReconnecting)
			// The new session starts present, so Away no longer holds anything.
			a.state.Audio.ReleaseAway()
			a.clearAway()
		}
		attempt++
		a.logger.Printf("handshake starting: attempt=%d server=%s local=%s", attempt, endpoint, conn.LocalAddr())
		a.mu.Lock()
		password := a.connectionPassword
		a.mu.Unlock()
		result, err := voiceclient.PerformSecureHandshakeAttempts(ctx, conn, codec, name, private, a.pinsPath, endpoint.String(), handshakeAttemptTimeout, handshakeAttempts, minServerVersion, password)
		sessionID, joinLevel, permissions := result.SessionID, result.JoinLevel, result.Permissions
		serverIdentity := result.ServerIdentity
		if err != nil {
			a.logger.Printf("handshake failed: attempt=%d server=%s local=%s error=%v", attempt, endpoint, conn.LocalAddr(), err)
			if ctx.Err() != nil {
				return nil
			}
			var keyChange *identity.ServerKeyChangedError
			if errors.As(err, &keyChange) {
				if !a.waitForServerKeyTrust(ctx, *keyChange) {
					return nil
				}
				// Confirmation may outlive the challenge; start a fresh signed
				// handshake and check that the server still has the approved key.
				continue
			}
			var versionError *voiceclient.ServerVersionTooOldError
			if errors.As(err, &versionError) {
				return err
			}
			var rejected *voiceclient.AuthenticationRejectedError
			isRejected := errors.As(err, &rejected)
			// The first connection reports a refusal at once; only a session
			// that already worked waits for the server to accept it again.
			if isRejected && !(everConnected && rejected.Temporary()) {
				return err
			}
			failedHandshakes++
			if shouldReplaceClientSocket(err) || (!isRejected && failedHandshakes%handshakesBeforeSocketReplacement == 0) {
				replacement, replacementCodec, replaceErr := openClientPacketConn(endpoint)
				if replaceErr == nil {
					a.logger.Printf("replacing UDP socket: old_local=%s new_local=%s", conn.LocalAddr(), replacement.LocalAddr())
					_ = conn.Close()
					conn = replacement
					codec = replacementCodec
				} else {
					a.logger.Printf("replace UDP socket failed: error=%v", replaceErr)
				}
			}
			delay := reconnectDelay(backoff.Next())
			a.events.append("reconnect", EventServerUnreachable, fmt.Sprintf("Сервер недоступен; повтор через %s", delay), 0, "delay_ms", strconv.FormatInt(delay.Milliseconds(), 10))
			if !a.waitForReconnect(ctx, delay) {
				return nil
			}
			continue
		}
		failedHandshakes = 0
		if err := conn.BindSession(sessionID); err != nil {
			return fmt.Errorf("bind UDP session: %w", err)
		}
		a.logger.Printf("handshake succeeded: attempt=%d session_id=%d server=%s local=%s", attempt, sessionID, endpoint, conn.LocalAddr())
		if _, err := a.state.StartSession(sessionID); err != nil {
			return fmt.Errorf("start client session: %w", err)
		}
		a.state.SetAccountPrivileges(joinLevel, permissions)
		chatCtx, cancelChat := context.WithCancel(ctx)
		chat := &chatSession{ctx: chatCtx, cancel: cancelChat}
		a.mu.Lock()
		a.currentConn = conn
		a.chatSession = chat
		a.chatServerIdentity = serverIdentity
		a.mu.Unlock()
		sessionStarted := time.Now()
		sessionErr := runSession(ctx, conn, a.state, a.audio, name, eventWriter{log: a.events}, a.logger, !everConnected, previousChannel, func() {
			backoff.Reset()
			if everConnected {
				a.events.append("connection", EventRestored, "Соединение восстановлено", uint64(a.state.SnapshotView().Revision))
			} else {
				a.events.append("connection", EventConnected, "Подключено", uint64(a.state.SnapshotView().Revision))
			}
			everConnected = true
		}, cancelChat)
		a.logger.Printf("session ended: session_id=%d server=%s local=%s duration=%s error=%v", sessionID, endpoint, conn.LocalAddr(), time.Since(sessionStarted), sessionErr)
		a.mu.Lock()
		a.currentConn = nil
		a.chatSession = nil
		chat.cancel()
		a.mu.Unlock()
		// Drain chat requests before rebinding the socket or starting a new session.
		chat.requests.Wait()
		if ctx.Err() != nil {
			return nil
		}
		if channelID := a.state.ChannelID(); channelID != 0 {
			previousChannel = channelID
		}
		a.state.InvalidateSession(voiceclient.ConnectionReconnecting)
		if err := conn.ClearSession(sessionID); err != nil {
			return fmt.Errorf("clear UDP session: %w", err)
		}
		codec.Remove(sessionID)
		if !errors.Is(sessionErr, voiceclient.ErrConnectionLost) {
			return sessionErr
		}
		delay := reconnectDelay(backoff.Next())
		a.events.append("reconnect", EventConnectionLost, fmt.Sprintf("Соединение потеряно (%s); повтор через %s", sessionErr, delay), 0, "error", sessionErr.Error(), "delay_ms", strconv.FormatInt(delay.Milliseconds(), 10))
		if !a.waitForReconnect(ctx, delay) {
			return nil
		}
	}
}

func (a *App) waitForReconnect(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (a *App) Disconnect(ctx context.Context) error {
	a.mu.Lock()
	cancel := a.runCancel
	done := a.runDone
	a.mu.Unlock()
	if cancel == nil || done == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) Close(ctx context.Context) error {
	a.mu.Lock()
	call := a.call
	if !a.closed {
		a.closed = true
		a.cancelLifetime()
	}
	a.mu.Unlock()
	if call != nil {
		call.cancel()
		select {
		case <-call.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	err := a.Disconnect(ctx)
	a.fileTransfers.Close()
	return err
}

func (a *App) Wait(ctx context.Context) error {
	a.mu.Lock()
	done := a.runDone
	a.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		a.mu.Lock()
		errText := a.lastError
		a.mu.Unlock()
		if errText != "" {
			return errors.New(errText)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *App) JoinChannel(ctx context.Context, channelID domain.ChannelID) error {
	if channelID == 0 {
		return errors.New("channel ID must not be zero")
	}
	a.mu.Lock()
	conn := a.currentConn
	a.mu.Unlock()
	if conn == nil || a.state.ConnectionStatus() != voiceclient.ConnectionConnected {
		return ErrNotConnected
	}
	if err := voiceclient.JoinChannel(ctx, conn, a.state, channelID); err != nil {
		channelName := fmt.Sprintf("%d", channelID)
		for _, channel := range a.state.Snapshot().Channels {
			if channel.ID == channelID {
				channelName = channel.Name
				break
			}
		}
		joinErr := channelJoinError(channelName, err)
		if strings.Contains(err.Error(), channelJoinLevelTooLow) {
			a.events.append("error", EventChannelDenied, joinErr.Error(), 0, "channel", channelName)
		} else {
			a.events.append("error", EventChannelJoinFailed, joinErr.Error(), 0, "channel", channelName, "error", err.Error())
		}
		return joinErr
	}
	return nil
}

const channelJoinLevelTooLow = "channel join level is too low"

func channelJoinError(channelName string, err error) error {
	if strings.Contains(err.Error(), channelJoinLevelTooLow) {
		return fmt.Errorf("нет доступа к каналу %q", channelName)
	}
	return fmt.Errorf("не удалось войти в канал %q: %w", channelName, err)
}

func (a *App) Moderate(ctx context.Context, action uint8, targetID uint64, channelID domain.ChannelID) error {
	a.mu.Lock()
	conn := a.currentConn
	a.mu.Unlock()
	if conn == nil || a.state.ConnectionStatus() != voiceclient.ConnectionConnected {
		return ErrNotConnected
	}
	return voiceclient.Moderate(ctx, conn, a.state, action, targetID, channelID)
}

func (a *App) Administer(ctx context.Context, request protocol.AdminRequest) (protocol.AdminResponse, error) {
	a.mu.Lock()
	conn := a.currentConn
	a.mu.Unlock()
	if conn == nil || a.state.ConnectionStatus() != voiceclient.ConnectionConnected {
		return protocol.AdminResponse{}, ErrNotConnected
	}
	response, err := voiceclient.Administer(ctx, conn, a.state, request)
	if err == nil && request.Operation == protocol.AdminSetServerPassword {
		a.mu.Lock()
		if a.currentConn == conn {
			a.connectionPassword = request.Password
		}
		a.mu.Unlock()
	}
	return response, err
}

func (a *App) Snapshot() voiceclient.ClientViewState { return a.state.SnapshotView() }

func (a *App) ConnectionStats() voiceclient.ConnectionStats { return a.state.ConnectionStats() }

func (a *App) AudioMeterSnapshot() voiceclient.AudioMeterSample {
	return a.state.Audio.AudioMeterSnapshot()
}

func (a *App) Subscribe(ctx context.Context) (<-chan struct{}, func()) {
	return a.state.Subscribe(ctx)
}

func (a *App) EventsAfter(sequence uint64) []ClientEvent { return a.events.after(sequence) }

func (a *App) SubscribeEvents(ctx context.Context) (<-chan struct{}, func()) {
	return a.events.subscribe(ctx)
}

func (a *App) LastError() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastError
}

func (a *App) SetMuted(value bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.call != nil {
		if err := a.call.state.Audio.SetMuted(value); err != nil {
			return err
		}
	}
	return a.state.Audio.SetMuted(value)
}

func (a *App) SetSoundPack(id string) error { return a.state.Audio.SetSoundPack(id) }

func (a *App) SetSoundVolume(value float32) error { return a.state.Audio.SetSoundVolume(value) }

func (a *App) SetMuteOnAway(value bool) { a.state.Audio.SetMuteOnAway(value) }

func (a *App) SetDeafenOnAway(value bool) { a.state.Audio.SetDeafenOnAway(value) }

func (a *App) SetSoundCues(cues map[string]bool) { a.state.Audio.SetSoundCues(cues) }

func (a *App) SetSoundCue(id string, enabled bool) error {
	return a.state.Audio.SetSoundCue(id, enabled)
}

// Announcements are the spoken join, leave, away and return settings. While
// a phrase is on, it replaces the tone cue of another participant's event.
func (a *App) Announcements() soundprefs.Announcements { return a.state.Audio.Announcements() }

func (a *App) SetAnnouncements(value soundprefs.Announcements) error {
	return a.state.Audio.SetAnnouncements(value)
}

func (a *App) PlayCue(kind voiceclient.NotificationSoundKind) {
	a.state.PlayNotification(kind)
}

// CueLead is how long a connected session needs before deafen can cut playback
// without swallowing the cue that was just queued. Zero means nothing will play.
func (a *App) CueLead(kind voiceclient.NotificationSoundKind) time.Duration {
	if a.state.ConnectionStatus() != voiceclient.ConnectionConnected {
		return 0
	}
	if !a.state.Audio.CueEnabled(kind) {
		return 0
	}
	deafened, _ := a.state.Audio.PlaybackSnapshot()
	if deafened {
		return 0
	}
	pack, volume := a.state.Audio.SoundSnapshot()
	if volume <= 0 {
		return 0
	}
	// The playback buffer is 100 ms. Wait it out so deafen does not wipe the
	// cue, and the wake pre-roll the mixer may put in front of it.
	return voiceclient.CueWakePreroll + voiceclient.NotificationCueDuration(pack, kind) + 120*time.Millisecond
}

// MessageReceived plays the incoming message cue. New messages are detected
// by the chat store in the UI, so the trigger comes from there.
func (a *App) MessageReceived() {
	a.state.PlayNotification(voiceclient.NotificationMessageReceived)
}

func (a *App) SetAway(ctx context.Context, away bool) error {
	a.presenceMu.Lock()
	defer a.presenceMu.Unlock()
	_, err := a.setAway(ctx, away)
	return err
}

// ToggleAway flips presence as it stands when the call gets the lock, so a
// press decided earlier cannot overwrite a click that already landed.
func (a *App) ToggleAway(ctx context.Context) (changed, away bool, err error) {
	a.presenceMu.Lock()
	defer a.presenceMu.Unlock()
	next := !a.currentAway()
	changed, err = a.setAway(ctx, next)
	if err != nil || !changed {
		return false, false, err
	}
	return true, next, nil
}

func (a *App) currentAway() bool {
	if a.awayTracked {
		return a.awayNow
	}
	id := a.state.SessionID()
	for _, participant := range a.state.Snapshot().Participants {
		if participant.SessionID == id {
			return participant.Away
		}
	}
	return false
}

func (a *App) clearAway() {
	a.presenceMu.Lock()
	a.awayTracked = false
	a.presenceMu.Unlock()
}

func (a *App) setAway(ctx context.Context, away bool) (bool, error) {
	// A Back click during the away cue waits here instead of racing the
	// deafen that Away is about to make.
	a.mu.Lock()
	conn := a.currentConn
	a.mu.Unlock()
	if conn == nil || a.state.ConnectionStatus() != voiceclient.ConnectionConnected {
		return false, ErrNotConnected
	}
	if a.state.ChannelID() == 0 {
		return false, errors.New("presence requires a channel")
	}
	if a.awayTracked && a.awayNow == away {
		return false, nil
	}
	previousTracked, previousNow := a.awayTracked, a.awayNow
	a.awayTracked, a.awayNow = true, away
	published := false
	revert := func() {
		if !published {
			a.awayTracked, a.awayNow = previousTracked, previousNow
		}
	}
	// Play before the presence round trip. The acknowledgement can take a
	// retry interval, and the click should not wait for it.
	if !away {
		// Playback has to be open before the return cue, or deafen swallows it.
		undeafened, err := a.state.Audio.UndeafenForReturn()
		if err != nil {
			revert()
			return false, err
		}
		a.state.PlayNotification(voiceclient.NotificationReturned)
		if err := voiceclient.PublishPresence(ctx, conn, a.state, false); err != nil {
			// The server still shows Away. Keep playback as Away left it.
			if undeafened {
				a.state.Audio.DeafenForAway()
			}
			revert()
			return false, err
		}
		published = true
		return true, a.state.Audio.UnmuteForReturn()
	}
	started := time.Now()
	a.state.PlayNotification(voiceclient.NotificationAway)
	if err := voiceclient.PublishPresence(ctx, conn, a.state, true); err != nil {
		revert()
		return false, err
	}
	published = true
	if a.state.Audio.MuteOnAway() {
		a.state.Audio.MuteForAway()
	}
	if a.state.Audio.DeafenOnAway() {
		// Deafen clears the playback buffer. Wait out the away cue first.
		if lead := a.CueLead(voiceclient.NotificationAway); lead > 0 {
			if waited := time.Since(started); waited < lead {
				timer := time.NewTimer(lead - waited)
				select {
				case <-ctx.Done():
					timer.Stop()
				case <-timer.C:
				}
			}
		}
		a.state.Audio.DeafenForAway()
	}
	return true, nil
}

func (a *App) Wake(ctx context.Context, target uint64) error {
	a.mu.Lock()
	conn := a.currentConn
	a.mu.Unlock()
	if conn == nil || a.state.ConnectionStatus() != voiceclient.ConnectionConnected {
		return ErrNotConnected
	}
	return voiceclient.Attention(ctx, conn, a.state, target)
}

func (a *App) SetDeafened(value bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.call != nil {
		if err := a.call.state.Audio.SetDeafened(value); err != nil {
			return err
		}
	}
	return a.state.Audio.SetDeafened(value)
}

// AudioSwitches reads the microphone and speaker switches without building a view.
func (a *App) AudioSwitches() (muted, deafened bool) {
	muted, deafened, _ = a.state.Audio.Snapshot()
	return muted, deafened
}

func (a *App) SavedDeafened() bool { return a.state.Audio.SavedDeafened() }

func (a *App) ParticipantVolume(id uint64) float32 { return a.state.Audio.ParticipantVolume(id) }

func (a *App) SetSavedParticipantVolumes(saved map[int64]map[int64]float32) {
	a.state.SetSavedParticipantVolumes(saved)
}

func (a *App) SetParticipantVolume(id uint64, value float32) error {
	if id == a.state.SessionID() {
		return errors.New("cannot change local participant playback volume")
	}
	found := false
	for _, participant := range a.state.Snapshot().Participants {
		if participant.SessionID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("participant %d not found", id)
	}
	return a.state.Audio.SetParticipantVolume(id, value)
}

func (a *App) SetRNNoiseEnabled(value bool) { a.state.Audio.SetRNNoiseEnabled(value) }

func (a *App) LocalVQEAvailable() bool {
	backend, ok := a.audio.(interface{ LocalVQEAvailable() bool })
	return ok && backend.LocalVQEAvailable()
}

func (a *App) EchoCancellationAvailable() bool {
	backend, ok := a.audio.(interface{ EchoCancellationAvailable() bool })
	return ok && backend.EchoCancellationAvailable()
}

func (a *App) SetNoiseSuppressor(mode string) error {
	switch mode {
	case audio.NoiseOff, audio.NoiseRNNoise:
	case audio.NoiseGTCRN:
		if !a.LocalVQEAvailable() {
			return errors.New("LocalVQE is unavailable")
		}
	default:
		return fmt.Errorf("unknown noise suppressor %q", mode)
	}
	a.state.Audio.SetNoiseSuppressor(mode)
	return nil
}

func (a *App) SetEchoCancellation(value bool) error {
	if value && !a.EchoCancellationAvailable() {
		return errors.New("echo cancellation is unavailable")
	}
	a.state.Audio.SetEchoCancellation(value)
	return nil
}

func (a *App) SetRNNoiseSensitivity(value float32) error {
	return a.state.Audio.SetRNNoiseSensitivity(value)
}

func (a *App) SetMicrophoneGain(value float32) error {
	return a.state.Audio.SetMicrophoneGain(value)
}

func (a *App) SetVADEnabled(value bool) { a.state.Audio.SetVADEnabled(value) }

func (a *App) SetVADMode(value string) error {
	mode, err := voicegate.ParseMode(value)
	if err != nil {
		return err
	}
	return a.state.Audio.SetVADMode(mode)
}

func (a *App) SetVADSensitivity(value float32) error {
	return a.state.Audio.SetVADSensitivity(value)
}

func ParseServerEndpoint(server string) (netip.AddrPort, error) { return serveraddr.Parse(server) }

// loadClientIdentity loads or creates the client key and resolves the server
// pin store. Unset paths default to the Sonoryx user config directory; an
// Identity loader replaces the seed file.
func (a *App) loadClientIdentity() (ed25519.PrivateKey, error) {
	seedPath := a.identityPath
	if (seedPath == "" && a.identity == nil) || a.pinsPath == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		if seedPath == "" {
			seedPath = filepath.Join(configDir, "Sonoryx", "client.seed")
		}
		if a.pinsPath == "" {
			a.pinsPath = filepath.Join(configDir, "Sonoryx", "voice-pins.json")
		}
	}
	if a.identity != nil {
		private, err := a.identity()
		if err != nil {
			return nil, fmt.Errorf("load client identity: %w", err)
		}
		if len(private) != ed25519.PrivateKeySize {
			return nil, errors.New("load client identity: invalid Ed25519 private key")
		}
		return private, nil
	}
	private, err := identity.LoadOrCreate(seedPath)
	if err != nil {
		return nil, fmt.Errorf("load client identity: %w", err)
	}
	return private, nil
}

func openClientPacketConn(endpoint netip.AddrPort) (*udp.ClientPacketConn, *protocol.SecureDatagramCodec, error) {
	rawConn, err := net.DialUDP("udp", nil, net.UDPAddrFromAddrPort(endpoint))
	if err != nil {
		return nil, nil, fmt.Errorf("connect UDP: %w", err)
	}
	codec := protocol.NewSecureDatagramCodec(false)
	conn, err := udp.NewClientPacketConn(rawConn, codec)
	if err != nil {
		_ = rawConn.Close()
		return nil, nil, err
	}
	return conn, codec, nil
}

func (a *App) SetVoiceReserveKiB(value int) error {
	if value < 1 || value > 1048576 {
		return errors.New("voice reserve must be 1..1048576 KiB/s")
	}
	a.state.SetVoiceReserve(value * 1024)
	return nil
}
func (a *App) VoiceReserveKiB() int { return a.state.VoiceReserve() / 1024 }
