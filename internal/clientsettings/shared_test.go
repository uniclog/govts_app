package clientsettings

import (
	"fmt"
	"testing"
	"time"
)

func TestVisitServerKeepsFavoritesAndThirtyRecent(t *testing.T) {
	start := time.UnixMilli(1_000_000)
	list := []RecentServer{{Address: "10.0.0.250:9000", Favorite: true, LastVisited: 1}}
	for i := range 40 {
		list = VisitServer(list, fmt.Sprintf("10.0.0.%d", i+1), "1.0", 9002, start.Add(time.Duration(i)*time.Second))
	}
	if len(list) != MaxRecentServers+1 || !list[0].Favorite {
		t.Fatalf("history has %d entries, first %+v", len(list), list[0])
	}
	if list[1].Address != "10.0.0.40:9000" || list[len(list)-1].Address != "10.0.0.11:9000" {
		t.Fatalf("order: second %s, last %s", list[1].Address, list[len(list)-1].Address)
	}
	// Another spelling of a known address updates the same entry.
	list = VisitServer(list, "10.0.0.20:9000", "2.0", 9003, start.Add(time.Hour))
	if len(list) != MaxRecentServers+1 || list[1].Address != "10.0.0.20:9000" || list[1].Version != "2.0" || list[1].HTTPSPort != 9003 {
		t.Fatalf("revisit: %+v", list[1])
	}
}

func TestParticipantVolumesByServerAndAccount(t *testing.T) {
	saved := SetParticipantVolume(nil, "10.0.0.1", 7, 9, 0.5, false)
	saved = SetParticipantVolume(saved, "10.0.0.1:9000", 7, 10, 2, false)
	saved = SetParticipantVolume(saved, "10.0.0.2", 7, 9, 3, false)
	saved = SetParticipantVolume(saved, "10.0.0.1", 0, 9, 3, false)
	got := ServerVolumes(saved, "10.0.0.1:9000")
	if len(got) != 1 || got[7][9] != 0.5 || got[7][10] != 2 {
		t.Fatalf("volumes = %v", got)
	}
	saved = SetParticipantVolume(saved, "10.0.0.1", 7, 9, 1, true)
	saved = SetParticipantVolume(saved, "10.0.0.1", 7, 10, 1, true)
	if _, ok := saved["10.0.0.1:9000|7"]; ok || len(saved) != 1 {
		t.Fatalf("default volumes stored: %v", saved)
	}
}

func TestMediaPinMergesSpellings(t *testing.T) {
	pins := map[string]string{"10.0.0.1": "aa", "10.0.0.1:9000": "aa", "10.0.0.2": "cc"}
	if got := MediaPin(pins, "10.0.0.1:9000"); got != "aa" {
		t.Fatalf("pin = %q", got)
	}
	pins["10.0.0.1"] = "bb"
	if got := MediaPin(pins, "10.0.0.1"); got != "aa\nbb" {
		t.Fatalf("conflicting pins = %q", got)
	}
	pins = SetMediaPin(pins, "10.0.0.1", "dd")
	if len(pins) != 2 || pins["10.0.0.1:9000"] != "dd" || MediaPin(pins, "10.0.0.1") != "dd" {
		t.Fatalf("pins after set = %v", pins)
	}
}
