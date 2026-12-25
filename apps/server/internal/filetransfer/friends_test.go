package filetransfer

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/apps/server/internal/voice"
	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/sdk/network/friends"
)

// TestGuestGetsOnlyTheFileOfTheMessage checks what a person without an
// account can do.
func TestGuestGetsOnlyTheFileOfTheMessage(t *testing.T) {
	f := fileFixture(t)
	add := func(name string, target int64) (id, hash string) {
		sum := sha256.Sum256([]byte(name))
		hash = hex.EncodeToString(sum[:])
		upload, err := f.store.CreateFileUpload(t.Context(), fileUpload(name, hash, f.users[0].ID, target), 1<<20, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.store.CheckpointFile(t.Context(), upload.ID, 0, upload.Size); err != nil {
			t.Fatal(err)
		}
		if upload, err = f.store.CompleteFile(t.Context(), upload.ID); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(upload.AttachmentID), hash
	}
	shared, sharedHash := add("for-friends", f.users[0].ID)
	direct, directHash := add("for-bob", f.users[1].ID)
	guest := func(method, path, hash, body string) int {
		return f.call(method, "/files/v1/"+path, 0, []byte(body), map[string]string{"X-Govts-Session": "0", "Authorization": "Bearer " + hash}).Code
	}
	if code := guest("POST", "metadata", sharedHash, `["`+shared+`"]`); code != 200 {
		t.Errorf("the file of the message: %d", code)
	}
	for name, code := range map[string]int{
		"another hash":      guest("POST", "metadata", directHash, `["`+shared+`"]`),
		"no hash":           guest("POST", "metadata", "", `["`+shared+`"]`),
		"a direct message":  guest("POST", "metadata", directHash, `["`+direct+`"]`),
		"its content":       guest("GET", "attachments/"+direct+"/content", directHash, ""),
		"two files at once": guest("POST", "metadata", sharedHash, `["`+shared+`","`+direct+`"]`),
		"an upload":         guest("POST", "uploads", sharedHash, `{}`),
		"administration":    guest("GET", "admin", sharedHash, ""),
	} {
		if code != 404 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if err := f.store.SetFileRights(t.Context(), "test", f.users[0].ID, true, false); err != nil {
		t.Fatal(err)
	}
	if code := guest("POST", "metadata", sharedHash, `["`+shared+`"]`); code != 403 {
		t.Errorf("the owner may not give files: %d", code)
	}
}

func fileUpload(name, hash string, user, target int64) persist.FileUpload {
	return persist.FileUpload{ID: hash[:32], RequestID: hash[:16], UserID: user, Kind: domain.ChatDirect, TargetID: target, Name: name, Size: int64(len(name)), SHA256: hash}
}

// networkHub knows the contacts of the accounts, as a server in the network.
type networkHub struct {
	*voice.Hub
	people map[network.ID]network.ID
}

func (h networkHub) PeopleRevision() uint64 { return uint64(len(h.people)) }

func (h networkHub) People() map[network.ID]network.ID { return h.people }

func TestPeopleAreKnownOnlyByTheirContacts(t *testing.T) {
	f := fileFixture(t)
	bob, err := f.store.Account(t.Context(), f.users[1].ID)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := network.DeriveChatKeys(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	hub := networkHub{f.hub, map[network.ID]network.ID{keys.ID(): bob.PublicKey, {1}: {99}}}
	if f.s, err = New(f.store, hub, voice.NewAdministration(f.store, f.hub), f.c); err != nil {
		t.Fatal(err)
	}
	response := f.call("GET", "/files/v1/people", 0, nil, nil)
	expectStatus(t, response, 200)
	var list struct {
		Salt   []byte            `json:"salt"`
		People map[string]string `json:"people"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if got := list.People[friends.PersonTag(list.Salt, network.FormatContact(keys.ID()))]; got != fmt.Sprint(bob.ID) || len(list.People) != 1 {
		t.Errorf("bob is %q in %v", got, list.People)
	}
	if id := keys.ID(); bytes.Contains(response.Body.Bytes(), []byte(hex.EncodeToString(id[:]))) {
		t.Error("the key is in the list")
	}
	if cached := f.call("GET", "/files/v1/people", 0, nil, nil); !bytes.Equal(cached.Body.Bytes(), response.Body.Bytes()) {
		t.Fatal("unchanged directory not reused")
	}
	delete(hub.people, keys.ID())
	updated := f.call("GET", "/files/v1/people", 0, nil, nil)
	list.People = nil
	if err := json.Unmarshal(updated.Body.Bytes(), &list); err != nil || len(list.People) != 0 {
		t.Fatalf("detached contact remains: %v %v", list.People, err)
	}
	if code := f.call("GET", "/files/v1/people", 0, nil, map[string]string{"X-Govts-Session": "0"}).Code; code != 404 {
		t.Errorf("a guest gets %d", code)
	}
}
