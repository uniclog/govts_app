package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"uniclog.io/sonoryx/apps/webgateway/internal/webrtcaudio"
	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/sound"
)

var (
	ErrPeerBusy = errors.New("Согласование голоса уже выполняется")
	ErrNoSocket = errors.New("Подключите WebSocket перед запуском голоса")
)

const pageCloseGrace = 3 * time.Second

type Session struct {
	Client *sdk.Client
	// Files passes attachment downloads and resumable uploads to the server.
	Files          sdkhost.FileProxy
	bridge         *webrtcaudio.Bridge
	manager        *Manager
	ctx            context.Context
	cancel         context.CancelFunc
	account, token string

	identityPath, dataDir string
	friendsPart

	// audioMu keeps a settings read from seeing half of a change.
	audioMu sync.Mutex

	// The manager lock protects tab ownership and the idle timer.
	socket         bool
	idle           *time.Timer
	idleGeneration uint64

	peerMu    sync.Mutex
	peer      *webrtcaudio.Peer
	peerID    uint64
	lastOffer time.Time

	errMu      sync.RWMutex
	voiceError string

	// previewCancel stops the running announcement preview. Guarded by previewMu.
	previewMu     sync.Mutex
	previewCancel context.CancelFunc

	// switchMu orders microphone and speaker switches with their cues, as the
	// desktop buttons do.
	switchMu sync.Mutex

	// released is set when Manager.Refused or Abandon freed the account slot
	// before run ended. Guarded by manager.mu.
	released bool

	cueMu          sync.Mutex
	lastMessageCue time.Time
}

func (s *Session) Context() context.Context { return s.ctx }
func (s *Session) Logout()                  { s.cancel() }

// AwaitAdmission waits until Sonoryx accepts or refuses this session's first
// connection, or until ctx ends. Only a refused server password is an error:
// a slow network or any other failure is shown in the workspace instead.
func (s *Session) AwaitAdmission(ctx context.Context) error {
	views, unwatch := s.Client.Subscribe(ctx)
	defer unwatch()
	for {
		if s.Client.State().Status == sdk.StatusConnected {
			return nil
		}
		switch last := s.Client.LastError(); {
		case strings.Contains(last, "server-password-required"):
			return ErrServerPasswordRequired
		case strings.Contains(last, "server-password-incorrect"):
			return ErrServerPassword
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.ctx.Done():
			return ErrExpired
		case _, ok := <-views:
			if !ok {
				return nil
			}
		}
	}
}

func (s *Session) scheduleIdle(deadline time.Time) {
	s.idleGeneration++
	generation := s.idleGeneration
	s.idle = time.AfterFunc(time.Until(deadline), func() {
		s.manager.mu.Lock()
		defer s.manager.mu.Unlock()
		if generation == s.idleGeneration && !s.socket {
			s.cancel()
		}
	})
}

func (s *Session) Attach() (func(pageClosed bool), error) {
	s.manager.mu.Lock()
	defer s.manager.mu.Unlock()
	if s.ctx.Err() != nil {
		return nil, ErrExpired
	}
	if s.socket {
		return nil, ErrSocketActive
	}
	s.socket = true
	s.idleGeneration++
	s.idle.Stop()
	return func(pageClosed bool) {
		s.manager.mu.Lock()
		defer s.manager.mu.Unlock()
		s.socket = false
		if s.ctx.Err() == nil {
			grace := s.manager.cfg.ReconnectGrace
			if pageClosed {
				grace = min(grace, pageCloseGrace)
			}
			s.scheduleIdle(time.Now().Add(grace))
		}
	}, nil
}

func (s *Session) run() {
	ctx := s.ctx
	events, unsubscribe := s.Client.Diag().SubscribeEvents(ctx)
	defer unsubscribe()
	views, unwatch := s.Client.Subscribe(ctx)
	defer unwatch()
	var channel uint64
	var udpSession uint64
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-events:
			if s.Client.PendingServerKey() != nil {
				s.setError("Ключ сервера Sonoryx изменился. Обратитесь к оператору")
				_ = s.Client.Disconnect(ctx)
			}
		case <-views:
			snapshot := s.Client.State()
			if snapshot.ChannelID != channel || snapshot.SessionID != udpSession || snapshot.Status != sdk.StatusConnected {
				s.bridge.Flush()
				channel, udpSession = snapshot.ChannelID, snapshot.SessionID
			}
		}
	}
	s.manager.mu.Lock()
	s.idleGeneration++
	s.idle.Stop()
	delete(s.manager.byToken, s.token)
	s.manager.mu.Unlock()
	s.peerMu.Lock()
	s.bridge.SetPeer(0)
	if s.peer != nil {
		s.peer.Close()
		s.peer = nil
	}
	s.peerMu.Unlock()
	s.closeFriends()
	// Close saves the settings still waiting for their delayed write.
	_ = s.Client.Close(context.Background())
	s.manager.mu.Lock()
	s.manager.finishLocked(s)
	s.manager.mu.Unlock()
}

func (s *Session) setError(message string) {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	s.voiceError = message
}

func (s *Session) ConnectionError() string {
	s.errMu.RLock()
	defer s.errMu.RUnlock()
	if s.voiceError != "" {
		return s.voiceError
	}
	last := s.Client.LastError()
	switch {
	case last == "":
		return ""
	case strings.Contains(last, "too many new accounts"):
		return "Сервер Sonoryx временно ограничил создание аккаунтов с адреса шлюза. Повторите позже"
	case strings.Contains(last, "too many authentication"), strings.Contains(last, "too many pending"):
		return "Сервер Sonoryx временно ограничил подключения с адреса шлюза. Повторите позже"
	case strings.Contains(last, "server is full"), strings.Contains(last, "too many sessions"):
		return "Сервер Sonoryx достиг своего лимита подключений. Повторите позже"
	case strings.Contains(last, "password"):
		return "Сервер Sonoryx отклонил пароль. Войдите заново с действующим паролем"
	default:
		return "Сервер Sonoryx отклонил подключение или связь завершилась"
	}
}

func (s *Session) Join(ctx context.Context, id uint64) error {
	s.bridge.Move(true)
	defer s.bridge.Move(false)
	return s.Client.JoinChannel(ctx, id)
}
func (s *Session) Mute(value bool) error {
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	before := s.Client.State().Audio.Muted
	// Core also checks its capture epoch for samples already handed to it.
	if value {
		s.bridge.Mute(true)
	}
	if err := s.Client.Voice().SetMuted(value); err != nil {
		return err
	}
	if !value {
		s.bridge.Mute(false)
	}
	if before != value {
		if value {
			s.Client.Sound().Play(sound.CueMicMuted)
		} else {
			s.Client.Sound().Play(sound.CueMicUnmuted)
		}
	}
	return nil
}

// Deafen plays the speaker cue as the desktop does: before cutting playback
// it waits out the cue, after restoring playback it plays the cue.
func (s *Session) Deafen(value bool) error {
	s.switchMu.Lock()
	defer s.switchMu.Unlock()
	before := s.Client.State().Audio.Deafened
	if before != value && value {
		s.Client.Sound().Play(sound.CueSpeakerMuted)
		if lead := s.Client.Sound().Lead(sound.CueSpeakerMuted); lead > 0 {
			select {
			case <-time.After(lead):
			case <-s.ctx.Done():
				return ErrExpired
			}
		}
	}
	if err := s.Client.Voice().SetDeafened(value); err != nil {
		return err
	}
	if before != value && !value {
		s.Client.Sound().Play(sound.CueSpeakerUnmuted)
	}
	return nil
}

// MessageReceived plays the incoming message cue. The page finds new
// messages, as the desktop chat store does. Cues closer than messageCueGap
// play once, so a burst of messages or a busy page rings a single time.
func (s *Session) MessageReceived() {
	s.cueMu.Lock()
	now := time.Now()
	if now.Sub(s.lastMessageCue) < messageCueGap {
		s.cueMu.Unlock()
		return
	}
	s.lastMessageCue = now
	s.cueMu.Unlock()
	s.Client.Chat().MessageReceived()
}

const messageCueGap = time.Second

func (s *Session) Offer(ctx context.Context, offer webrtc.SessionDescription) (webrtc.SessionDescription, error) {
	if err := webrtcaudio.ValidateOffer(offer); err != nil {
		return webrtc.SessionDescription{}, err
	}
	if !s.peerMu.TryLock() {
		return webrtc.SessionDescription{}, ErrPeerBusy
	}
	defer s.peerMu.Unlock()
	s.manager.mu.Lock()
	attached := s.socket
	s.manager.mu.Unlock()
	if !attached {
		return webrtc.SessionDescription{}, ErrNoSocket
	}
	if s.ctx.Err() != nil {
		return webrtc.SessionDescription{}, ErrExpired
	}
	if time.Since(s.lastOffer) < time.Second {
		return webrtc.SessionDescription{}, ErrPeerBusy
	}
	s.lastOffer = time.Now()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()

	// Close the old peer before starting a replacement. Its media can never
	// enter the new bridge generation or open another Sonoryx session.
	s.bridge.SetPeer(0)
	if s.peer != nil {
		s.peer.Close()
		s.peer = nil
	}
	s.peerID++
	cfg := s.manager.cfg
	peer, err := webrtcaudio.NewPeer(cfg.ICE, cfg.ICEPortMin, cfg.ICEPortMax, s.bridge, s.peerID, &s.manager.Audio)
	if err != nil {
		s.manager.Audio.Failures.Add(1)
		return webrtc.SessionDescription{}, err
	}
	answer, err := peer.Answer(ctx, offer)
	if err != nil || ctx.Err() != nil {
		peer.Close()
		s.manager.Audio.Failures.Add(1)
		if err == nil {
			err = ctx.Err()
		}
		return webrtc.SessionDescription{}, err
	}
	s.peer = peer
	s.bridge.SetPeer(s.peerID)
	return answer, nil
}
