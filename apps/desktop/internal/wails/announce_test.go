package wailsui

import (
	"os"
	"path/filepath"
	"testing"

	"uniclog.io/sonoryx/sdk/sound"
)

func TestDesktopUsesShortSoundsForExistingProfiles(t *testing.T) {
	s := friendsService(t)
	if err := s.SetAnnouncements(AnnouncementsDTO{Join: true, Leave: true, Away: true, Returned: true, Voice: "male", Language: "ky"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSoundCue("user-leave", false); err != nil {
		t.Fatal(err)
	}
	ConfigureAudio(s, nil)
	if got := s.sdk.Sound().Announcements(); got != (sound.Announcements{Voice: "male", Language: "ky"}) {
		t.Fatalf("spoken announcements: %+v", got)
	}
	if s.Snapshot().SoundCues["user-leave"] {
		t.Fatal("migration enabled a muted event")
	}
}

func TestAnnouncementsPersistAndFollowInterfaceLanguage(t *testing.T) {
	dir := t.TempDir()
	first := newHostedService(t, dir)
	if got := first.Snapshot().Announcements; !got.Join || !got.Leave || !got.Away || !got.Returned || got.Language != "" {
		t.Fatalf("defaults = %+v", got)
	}
	if err := first.SetAnnouncements(AnnouncementsDTO{Join: true, Leave: false, Away: true, Returned: false, Voice: "male"}); err != nil {
		t.Fatal(err)
	}
	if err := first.SetLocale("en"); err != nil {
		t.Fatal(err)
	}
	if got := first.sdk.Sound().SpokenLanguage(); got != "en" {
		t.Fatalf("automatic language did not follow the interface: %q", got)
	}
	closeHostedService(t, first)

	second := newHostedService(t, dir)
	want := sound.Announcements{Join: true, Away: true, Voice: "male"}
	if got := second.sdk.Sound().Announcements(); got != want || second.sdk.Sound().SpokenLanguage() != "en" {
		t.Fatalf("restored = %+v, want %+v", got, want)
	}
	if got := second.Snapshot().Announcements; got.Language != "" || got.Leave || got.Returned {
		t.Fatalf("restored view = %+v", got)
	}

	if err := second.SetAnnouncements(AnnouncementsDTO{Join: true, Voice: "male", Language: "ky"}); err != nil {
		t.Fatal(err)
	}
	if err := second.SetLocale("ru"); err != nil {
		t.Fatal(err)
	}
	if got := second.sdk.Sound().SpokenLanguage(); got != "ky" {
		t.Fatalf("an explicit language changed with the interface: %q", got)
	}
}

func TestSavedAnnouncementsRepairUnknownValues(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"version":1,"vadMode":"hybrid","vadSensitivity":0.5,"announcements":{"join":false,"leave":true,"volume":2,"voice":"robot","language":"de"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := newHostedService(t, dir)
	want := sound.Announcements{Leave: true, Voice: "female"}
	if got := s.sdk.Sound().Announcements(); got.Join != want.Join || got.Leave != want.Leave || got.Voice != want.Voice || s.sdk.Sound().SpokenLanguage() != "ru" {
		t.Fatalf("restored = %+v, want %+v", got, want)
	}
}

func TestSetAnnouncementsRejectsUnknownLanguage(t *testing.T) {
	s := newHostedService(t, t.TempDir())
	if err := s.SetAnnouncements(AnnouncementsDTO{Voice: "female", Language: "de"}); err == nil {
		t.Fatal("unknown language accepted")
	}
}
