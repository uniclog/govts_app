package wailsui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk"
)

// openHostedService builds the service as the app does: an SDK client in
// dir and the service attached to it. Close it with closeHostedService to
// restart on the same directory.
func openHostedService(t *testing.T, dir string) (*Service, error) {
	t.Helper()
	host, err := sdkhost.Open(sdkhost.Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(host.Client.(*sdk.Client))
	err = Attach(service, host)
	t.Cleanup(func() { _ = service.sdk.Close(context.Background()) })
	return service, err
}

func newHostedService(t *testing.T, dir string) *Service {
	t.Helper()
	service, err := openHostedService(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func closeHostedService(t *testing.T, s *Service) {
	t.Helper()
	if err := s.sdk.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestServicePersistsAndRestoresSettings(t *testing.T) {
	dir := t.TempDir()
	first := newHostedService(t, dir)
	if err := first.sdk.SetDisplayName("  Alice  "); err != nil {
		t.Fatal(err)
	}
	if err := first.SetDeafened(true); err != nil {
		t.Fatal(err)
	}
	if err := first.SetRNNoiseEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := first.SetRNNoiseSensitivity(0.64); err != nil {
		t.Fatal(err)
	}
	if err := first.SetVADMode("level"); err != nil {
		t.Fatal(err)
	}
	if err := first.SetVADSensitivity(0.73); err != nil {
		t.Fatal(err)
	}
	if err := first.SetVADEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := first.SetTheme(clientsettings.ThemeLight); err != nil {
		t.Fatal(err)
	}
	if err := first.SetCloseToTray(true); err != nil {
		t.Fatal(err)
	}
	if err := first.SetLocale("en"); err != nil {
		t.Fatal(err)
	}
	closeHostedService(t, first)

	second := newHostedService(t, dir)
	view := second.sdk.State().Audio
	if !view.Deafened || view.NoiseSuppression || view.NoiseStrength != 0.64 || !view.VADEnabled || view.VADMode != "level" || view.VADSensitivity != 0.73 {
		t.Fatalf("restored settings = %+v", view)
	}
	if got := second.SavedDisplayName(); got != "Alice" {
		t.Fatalf("restored display name = %q", got)
	}
	if second.Theme() != clientsettings.ThemeLight || !second.CloseToTray() || second.Locale() != "en" {
		t.Fatalf("theme %q, tray %t, locale %q", second.Theme(), second.CloseToTray(), second.Locale())
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsCanRecoverAfterMalformedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	service, err := openHostedService(t, dir)
	if err == nil {
		t.Fatal("malformed settings file was accepted")
	}
	// SDK setters save after a short delay; Flush writes now.
	if err := service.SetRNNoiseEnabled(false); err != nil {
		t.Fatalf("replace malformed settings: %v", err)
	}
	if err := service.sdk.FlushPreferences(); err != nil {
		t.Fatal(err)
	}
	if _, err := clientsettings.NewStore(path).Load(); err != nil {
		t.Fatalf("saved replacement settings: %v", err)
	}
}

// Volumes, their switch and the server history live in the SDK; the
// desktop reads them back after a restart.
func TestSDKOwnedSettingsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	first := newHostedService(t, dir)
	if !first.RememberParticipantVolumes() {
		t.Fatal("remembering must be on without a settings file")
	}
	if err := first.SetRememberParticipantVolumes(false); err != nil {
		t.Fatal(err)
	}
	closeHostedService(t, first)
	second := newHostedService(t, dir)
	if second.RememberParticipantVolumes() {
		t.Fatal("a disabled setting must stay disabled after a restart")
	}
	if err := second.SetServerFavorite("192.0.2.1:9000", true); err != errServerNotInHistory {
		t.Fatalf("unknown server error = %v", err)
	}
	if got := second.RecentServers(); len(got) != 0 {
		t.Fatalf("history = %+v", got)
	}
}
