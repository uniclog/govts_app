package clientcore

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/auth"
	voiceclient "uniclog.io/sonoryx/internal/clientcore/internal/live"
	"uniclog.io/sonoryx/internal/network"
)

type CallOptions struct {
	Call     auth.Call
	Server   network.ID
	User     network.ID
	Address  string
	Name     string
	Reserved func() error
	Answered func() error
}

type DirectCall struct {
	state          *voiceclient.State
	cancel         context.CancelFunc
	done           chan struct{}
	mu             sync.Mutex
	answered       time.Time
	reserved       bool
	reconnectUntil time.Time
}

type CallView struct {
	Phase     string `json:"phase"`
	StartedMS int64  `json:"startedMs"`
	Muted     bool   `json:"muted"`
}

func (a *App) CallView() CallView {
	a.mu.Lock()
	call := a.call
	a.mu.Unlock()
	if call == nil {
		return CallView{}
	}
	call.mu.Lock()
	defer call.mu.Unlock()
	view := CallView{Phase: "connecting"}
	view.Muted, _, _ = call.state.Audio.Snapshot()
	if !call.answered.IsZero() {
		view.StartedMS = call.answered.UnixMilli()
		view.Phase = "reconnecting"
		if call.state.CallConnected() {
			view.Phase = "connected"
		}
	} else if call.reserved {
		view.Phase = "ringing"
	}
	return view
}

func (a *App) MuteCall(muted bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.call == nil {
		return errors.New("no active call")
	}
	return a.call.state.Audio.SetMuted(muted)
}

func (a *App) RunCall(ctx context.Context, options CallOptions) error {
	endpoint, err := ParseServerEndpoint(options.Address)
	if err != nil {
		return err
	}
	account, err := a.loadClientIdentity()
	if err != nil {
		return err
	}
	keys, err := network.DeriveChatKeys(account.Seed())
	if err != nil || keys.ID() != options.User {
		return errors.New("call identity does not match Friends")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	call := &DirectCall{state: voiceclient.NewState(0, options.Name), cancel: cancel, done: make(chan struct{})}
	call.state.Audio.PauseForCall(true)
	a.mu.Lock()
	if a.closed || a.call != nil {
		a.mu.Unlock()
		return errors.New("call unavailable")
	}
	call.state.Audio.CopyCallSettings(a.state.Audio)
	a.call = call
	a.mu.Unlock()
	defer func() {
		if backend, ok := a.audio.(callAudioBackend); ok {
			backend.SetCallFocus(false)
		}
		a.state.Audio.PauseForCall(false)
		a.mu.Lock()
		a.call = nil
		a.mu.Unlock()
		close(call.done)
	}()
	backoff := newReconnectBackoff()
	for {
		err = a.runCallSession(ctx, call, &options, endpoint, keys)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, voiceclient.ErrCallEnded) {
			return nil
		}
		if options.Call.Previous == 0 || !retryCallError(err) {
			return err
		}
		if call.reconnectUntil.IsZero() {
			call.reconnectUntil = time.Now().Add(30 * time.Second)
			backoff.Reset()
			call.state.InvalidateSession(voiceclient.ConnectionReconnecting)
		}
		remaining := time.Until(call.reconnectUntil)
		if remaining <= 0 {
			return err
		}
		if !a.waitForReconnect(ctx, min(remaining, backoff.Next())) {
			return ctx.Err()
		}
	}
}

func retryCallError(err error) bool {
	var rejected *voiceclient.AuthenticationRejectedError
	if errors.As(err, &rejected) {
		return rejected.Temporary()
	}
	var networkErr net.Error
	return errors.Is(err, voiceclient.ErrConnectionLost) || errors.As(err, &networkErr)
}

func (a *App) runCallSession(ctx context.Context, call *DirectCall, options *CallOptions, endpoint netip.AddrPort, keys *network.ChatKeys) error {
	conn, codec, err := openClientPacketConn(endpoint)
	if err != nil {
		return err
	}
	defer conn.Close()
	handshakeCtx := ctx
	if !call.reconnectUntil.IsZero() {
		var cancel context.CancelFunc
		handshakeCtx, cancel = context.WithDeadline(ctx, call.reconnectUntil)
		defer cancel()
	}
	result, err := voiceclient.PerformCallHandshake(handshakeCtx, conn, codec, options.Name, keys, a.pinsPath, endpoint.String(), handshakeAttemptTimeout, handshakeAttempts, options.Call, options.Server)
	if err != nil {
		return err
	}
	if err := conn.BindSession(result.SessionID); err != nil {
		return err
	}
	if _, err := call.state.StartSession(result.SessionID); err != nil {
		_ = voiceclient.Disconnect(conn, result.SessionID)
		return err
	}
	first := options.Call.Previous == 0
	options.Call.Previous = result.SessionID
	if first && options.Reserved != nil {
		if err := options.Reserved(); err != nil {
			_ = voiceclient.Disconnect(conn, result.SessionID)
			return err
		}
		call.mu.Lock()
		call.reserved = true
		call.mu.Unlock()
	}
	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	changed, unsubscribe := call.state.Subscribe(sessionCtx)
	defer unsubscribe()
	observed := make(chan error, 1)
	go func() {
		observed <- a.observeCall(sessionCtx, call, changed, options.Answered)
		cancel()
	}()
	backend := a.audio
	if native, ok := backend.(callAudioBackend); ok {
		backend = callAudioFactory{native}
	}
	err = runSession(sessionCtx, conn, call.state, backend, options.Name, eventWriter{log: a.events}, a.logger, first, 0, func() {
		call.reconnectUntil = time.Time{}
	})
	cancel()
	if observerErr := <-observed; observerErr != nil && !errors.Is(observerErr, context.Canceled) {
		return observerErr
	}
	return err
}

func (a *App) observeCall(ctx context.Context, call *DirectCall, changed <-chan struct{}, answered func() error) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, ok := <-changed:
			if !ok {
				return ctx.Err()
			}
			if !call.state.CallConnected() {
				continue
			}
			// A private room has no public presence events. Refresh the
			// participant list as soon as the peer appears in voice state.
			call.state.RequestResync(call.state.Generation())
			call.mu.Lock()
			first := call.answered.IsZero()
			if first {
				call.answered = time.Now()
			}
			call.mu.Unlock()
			if first && answered != nil {
				if err := answered(); err != nil {
					return err
				}
			}
			a.state.Audio.PauseForCall(true)
			if backend, ok := a.audio.(callAudioBackend); ok {
				backend.SetCallFocus(true)
			}
			call.state.Audio.PauseForCall(false)
			<-ctx.Done()
			return ctx.Err()
		}
	}
}
