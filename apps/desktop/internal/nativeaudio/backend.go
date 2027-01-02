package nativeaudio

import (
	"context"
	"errors"
	"log"
	"sync"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/aec3"
	"uniclog.io/sonoryx/internal/audio/localvqe"
)

type DeviceSelection struct {
	CaptureID  string
	PlaybackID string
}

// Controller owns audio device preferences and all desktop preview streams.
type Controller struct {
	ctx         context.Context
	cancel      context.CancelFunc
	logger      *log.Logger
	pipeline    previewPipeline
	listDevices func() (audio.DeviceList, error)
	changeMu    sync.Mutex
	space       *deviceSession
	call        *deviceSession
	callFocus   bool
	mu          sync.Mutex
	selection   DeviceSelection

	previewMu          sync.Mutex
	previewWanted      bool
	preview            *micPreview
	monitor            *SwitchablePlayer
	soundPreviewMu     sync.Mutex
	soundPreviewCancel context.CancelFunc
	soundPreviewRun    sync.Mutex
}

func NewController(logger *log.Logger) *Controller {
	ctx, cancel := context.WithCancel(context.Background())
	return &Controller{ctx: ctx, cancel: cancel, logger: logger, listDevices: ListDevices}
}

// AttachPipeline wires the desktop devices to client DSP before the app starts.
func (d *Controller) AttachPipeline(pipeline previewPipeline) { d.pipeline = pipeline }

func (d *Controller) LocalVQEAvailable() bool { return localvqe.Available() }

func (d *Controller) EchoCancellationAvailable() bool { return aec3.Available }

func (d *Controller) NewSession() audio.Session {
	return &deviceSession{controller: d, selection: d.DeviceSelection()}
}

func (d *Controller) NewCallSession() audio.Session {
	return &deviceSession{controller: d, selection: d.DeviceSelection(), call: true}
}

type deviceSession struct {
	call       bool
	controller *Controller
	selection  DeviceSelection
	recorder   *SwitchableRecorder
	player     *SwitchablePlayer
}

func (s *deviceSession) OpenRecorder(config audio.CodecConfig) (audio.Recorder, error) {
	recorder, err := NewSwitchableRecorder(config, s.selection.CaptureID)
	if recorder == nil {
		return nil, err
	}
	s.recorder = recorder
	if aec3.Available && s.player != nil {
		ref := &aec3.Reference{}
		s.player.ticks.mu.Lock()
		s.player.ticks.reference = ref
		s.player.ticks.mu.Unlock()
		recorder.canceller = aec3.New(ref)
	}
	return recorder, err
}

func (s *deviceSession) OpenPlayer(config audio.CodecConfig) (audio.DeafenPlayer, error) {
	player, err := NewSwitchablePlayer(config, s.selection.PlaybackID)
	if err != nil {
		return nil, err
	}
	s.player = player
	return player, nil
}

func (s *deviceSession) RunDeviceChanges(ctx context.Context) error {
	d := s.controller
	d.changeMu.Lock()
	slot := &d.space
	if s.call {
		slot = &d.call
	}
	*slot = s
	d.syncActiveSession()
	d.changeMu.Unlock()
	<-ctx.Done()
	d.changeMu.Lock()
	if *slot == s {
		*slot = nil
	}
	d.changeMu.Unlock()
	return ctx.Err()
}

// changeMu serializes registration, focus changes and native switches.
func (d *Controller) activeSession() *deviceSession {
	if d.callFocus || d.space == nil {
		return d.call
	}
	return d.space
}

func (d *Controller) syncActiveSession() {
	session := d.activeSession()
	if session == nil {
		return
	}
	// Exclusive capture admits one stream: the inactive session must let go of
	// the microphone. It opens the device again when the focus returns.
	for _, other := range []*deviceSession{d.space, d.call} {
		if other != nil && other != session {
			other.recorder.releaseExclusive()
		}
	}
	selection := d.DeviceSelection()
	if selection != session.selection || !session.recorder.Available() {
		if err := session.applySelection(&session.selection, selection, true, true); err != nil {
			d.logger.Printf("apply audio device during handover: %v", err)
			session.recorder.reportUnavailable()
		}
	}
}

func (d *Controller) SetCallFocus(active bool) {
	d.changeMu.Lock()
	defer d.changeMu.Unlock()
	d.callFocus = active
	d.syncActiveSession()
}

func (s *deviceSession) applySelection(current *DeviceSelection, next DeviceSelection, capture, playback bool) error {
	s.controller.logger.Printf("audio device switch: old_capture=%q new_capture=%q old_playback=%q new_playback=%q", current.CaptureID, next.CaptureID, current.PlaybackID, next.PlaybackID)
	var captureErr, playbackErr error
	if capture && (next.CaptureID != current.CaptureID || !s.recorder.Available()) {
		captureErr = s.recorder.Switch(next.CaptureID)
		if captureErr == nil {
			current.CaptureID = next.CaptureID
		}
	} else if playback && !s.recorder.Available() {
		// A missing microphone must not block a playback change.
		if err := s.recorder.Switch(current.CaptureID); err != nil {
			s.controller.logger.Printf("audio capture retry failed: capture=%q error=%v", current.CaptureID, err)
		}
	}
	if playback && next.PlaybackID != current.PlaybackID {
		playbackErr = s.player.Switch(next.PlaybackID)
		if playbackErr == nil {
			current.PlaybackID = next.PlaybackID
		}
	}
	err := errors.Join(captureErr, playbackErr)
	s.controller.logger.Printf("audio device switch completed: error=%v", err)
	return err
}

func (d *Controller) AudioDevices() (audio.DeviceList, error) { return d.listDevices() }

func (d *Controller) DeviceSelection() DeviceSelection {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.selection
}

func (d *Controller) SetCaptureDevice(id string) error {
	return d.setAudioDevice(id, true)
}

func (d *Controller) SetPlaybackDevice(id string) error {
	return d.setAudioDevice(id, false)
}

func (d *Controller) setAudioDevice(id string, capture bool) error {
	if err := d.ctx.Err(); err != nil {
		return err
	}
	d.changeMu.Lock()
	defer d.changeMu.Unlock()

	devices, err := d.listDevices()
	if err != nil {
		return err
	}
	available := devices.Playback
	if capture {
		available = devices.Capture
	}
	if id != "" {
		found := false
		for _, device := range available {
			if device.ID == id {
				found = true
				break
			}
		}
		if !found {
			return errors.New("audio device is no longer available")
		}
	}

	selection := d.DeviceSelection()
	changed := (capture && selection.CaptureID != id) || (!capture && selection.PlaybackID != id)
	session := d.activeSession()
	retryCapture := capture && session != nil && !session.recorder.Available()
	if !changed && !retryCapture {
		return nil
	}
	if capture {
		selection.CaptureID = id
	} else {
		selection.PlaybackID = id
	}

	if session != nil {
		if err := session.applySelection(&session.selection, selection, capture, !capture); err != nil {
			return err
		}
	}
	d.mu.Lock()
	d.selection = selection
	d.mu.Unlock()
	if changed {
		d.pipeline.LogAudioDeviceChange()
		d.restartPreview(capture)
	}
	return nil
}
