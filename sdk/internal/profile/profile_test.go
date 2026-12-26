package profile

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/rnnoise"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
)

// Setters change the pin map and the server list in place; a write running
// at the same time must not read them (run with -race).
func TestFlushWritesACopyWhileSettersRun(t *testing.T) {
	dir := t.TempDir()
	store := Open(dir, clientcore.New(clientcore.Options{}), t.Logf)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			server := "192.0.2." + strconv.Itoa(i%50) + ":9000"
			store.Update(func(s *clientsettings.Settings) {
				s.TrustedMediaKeys = clientsettings.SetMediaPin(s.TrustedMediaKeys, server, "AA:"+strconv.Itoa(i))
				s.RecentServers = clientsettings.VisitServer(s.RecentServers, server, "1.0.0", 0, time.Now())
			})
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			if err := store.Flush(); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	wg.Wait()
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	saved, err := clientsettings.NewStore(dir + "/settings.json").Load()
	if err != nil || len(saved.TrustedMediaKeys) != 50 {
		t.Fatalf("saved %d pins, %v", len(saved.TrustedMediaKeys), err)
	}
}

// Load reports a missing file until the first save, then the data.
func TestLoadReportsMissingFileUntilSaved(t *testing.T) {
	store := Open(t.TempDir(), clientcore.New(clientcore.Options{}), t.Logf)
	if _, err := store.Load(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("load before save = %v", err)
	}
	if err := store.UpdateNow(func(s *clientsettings.Settings) { s.Theme = "light" }); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load()
	if err != nil || loaded.Theme != "light" {
		t.Fatalf("load after save = %+v, %v", loaded, err)
	}
	loaded.Hotkeys = map[string]string{"mute": "M"}
	if again, _ := store.Load(); again.Hotkeys != nil {
		t.Fatal("Load shared its data with the caller")
	}
}

// A build without LocalVQE must not erase choices that need it.
func TestSaveAudioKeepsUnavailableLocalVQEChoices(t *testing.T) {
	dir := t.TempDir()
	saved := defaults()
	saved.VADMode = "hybrid"
	saved.RNNoiseEnabled = false
	saved.NoiseSuppressor = audio.NoiseGTCRN
	saved.EchoCancellation = true
	if err := clientsettings.NewStore(filepath.Join(dir, "settings.json")).Save(saved); err != nil {
		t.Fatal(err)
	}
	core := clientcore.New(clientcore.Options{})
	store := Open(dir, core, t.Logf)
	want := audio.NoiseOff
	if rnnoise.Available {
		want = audio.NoiseRNNoise
	}
	if got := core.Snapshot().NoiseSuppressor; got != want {
		t.Fatalf("fallback = %q, want %q", got, want)
	}
	store.SaveAudio()
	if data := store.Read(); data.NoiseSuppressor != audio.NoiseGTCRN || !data.EchoCancellation {
		t.Fatalf("saved choice = %q, echo %t", data.NoiseSuppressor, data.EchoCancellation)
	}

	store.SaveNoiseSuppressor()
	if data := store.Read(); data.NoiseSuppressor != want {
		t.Fatalf("a new choice was not saved: %q", data.NoiseSuppressor)
	}
}
