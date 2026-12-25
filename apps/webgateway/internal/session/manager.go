package session

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"
	"golang.org/x/time/rate"
	"uniclog.io/sonoryx/apps/webgateway/internal/config"
	"uniclog.io/sonoryx/apps/webgateway/internal/webrtcaudio"
	"uniclog.io/sonoryx/internal/auth"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/servers"
)

var (
	ErrCredentials  = errors.New("Неверный аккаунт или код доступа")
	ErrNickname     = errors.New("Введите никнейм длиной до 64 байт")
	ErrDuplicate    = errors.New("Этот аккаунт уже открыт в другой веб-сессии")
	ErrCapacity     = errors.New("Все места веб-шлюза заняты")
	ErrRate         = errors.New("Слишком много подключений. Повторите позже")
	ErrExpired      = errors.New("Веб-сессия завершена. Войдите заново")
	ErrSocketActive = errors.New("Эта веб-сессия уже открыта в другой вкладке")
	// Sonoryx refused the server password typed on the login page.
	ErrServerPassword         = errors.New("Неверный пароль сервера")
	ErrServerPasswordRequired = errors.New("Для входа на сервер нужен пароль")
	ErrServerPasswordFormat   = errors.New("Пароль сервера должен быть текстом длиной до 256 байт")
)

type Manager struct {
	cfg          config.Config
	pinsPath     string
	accounts     map[string]Account
	admission    *rate.Limiter
	registration *rate.Limiter

	mu        sync.Mutex
	closed    bool
	byToken   map[string]*Session
	byAccount map[string]*Session
	lastLogin map[string]time.Time
	// closing counts sessions Refused took out of byAccount that are still
	// closing their Sonoryx connection; they keep their place in MaxSessions.
	closing       int
	workers       sync.WaitGroup
	Audio         webrtcaudio.Counters
	LoginFailures uint64
}

func NewManager(cfg config.Config, pinsPath string, accounts map[string]Account) *Manager {
	return &Manager{
		cfg: cfg, pinsPath: filepath.Clean(pinsPath), accounts: accounts, admission: rate.NewLimiter(rate.Every(3*time.Second), 6),
		registration: rate.NewLimiter(rate.Every(6*time.Minute), 5),
		byToken:      make(map[string]*Session), byAccount: make(map[string]*Session), lastLogin: make(map[string]time.Time),
	}
}

func (m *Manager) Login(accountID, credential string) (*Session, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.accounts[accountID]
	if !a.Accepts(credential) {
		m.LoginFailures++
		return nil, "", ErrCredentials
	}
	return m.open(a, false, m.cfg.Password)
}

// LoginNickname opens a browser-identity session. The server password is the
// one typed on the login page, as in the desktop client: Sonoryx checks it, so
// a password-protected server stays closed to visitors who do not know it.
func (m *Manager) LoginNickname(name, password, browserToken string) (*Session, string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	name = norm.NFKC.String(name)
	if !validName(name) {
		m.LoginFailures++
		return nil, "", "", ErrNickname
	}
	if auth.ValidatePassword(password) != nil {
		m.LoginFailures++
		return nil, "", "", ErrServerPasswordFormat
	}
	account := m.browserAccount(name, browserToken)
	var fresh bool
	if account.ID != "" {
		if _, err := os.Stat(account.identityPath); errors.Is(err, os.ErrNotExist) {
			account = Account{}
		} else if err != nil {
			return nil, "", "", err
		}
	}
	if account.ID == "" {
		fresh = true
		browserToken = NewToken()
		account = m.browserAccount(name, browserToken)
	}
	s, token, err := m.open(account, fresh, password)
	return s, token, browserToken, err
}

func (m *Manager) browserAccount(name, token string) Account {
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != 32 {
		return Account{}
	}
	id := fmt.Sprintf("browser-%x", sha256.Sum256(raw))
	browsers := filepath.Join(m.cfg.StateDir, "browsers")
	return Account{ID: id, Name: name, identityPath: filepath.Join(browsers, id+".seed"), dataDir: filepath.Join(browsers, id)}
}

// open is called with m.mu held.
func (m *Manager) open(a Account, fresh bool, password string) (*Session, string, error) {
	if m.closed {
		return nil, "", ErrExpired
	}
	if m.byAccount[a.ID] != nil {
		return nil, "", ErrDuplicate
	}
	if len(m.byAccount)+m.closing >= m.cfg.MaxSessions {
		return nil, "", ErrCapacity
	}
	now := time.Now()
	for id, at := range m.lastLogin {
		if now.Sub(at) >= 5*time.Second {
			delete(m.lastLogin, id)
		}
	}
	if now.Sub(m.lastLogin[a.ID]) < 5*time.Second || !m.admission.Allow() {
		return nil, "", ErrRate
	}
	if fresh {
		if !m.registration.Allow() {
			return nil, "", ErrRate
		}
		if _, err := identity.LoadOrCreate(a.identityPath); err != nil {
			return nil, "", err
		}
	}
	bridge := webrtcaudio.NewBridge()
	// The SDK restores the account's audio settings and participant volumes
	// from dataDir/settings.json and saves every change there.
	host, err := sdkhost.Open(sdkhost.Config{DataDir: a.dataDir, Audio: bridge, IdentityPath: a.identityPath, PinsPath: m.pinsPath})
	if err != nil {
		return nil, "", err
	}
	client := host.Client.(*sdk.Client)
	if m.cfg.MediaFingerprint != "" {
		// The operator configured the media key, so screen sharing starts
		// trusted, as after a confirmed key on desktop.
		err = host.Settings.Update(func(s *clientsettings.Settings) {
			s.TrustedMediaKeys = clientsettings.SetMediaPin(s.TrustedMediaKeys, servers.Key(m.cfg.Endpoint), m.cfg.MediaFingerprint)
		})
	}
	if err == nil {
		err = client.Voice().SetMuted(true)
	}
	if err == nil {
		err = client.Connect(sdk.ConnectOptions{Server: m.cfg.Endpoint, Name: a.Name, Password: password})
	}
	if err != nil {
		_ = client.Close(context.Background())
		return nil, "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{
		Client: client, Files: host.Files, bridge: bridge, manager: m, ctx: ctx, cancel: cancel,
		account: a.ID, token: NewToken(), identityPath: a.identityPath, dataDir: a.dataDir,
	}
	s.woken = make(chan struct{}, 1)
	s.Friends.Name = func() string { return a.Name }
	s.Friends.Event = s.friendsEvent
	m.byAccount[a.ID], m.byToken[s.token] = s, s
	m.lastLogin[a.ID] = now
	s.scheduleIdle(now.Add(m.cfg.ReconnectGrace))
	m.workers.Go(s.run)
	return s, s.token, nil
}

// Refused counts a login that Sonoryx turned down and lets the same account
// try again at once: the per-address login limit still applies. The refused
// session never reached the page, so its account slot is released here rather
// than after its Sonoryx connection has closed.
func (m *Manager) Refused(s *Session) {
	s.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.LoginFailures++
	delete(m.lastLogin, s.account)
	m.releaseLocked(s)
}

// Abandon closes a session whose login request ended before the page got its
// cookie, and frees its account slot at once.
func (m *Manager) Abandon(s *Session) {
	s.cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releaseLocked(s)
}

// releaseLocked frees the account slot of a session that is closing. Called
// with m.mu held.
func (m *Manager) releaseLocked(s *Session) {
	if m.byAccount[s.account] == s {
		delete(m.byAccount, s.account)
		s.released = true
		m.closing++
	}
}

// finishLocked forgets a session whose Sonoryx connection has closed. Called
// with m.mu held.
func (m *Manager) finishLocked(s *Session) {
	if s.released {
		m.closing--
		s.released = false
	} else if m.byAccount[s.account] == s {
		delete(m.byAccount, s.account)
	}
}

func (m *Manager) Lookup(token string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.byToken[token]
	if s == nil || s.ctx.Err() != nil {
		return nil
	}
	return s
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, s := range m.byToken {
		s.cancel()
	}
	m.mu.Unlock()
	m.workers.Wait()
}

type Metrics struct {
	Active                     int
	LoginFailures              uint64
	WebRTCFailures             uint64
	RTPReceived                uint64
	RTPMissing                 uint64
	PlaybackQueueMeanMS        float64
	SonoryxRTTMeanMS           float64
	SonoryxIncomingLossMeanPct float64
	SonoryxOutgoingLossMeanPct float64
}

func (m *Manager) Metrics() Metrics {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := Metrics{Active: len(m.byToken), LoginFailures: m.LoginFailures, WebRTCFailures: m.Audio.Failures.Load(), RTPReceived: m.Audio.RTPReceived.Load(), RTPMissing: m.Audio.RTPMissing.Load()}
	if samples := m.Audio.PCMSamples.Load(); samples > 0 {
		result.PlaybackQueueMeanMS = float64(m.Audio.PCMDelayMicros.Load()) / float64(samples) / 1000
	}
	var rtt, in, out int
	for _, s := range m.byToken {
		stats := s.Client.Diag().Stats()
		if stats.PingAvailable {
			rtt++
			result.SonoryxRTTMeanMS += stats.PingMS
		}
		if stats.IncomingKnown {
			in++
			result.SonoryxIncomingLossMeanPct += stats.IncomingLoss
		}
		if stats.OutgoingKnown {
			out++
			result.SonoryxOutgoingLossMeanPct += stats.OutgoingLoss
		}
	}
	result.SonoryxRTTMeanMS /= float64(max(rtt, 1))
	result.SonoryxIncomingLossMeanPct /= float64(max(in, 1))
	result.SonoryxOutgoingLossMeanPct /= float64(max(out, 1))
	return result
}
