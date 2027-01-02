package wailsui

import (
	"path/filepath"
	"testing"

	"uniclog.io/sonoryx/internal/clientsettings"
)

func TestDNSHistoryCanBeReadAndEditedOffline(t *testing.T) {
	dir := t.TempDir()
	store := clientsettings.NewStore(filepath.Join(dir, "settings.json"))
	if err := store.Save(clientsettings.Settings{RecentServers: []clientsettings.RecentServer{{Address: "voice.example.invalid:9000"}}}); err != nil {
		t.Fatal(err)
	}
	s := newHostedService(t, dir)
	if err := s.SetServerAlias("VOICE.example.invalid", "Home"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetServerFavorite("voice.example.invalid", true); err != nil {
		t.Fatal(err)
	}
	history := s.RecentServers()
	if len(history) != 1 || history[0].Address != "voice.example.invalid:9000" || history[0].Alias != "Home" || !history[0].Favorite || history[0].Status.Status != "unknown" {
		t.Fatalf("history = %+v", history)
	}
	if err := s.DeleteRecentServer("voice.example.invalid"); err != nil {
		t.Fatal(err)
	}
	if history := s.RecentServers(); len(history) != 0 {
		t.Fatalf("deleted history = %+v", history)
	}
}
