package wailsui

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"uniclog.io/sonoryx/apps/desktop/internal/clientupdate"
	"uniclog.io/sonoryx/internal/audio"
)

const (
	localVQETimeout = 45 * time.Minute
	// A slow download may continue as long as data keeps arriving.
	localVQEStallTimeout = 2 * time.Minute
)

type localVQEState struct {
	mu       sync.Mutex
	download func(context.Context, func(int64, int64)) error
	notify   func()
	pending  context.Context
	cancel   context.CancelFunc
	failure  string
	progress int
}

func ConfigureLocalVQE(s *Service, download func(context.Context, func(int64, int64)) error, notify func()) {
	s.localVQE.download = download
	s.localVQE.notify = notify
}

// ResumeLocalVQE downloads the module for a filter saved by the user. Each
// client version needs its own module, so an update leaves the cache empty.
func ResumeLocalVQE(s *Service) {
	settings, err := s.settings.Load()
	if err != nil || settings.NoiseSuppressor != audio.NoiseGTCRN {
		return
	}
	state := &s.localVQE
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.download == nil || state.pending != nil || s.sdk.State().Audio.LocalVQEAvailable {
		return
	}
	s.startLocalVQE()
}

func StopLocalVQE(s *Service) {
	state := &s.localVQE
	state.mu.Lock()
	defer state.mu.Unlock()
	state.stop()
}

func (state *localVQEState) stop() {
	if state.cancel != nil {
		state.cancel()
	}
	state.pending, state.cancel = nil, nil
	state.progress, state.failure = 0, ""
}

func (state *localVQEState) snapshot(dto *AudioStateDTO) {
	dto.LocalVQEDownloadable = state.download != nil
	if state.pending != nil {
		dto.LocalVQEDownload = "downloading"
		dto.LocalVQEProgress = state.progress
	} else {
		dto.LocalVQEDownload = state.failure
	}
}

func (s *Service) DismissLocalVQEError() {
	s.localVQE.mu.Lock()
	defer s.localVQE.mu.Unlock()
	s.localVQE.failure = ""
}

func (s *Service) SetNoiseSuppressor(mode string) error {
	state := &s.localVQE
	state.mu.Lock()
	defer state.mu.Unlock()
	if mode == audio.NoiseGTCRN && state.pending != nil {
		return nil
	}
	state.stop()
	if mode != audio.NoiseGTCRN || state.download == nil || s.sdk.State().Audio.LocalVQEAvailable {
		return s.sdk.Voice().SetNoiseSuppressor(mode)
	}

	s.startLocalVQE()
	return nil
}

// startLocalVQE is called under state.mu. It leaves the active filter and the
// saved preference intact until installation succeeds.
func (s *Service) startLocalVQE() {
	state := &s.localVQE
	state.pending, state.cancel = context.WithTimeout(context.Background(), localVQETimeout)
	go s.downloadLocalVQE(state.pending, state.cancel)
}

func (s *Service) downloadLocalVQE(ctx context.Context, cancel context.CancelFunc) {
	state := &s.localVQE
	stall := time.AfterFunc(localVQEStallTimeout, cancel)
	defer stall.Stop()
	err := state.download(ctx, func(written, total int64) {
		stall.Reset(localVQEStallTimeout)
		state.mu.Lock()
		percent := int(100 * written / total)
		if state.pending == ctx && (percent >= state.progress+5 || percent == 100) {
			state.progress = percent
			state.mu.Unlock()
			state.notify()
			return
		}
		state.mu.Unlock()
	})
	state.mu.Lock()
	if state.pending != ctx {
		state.mu.Unlock()
		return
	}
	state.stop()
	if err == nil {
		err = s.sdk.Voice().SetNoiseSuppressor(audio.NoiseGTCRN)
	}
	if err != nil {
		log.Printf("LocalVQE download: %v", err)
		state.failure = "failed"
		if errors.Is(err, clientupdate.ErrLocalVQEMissing) {
			state.failure = "missing"
		}
	}
	state.mu.Unlock()
	state.notify()
}
