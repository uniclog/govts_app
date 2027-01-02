package clientcore

import (
	"errors"

	"uniclog.io/sonoryx/internal/audio"
	voiceclient "uniclog.io/sonoryx/internal/clientcore/internal/live"
)

var errAudioBackendRequired = errors.New("no PCM audio backend configured")

// AudioBackend provides PCM streams. The voice session closes opened streams to
// unblock reads and writes before it waits for its workers.
type AudioBackend interface {
	NewSession() audio.Session
}

type callAudioBackend interface {
	NewCallSession() audio.Session
	SetCallFocus(bool)
}

type callAudioFactory struct{ callAudioBackend }

func (f callAudioFactory) NewSession() audio.Session { return f.NewCallSession() }

type captureAvailability interface {
	Available() bool
	SetAvailabilityHandler(func(bool))
}

func (a *App) AudioConnectionState() (active, connected, captureAvailable bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.call != nil && !a.closed {
		state := a.call.state
		return true, state.ConnectionStatus() == voiceclient.ConnectionConnected, state.Audio.CaptureAvailable()
	}
	return a.active && !a.closed, !a.closed && a.state.ConnectionStatus() == voiceclient.ConnectionConnected, a.state.Audio.CaptureAvailable()
}

func (a *App) SetMonitor(write func([]int16)) { a.state.Audio.SetMonitor(write) }

func (a *App) LogAudioDeviceChange() {
	a.events.append("audio", EventAudioDevice, "Аудиоустройство изменено", 0)
}
