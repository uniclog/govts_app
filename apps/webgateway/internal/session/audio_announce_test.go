package session

import (
	"context"
	"reflect"
	"testing"

	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk"
)

// announceTestSession opens a session on a client without sound whose
// settings live in dir.
func announceTestSession(t *testing.T, dir string) *Session {
	t.Helper()
	host, err := sdkhost.Open(sdkhost.Config{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	client := host.Client.(*sdk.Client)
	t.Cleanup(func() { _ = client.Close(context.Background()) })
	return &Session{Client: client, ctx: context.Background()}
}

func TestAnnouncementSettingsDefaultsAndPersist(t *testing.T) {
	dir := t.TempDir()
	first := announceTestSession(t, dir)
	got := first.AudioSettings()
	if !got.AnnounceJoin || !got.AnnounceLeave || !got.AnnounceAway || !got.AnnounceReturned {
		t.Fatalf("defaults = %+v", got)
	}
	if !got.CueJoin || !got.CueLeave || got.AnnounceVoice != "female" || got.AnnounceLanguage != "ru" {
		t.Fatalf("defaults = %+v", got)
	}
	off := false
	changes := []AudioChange{
		{Name: "announceAway", Enabled: &off},
		{Name: "announceReturned", Enabled: &off},
		{Name: "announceVoice", Choice: "male"},
		{Name: "announceLanguage", Choice: "ky"},
		{Name: "cueLeave", Enabled: &off},
	}
	for _, change := range changes {
		if err := first.UpdateAudio(change); err != nil {
			t.Fatalf("%s: %v", change.Name, err)
		}
	}
	// Close writes the settings, as when the web session ends.
	if err := first.Client.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	got = announceTestSession(t, dir).AudioSettings()
	if got.AnnounceAway || got.AnnounceReturned || !got.AnnounceJoin ||
		got.AnnounceVoice != "male" || got.AnnounceLanguage != "ky" || got.CueLeave || !got.CueJoin {
		t.Fatalf("restored = %+v", got)
	}
}

func TestAnnouncementSettingsRejectInvalidValues(t *testing.T) {
	s := announceTestSession(t, t.TempDir())
	before := s.AudioSettings()
	for _, change := range []AudioChange{
		{Name: "announceVolume", Number: new(float32)},
		{Name: "announceVoice", Choice: "robot"},
		{Name: "announceLanguage", Choice: "de"},
	} {
		if err := s.UpdateAudio(change); err == nil {
			t.Fatalf("%s accepted an invalid value", change.Name)
		}
	}
	if got := s.AudioSettings(); !reflect.DeepEqual(got, before) {
		t.Fatalf("invalid change altered settings: %+v, was %+v", got, before)
	}
}
