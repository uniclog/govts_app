package friends

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T, config Config) *Client {
	t.Helper()
	c, err := Open(config)
	must(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

const password = "a long password"

// userWithFriend returns a directory of a user with one contact, a copy of it
// and the two contacts.
func userWithFriend(t *testing.T) (dir string, copied []byte, me, friend string) {
	t.Helper()
	dir = t.TempDir()
	friend = open(t, Config{DataDir: t.TempDir()}).Contact()
	c := open(t, Config{DataDir: dir})
	must(t, c.SetName("Ann"))
	must(t, c.AddContact(friend, "Bob"))
	_, err := c.Send(friend, "hello")
	must(t, err)
	copied, err = c.Backup(password)
	must(t, err)
	me = c.Contact()
	must(t, c.Close())
	return dir, copied, me, friend
}

func TestDataSurvivesRestart(t *testing.T) {
	dir, _, me, friend := userWithFriend(t)
	c := open(t, Config{DataDir: dir})
	if name, _ := c.Name(); c.Contact() != me || name != "Ann" {
		t.Errorf("contact %s, name %q", c.Contact(), name)
	}
	people, err := c.Contacts()
	must(t, err)
	if len(people) != 1 || people[0].Contact != friend || people[0].Name != "Bob" || people[0].State != Friend || people[0].Last == nil {
		t.Fatalf("%+v", people)
	}
	history, err := c.History(friend, 0, 10)
	must(t, err)
	if len(history) != 1 || history[0].Text != "hello" || !history[0].Mine || history[0].Status != StatusWaiting || history[0].Type != TypeText {
		t.Errorf("%+v", history)
	}
}

func TestWrongInput(t *testing.T) {
	c := open(t, Config{DataDir: t.TempDir()})
	if err := c.AddContact(c.Contact(), ""); !errors.Is(err, ErrOwnContact) {
		t.Errorf("own contact: %v", err)
	}
	if CheckContact(c.Contact()) != nil || CheckContact(c.Contact()[:40]) == nil {
		t.Error("a contact is checked wrongly")
	}
	other := open(t, Config{DataDir: t.TempDir()}).Contact()
	if _, err := c.Send(other, "hi"); !errors.Is(err, ErrNoContact) {
		t.Errorf("a stranger: %v", err)
	}
	must(t, c.AddContact(other, ""))
	for _, text := range []string{"", " \n", strings.Repeat("a", MaxText+1), "a\x00b"} {
		if _, err := c.Send(other, text); err == nil {
			t.Errorf("the text %.10q was accepted", text)
		}
	}
	if err := c.AddServer("example.org:9002"); err == nil {
		t.Error("a server without a key was accepted")
	}
	if err := c.SetName(strings.Repeat("a", MaxName+1)); err == nil {
		t.Error("a long name was accepted")
	}
}

func TestRestoreOnANewDevice(t *testing.T) {
	_, copied, me, friend := userWithFriend(t)
	config := Config{DataDir: filepath.Join(t.TempDir(), "new")}
	if err := Restore(config, copied, "another password", false); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("a wrong password: %v", err)
	}
	if _, err := os.Stat(seedPath(config.DataDir)); err == nil {
		t.Fatal("a wrong password left a key")
	}
	must(t, Restore(config, copied, password, false))
	checkRestored(t, config, me, friend)
}

func checkRestored(t *testing.T, config Config, me, friend string) {
	t.Helper()
	c := open(t, config)
	people, err := c.Contacts()
	must(t, err)
	if name, _ := c.Name(); c.Contact() != me || name != "Ann" || len(people) != 1 || people[0].Contact != friend || people[0].Name != "Bob" {
		t.Errorf("contact %s, name %q, people %+v", c.Contact(), name, people)
	}
	must(t, c.Close())
}

func TestNewKeyArchivesPreviousIdentity(t *testing.T) {
	dir, _, oldContact, friend := userWithFriend(t)
	config := Config{DataDir: dir}
	queue := filepath.Join(dir, "friends-files")
	must(t, os.MkdirAll(queue, 0o700))
	must(t, os.WriteFile(filepath.Join(queue, "pending"), []byte("old transfer"), 0o600))
	must(t, NewKey(config))
	current := open(t, config)
	if current.Contact() == oldContact || len(current.State().Servers) != 0 {
		t.Fatal("new identity reused the previous registration")
	}
	people, err := current.Contacts()
	must(t, err)
	if len(people) != 0 {
		t.Fatal("new identity inherited a contact")
	}
	archives, err := filepath.Glob(filepath.Join(dir, "before-new-key-*"))
	must(t, err)
	if len(archives) != 1 {
		t.Fatalf("archives: %v", archives)
	}
	old := open(t, Config{DataDir: archives[0]})
	if old.Contact() != oldContact {
		t.Fatal("old key was lost")
	}
	history, err := old.History(friend, 0, 10)
	must(t, err)
	if len(history) != 1 || history[0].Text != "hello" {
		t.Fatal("old conversation was lost")
	}
	if _, err := os.Stat(filepath.Join(archives[0], "friends-files", "pending")); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreOverAnotherKey(t *testing.T) {
	_, copied, me, friend := userWithFriend(t)
	dir, _, _, _ := userWithFriend(t)
	config := Config{DataDir: dir}
	before, err := os.ReadFile(seedPath(dir))
	must(t, err)
	if err := Restore(config, copied, password, false); !errors.Is(err, ErrOtherIdentity) {
		t.Fatalf("another key was replaced: %v", err)
	}
	if after, _ := os.ReadFile(seedPath(dir)); !bytes.Equal(before, after) {
		t.Fatal("the key has changed")
	}
	must(t, Restore(config, copied, password, true))
	checkRestored(t, config, me, friend)
	for _, pattern := range []string{"client.seed.before-restore-*", "friends.db.before-restore-*"} {
		if found, _ := filepath.Glob(filepath.Join(dir, pattern)); len(found) != 1 {
			t.Errorf("%s: %q", pattern, found)
		}
	}
	// The same copy once more joins what is here.
	must(t, Restore(config, copied, password, false))
	checkRestored(t, config, me, friend)
}

// TestRestoreGoesOn covers a program that ended after the key was replaced and
// before the contacts were.
func TestRestoreGoesOn(t *testing.T) {
	source, copied, me, friend := userWithFriend(t)
	dir, _, _, _ := userWithFriend(t)
	seed, err := os.ReadFile(seedPath(source))
	must(t, err)
	must(t, os.WriteFile(seedPath(dir), seed, 0o600))
	config := Config{DataDir: dir}
	if _, err := Open(config); !errors.Is(err, ErrOtherIdentity) {
		t.Fatalf("contacts of another key were opened: %v", err)
	}
	must(t, Restore(config, copied, password, false))
	checkRestored(t, config, me, friend)
}

type memoryStore struct {
	mu   sync.Mutex
	seed []byte
}

func (m *memoryStore) LoadSeed() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seed, nil
}

func (m *memoryStore) SaveSeed(seed []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seed = bytes.Clone(seed)
	return nil
}

func TestKeyOutsideTheDirectory(t *testing.T) {
	_, copied, me, friend := userWithFriend(t)
	config := Config{DataDir: t.TempDir(), Identity: &memoryStore{}}
	must(t, Restore(config, copied, password, false))
	checkRestored(t, config, me, friend)
	if _, err := os.Stat(seedPath(config.DataDir)); err == nil {
		t.Error("the key is in a file as well")
	}
}

// TestSeedFileIsTheCommonOne: the client core reads the same file.
func TestSeedFileIsTheCommonOne(t *testing.T) {
	dir, _, _, _ := userWithFriend(t)
	seed, err := seedFile(seedPath(dir)).LoadSeed()
	must(t, err)
	must(t, seedFile(seedPath(dir)).SaveSeed(seed))
	data, err := os.ReadFile(seedPath(dir))
	must(t, err)
	if string(data) != base64.StdEncoding.EncodeToString(seed)+"\n" {
		t.Errorf("%q", data)
	}
}
