package sdk

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk/internal/profile"
	"uniclog.io/sonoryx/sdk/voice"
)

func openTestHost(t *testing.T, dir string) *sdkhost.Host {
	t.Helper()
	host, err := sdkhost.Open(sdkhost.Config{DataDir: dir, Audio: coreAudio{device: NullAudio{}}})
	if err != nil {
		t.Fatal(err)
	}
	return host
}

func TestHostKeepsHostFieldsAndSDKSettings(t *testing.T) {
	dir := t.TempDir()
	host := openTestHost(t, dir)
	client, ok := host.Client.(*Client)
	if !ok || host.Preview == nil || host.Settings == nil {
		t.Fatalf("host = %+v", host)
	}
	if _, err := host.Settings.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh load error = %v", err)
	}
	// The host changes audio through the SDK and writes only its own fields,
	// as the desktop does.
	if err := client.Voice().SetMicrophoneGain(1.25); err != nil {
		t.Fatal(err)
	}
	if err := client.SetDisplayName("Desk"); err != nil {
		t.Fatal(err)
	}
	if err := host.Settings.Update(func(s *clientsettings.Settings) {
		s.Theme = "light"
		s.Hotkeys = map[string]string{"mute": "Ctrl+M"}
	}); err != nil {
		t.Fatal(err)
	}
	// Load hands out copies: changing them changes nothing saved.
	loaded, err := host.Settings.Load()
	if err != nil || loaded.Hotkeys["mute"] != "Ctrl+M" || loaded.MicrophoneGain != 1.25 {
		t.Fatalf("load = %+v, %v", loaded, err)
	}
	loaded.Hotkeys["mute"] = "Ctrl+X"
	if again, _ := host.Settings.Load(); again.Hotkeys["mute"] != "Ctrl+M" {
		t.Fatal("Load shared its map with the caller")
	}
	// SDK setters keep the host's fields.
	if err := client.Voice().SetVADMode(voice.VADModeLevel); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	reopened := openTestHost(t, dir)
	defer reopened.Client.(*Client).Close(context.Background())
	loaded, err = reopened.Settings.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Theme != "light" || loaded.Hotkeys["mute"] != "Ctrl+M" || loaded.DisplayName != "Desk" || loaded.VADMode != voice.VADModeLevel {
		t.Fatalf("after restart = %+v", loaded)
	}
	if got := reopened.Client.(*Client).State().Audio.MicrophoneGain; got != 1.25 {
		t.Fatalf("restored gain = %v", got)
	}
	if err := reopened.Client.(*Client).Voice().TestMicrophone(context.Background()); err == nil {
		t.Fatal("hosted client ran the SDK microphone test without a device")
	}
}

func TestHostReportsDamagedSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/settings.json", []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	host := openTestHost(t, dir)
	defer host.Client.(*Client).Close(context.Background())
	if _, err := host.Settings.Load(); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("damaged load error = %v", err)
	}
}

// A setter that races with Close must not write settings.json afterwards:
// the web gateway may already have opened the same file for a new session.
func TestCloseStopsSettingsWrites(t *testing.T) {
	dir := t.TempDir()
	host := openTestHost(t, dir)
	client := host.Client.(*Client)
	if err := client.Voice().SetMicrophoneGain(1.5); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Close did not write the pending change: %v", err)
	}
	if err := host.Settings.Update(func(s *clientsettings.Settings) { s.DisplayName = "late" }); !errors.Is(err, ErrClosed) {
		t.Fatalf("Update after Close = %v, want ErrClosed", err)
	}
	_ = client.Voice().SetMicrophoneGain(0.5)
	client.Voice().SetVADEnabled(true)
	if err := client.FlushPreferences(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * profile.SaveDelay)
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, saved) {
		t.Fatalf("settings changed after Close: %v\nbefore %s\nafter  %s", err, saved, after)
	}
}
