package tests

import (
	"bytes"
	"strings"
	"testing"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
)

// TestFilesAndReactions sends the longest message with all its files and
// reacts to it from both sides.
func TestFilesAndReactions(t *testing.T) {
	home := newServer(t, 1, white())
	a, b := newPerson(t, 11, home), newPerson(t, 12, home)
	must(t, a.AddContact(b.id, ""))
	must(t, b.AddContact(a.id, ""))
	waitFor(t, usual, "both are online", func() bool { return a.Online() && b.Online() })
	file := network.File{Server: home.relay.ID, Addr: strings.Repeat("a", 120) + ":9003", Pin: strings.Repeat("f", 64), ID: 1 << 60, SHA256: strings.Repeat("0a", 32), Key: bytes.Repeat([]byte{255}, 32), Name: strings.Repeat(`"`, 128), Size: 1 << 40}
	files := []network.File{file, file, file, file}
	sent, err := a.Client.Send(b.id, strings.Repeat("\n", 999)+"x", files...)
	must(t, err)
	last := func(p *person, peer network.ID) client.Note {
		notes, err := p.History(peer, 0, 10)
		must(t, err)
		if len(notes) != 1 {
			return client.Note{}
		}
		return notes[0]
	}
	waitFor(t, usual, "the message comes", func() bool { return last(b, a.id).ID == sent.ID })
	got := last(b, a.id)
	if len(got.Files) != 4 || !bytes.Equal(got.Files[3].Key, file.Key) || strings.Contains(got.Files[0].Name, `"`) {
		t.Fatalf("files %+v", got.Files)
	}
	_, err = b.React(got.Number, "🔥", true)
	must(t, err)
	_, err = a.React(sent.Number, "👍", true)
	must(t, err)
	has := func(p *person, peer network.ID, want ...client.Reaction) func() bool {
		return func() bool {
			r := last(p, peer).Reactions
			if len(r) != len(want) {
				return false
			}
			for i := range r {
				if r[i] != want[i] {
					return false
				}
			}
			return true
		}
	}
	waitFor(t, usual, "a sees both", has(a, b.id, client.Reaction{Emoji: "👍", Mine: true}, client.Reaction{Emoji: "🔥", Theirs: true}))
	waitFor(t, usual, "b sees both", has(b, a.id, client.Reaction{Emoji: "👍", Theirs: true}, client.Reaction{Emoji: "🔥", Mine: true}))
	_, err = b.React(got.Number, "🔥", false)
	must(t, err)
	waitFor(t, usual, "it is taken back", has(a, b.id, client.Reaction{Emoji: "👍", Mine: true}))
}
