package wailsui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"uniclog.io/sonoryx/apps/desktop/internal/clientupdate"
	"uniclog.io/sonoryx/internal/audio"
)

func TestLocalVQESelectionDuringDownload(t *testing.T) {
	service := newHostedService(t, t.TempDir())
	t.Cleanup(func() { StopLocalVQE(service) })
	progress := make(chan struct{})
	cancelled := make(chan struct{})
	ConfigureLocalVQE(service, func(ctx context.Context, report func(int64, int64)) error {
		report(3, 10)
		close(progress)
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	}, func() {})
	if err := service.SetNoiseSuppressor(audio.NoiseGTCRN); err != nil {
		t.Fatal(err)
	}
	select {
	case <-progress:
	case <-time.After(time.Second):
		t.Fatal("no progress")
	}
	view := service.Snapshot().Audio
	if view.NoiseSuppressor != audio.NoiseRNNoise || view.LocalVQEDownload != "downloading" || view.LocalVQEProgress != 30 {
		t.Fatalf("audio state during download: %+v", view)
	}
	if err := service.SetNoiseSuppressor(audio.NoiseOff); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("download was not cancelled")
	}
	view = service.Snapshot().Audio
	if view.NoiseSuppressor != audio.NoiseOff || view.LocalVQEDownload != "" {
		t.Fatalf("audio state after cancellation: %+v", view)
	}
}

func TestLocalVQEErrorDismissalAndRetry(t *testing.T) {
	service := newHostedService(t, t.TempDir())
	t.Cleanup(func() { StopLocalVQE(service) })
	changed := make(chan struct{}, 1)
	ConfigureLocalVQE(service, func(context.Context, func(int64, int64)) error {
		return clientupdate.ErrLocalVQEMissing
	}, func() { changed <- struct{}{} })
	for range 2 {
		if err := service.SetNoiseSuppressor(audio.NoiseGTCRN); err != nil {
			t.Fatal(err)
		}
		select {
		case <-changed:
		case <-time.After(time.Second):
			t.Fatal("no download result")
		}
		if view := service.Snapshot().Audio; view.LocalVQEDownload != "missing" || view.NoiseSuppressor != audio.NoiseRNNoise {
			t.Fatalf("missing package: %+v", view)
		}
		service.DismissLocalVQEError()
		if view := service.Snapshot().Audio; view.LocalVQEDownload != "" || view.NoiseSuppressor != audio.NoiseRNNoise {
			t.Fatalf("dismissed error: %+v", view)
		}
	}
}

func TestLocalVQEResumesSavedFilter(t *testing.T) {
	for _, saved := range []string{audio.NoiseGTCRN, audio.NoiseOff} {
		t.Run(saved, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"version":1,"noiseSuppressor":"`+saved+`"}`), 0600); err != nil {
				t.Fatal(err)
			}
			service := newHostedService(t, dir)
			t.Cleanup(func() { StopLocalVQE(service) })
			ConfigureLocalVQE(service, func(ctx context.Context, _ func(int64, int64)) error {
				<-ctx.Done()
				return ctx.Err()
			}, func() {})
			ResumeLocalVQE(service)
			want := ""
			if saved == audio.NoiseGTCRN {
				want = "downloading"
			}
			if got := service.Snapshot().Audio.LocalVQEDownload; got != want {
				t.Fatalf("download state %q, want %q", got, want)
			}
		})
	}
}
