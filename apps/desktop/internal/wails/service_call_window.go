package wailsui

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"uniclog.io/sonoryx/internal/friendchat"
)

type callWindows struct {
	mu      sync.Mutex
	current *callWindow
	closed  bool
}

type callWindow struct {
	id        string
	target    friendchat.CallTarget
	window    *application.WebviewWindow
	started   bool
	cancelCue context.CancelFunc
}

func (w *callWindow) stopCue() {
	if w.cancelCue != nil {
		w.cancelCue()
		w.cancelCue = nil
	}
}

// OpenFriendCall opens the server picker in a native window. Incoming calls
// enter the same path directly from the Friends event handler.
func (s *Service) OpenFriendCall(contact string) error {
	return s.openFriendCall(contact, "")
}

func (s *Service) openFriendCall(contact, message string) error {
	app := application.Get()
	if app == nil {
		return errors.New("application is not ready")
	}
	target, err := s.friends.CallTarget(contact, message)
	if err != nil {
		return err
	}
	ui := &s.callWindows
	ui.mu.Lock()
	if ui.closed {
		ui.mu.Unlock()
		return errors.New("application is closing")
	}
	var picker *application.WebviewWindow
	if current := ui.current; current != nil && message != "" && !current.started && current.target.MessageID == "" {
		// A live invitation takes priority over an idle server picker.
		picker = current.window
		current.stopCue()
		ui.current = nil
	}
	if current := ui.current; current != nil {
		window := current.window
		ui.mu.Unlock()
		if message == "" && window != nil {
			if window.IsMinimised() {
				window.Restore()
			}
			window.Show()
			window.Focus()
		}
		return nil
	}
	w := &callWindow{id: strconv.FormatInt(time.Now().UnixNano(), 10), target: target}
	ui.current = w
	ui.mu.Unlock()

	if picker != nil {
		picker.Close()
	}
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "friend-call-" + w.id, Title: "Sonoryx — " + target.Name,
		URL: "/?call=" + w.id, Width: 380, Height: 440, MinWidth: 340, MinHeight: 390,
		BackgroundColour: application.NewRGB(16, 18, 22),
	})
	window.RegisterHook(events.Common.WindowClosing, func(*application.WindowEvent) {
		s.closeCallWindow(w)
	})
	ui.mu.Lock()
	w.window = window
	stale := ui.current != w || ui.closed
	ui.mu.Unlock()
	if stale {
		window.Close()
	}
	return nil
}

func (s *Service) closeCallWindow(w *callWindow) {
	ui := &s.callWindows
	ui.mu.Lock()
	if ui.current != w {
		ui.mu.Unlock()
		return
	}
	ui.current = nil
	w.stopCue()
	started, target := w.started, w.target
	if started {
		s.friends.EndCall()
	}
	ui.mu.Unlock()
	if started && s.audio != nil {
		go s.audio.PlayCallCue(context.Background(), "ended")
	}
	if !started && target.MessageID != "" {
		go func() { _ = s.friends.DeclineCall(target.Contact, target.MessageID) }()
	}
}

// All controls are scoped to the owning window. A late request from a closed
// webview cannot act on a newer call or consume its connection error.
func (ui *callWindows) active(id string) *callWindow {
	if ui.closed || ui.current == nil || ui.current.id != id {
		return nil
	}
	return ui.current
}

func (s *Service) StartFriendCall(id, address string) error {
	ui := &s.callWindows
	ui.mu.Lock()
	defer ui.mu.Unlock()
	w := ui.active(id)
	if w == nil || w.started || (address == "") != (w.target.MessageID != "") {
		return errors.New("call window unavailable")
	}
	if err := s.friends.StartCall(s.sdk, w.target.Contact, address, w.target.MessageID); err != nil {
		return err
	}
	w.started = true
	w.stopCue()
	return nil
}

func (s *Service) FriendCall(id string) friendchat.CallView {
	ui := &s.callWindows
	ui.mu.Lock()
	defer ui.mu.Unlock()
	w := ui.active(id)
	if w == nil || !w.started {
		return friendchat.CallView{}
	}
	view := s.friends.CallView(s.sdk)
	if view.Phase == "" {
		w.started = false
		w.target.MessageID, w.target.Expires, w.target.Address = "", 0, ""
		w.stopCue()
		if s.audio != nil {
			go s.audio.PlayCallCue(context.Background(), "ended")
		}
	}
	return view
}

func (s *Service) EndFriendCall(id string) {
	ui := &s.callWindows
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if w := ui.active(id); w != nil && w.started {
		w.stopCue()
		s.friends.EndCall()
	}
}

func (s *Service) MuteFriendCall(id string, muted bool) error {
	ui := &s.callWindows
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if w := ui.active(id); w != nil && w.started {
		return s.sdk.MuteCall(muted)
	}
	return errors.New("call window unavailable")
}

// FriendCallTarget returns an empty contact for a stale or withdrawn invitation.
// The URL contains only the window ID. It never contains an invitation or key.
func (s *Service) FriendCallTarget(id string) friendchat.CallTarget {
	ui := &s.callWindows
	ui.mu.Lock()
	current := ui.active(id)
	if current == nil {
		ui.mu.Unlock()
		return friendchat.CallTarget{}
	}
	target, started := current.target, current.started
	ui.mu.Unlock()
	if target.MessageID != "" && !started {
		if _, err := s.friends.CallTarget(target.Contact, target.MessageID); err != nil {
			return friendchat.CallTarget{}
		}
	}
	return target
}

// FriendCallCue changes the signal only on a phase change. A pending call
// rings in short pulses. Closing the window cancels any future pulses.
func (s *Service) FriendCallCue(id, phase string) {
	ui := &s.callWindows
	ui.mu.Lock()
	defer ui.mu.Unlock()
	w := ui.active(id)
	if w == nil {
		return
	}
	switch phase {
	case "incoming":
		if w.started || w.target.MessageID == "" {
			return
		}
	case "ringing", "connected":
		if !w.started {
			return
		}
	case "":
		w.stopCue()
		return
	default:
		return
	}
	w.stopCue()
	if s.audio == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.cancelCue = cancel
	go func() {
		defer cancel()
		repeat := phase == "incoming" || phase == "ringing"
		for ctx.Err() == nil {
			s.audio.PlayCallCue(ctx, phase)
			if !repeat {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
}
