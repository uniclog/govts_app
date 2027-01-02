package modules

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/apps/server/internal/eventbus"
	fixture "uniclog.io/sonoryx/apps/server/testsupport/modules"
	api "uniclog.io/sonoryx/sdk/modules"
	"uniclog.io/sonoryx/sdk/subscribe"
)

type memoryStore struct {
	mu     sync.Mutex
	data   string
	fail   bool
	audits []string
}

func (s *memoryStore) ModulesState(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data, nil
}
func (s *memoryStore) SaveModulesState(_ context.Context, actor, action, detail, data string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("disk full")
	}
	s.data = data
	if actor != "" {
		s.audits = append(s.audits, action+":"+detail)
	}
	return nil
}
func packageBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range files {
		entry, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func telegramPackage(t *testing.T) []byte { return fixture.Package(t) }
func newManager(t *testing.T, s *memoryStore, path string) *Manager {
	t.Helper()
	m, err := New(context.Background(), s, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}
func configured(t *testing.T) (*Manager, *memoryStore) {
	t.Helper()
	s := &memoryStore{}
	m := newManager(t, s, t.TempDir())
	ctx := context.Background()
	if err := m.Apply(ctx, "owner", api.Request{Action: "install", Package: telegramPackage(t)}); err != nil {
		t.Fatal(err)
	}
	c := api.Settings{Enabled: true, Values: map[string]string{"token": "123456:" + strings.Repeat("a", 30), "chatId": "-10012345", "template": "{user} joined {server} at {time}"}, CooldownSeconds: 60}
	if err := m.Apply(ctx, "owner", api.Request{Action: "save", ID: "telegram-notifications", Settings: &c}); err != nil {
		t.Fatal(err)
	}
	m.http = func(context.Context, api.Manifest, *api.HTTPRequest) api.HTTPResponse {
		return api.HTTPResponse{Status: 200, Body: `{"ok":true}`}
	}
	return m, s
}
func join(id int64) subscribe.Event {
	return subscribe.Event{Kind: subscribe.ParticipantJoined, ServerName: "Server", At: time.Now(), Participant: subscribe.Participant{UserID: id, DisplayName: "<Alice>", SessionID: 12}}
}
func TestPackageValidation(t *testing.T) {
	good := telegramPackage(t)
	if _, err := readPackage(good); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{nil, []byte("not zip"), make([]byte, api.MaxPackageBytes+1), packageBytes(t, map[string][]byte{"../manifest.json": []byte("{}"), "module.wasm": {0}}), packageBytes(t, map[string][]byte{"manifest.json": []byte("{}"), "module.exe": {1}}), packageBytes(t, map[string][]byte{"manifest.json": []byte(`{"apiVersion":1}`), "module.wasm": {0}})} {
		if _, err := readPackage(data); err == nil {
			t.Fatal("accepted invalid package")
		}
	}
	for _, address := range []string{"http://github.com/o/r", "https://localhost/a.zip", "https://github.com.evil.example/a.zip", "https://github.com/o/r/archive/main.zip", "https://user@github.com/o/r", "https://github.com:443/o/r"} {
		if _, err := Prepare(context.Background(), api.Request{Action: "install", URL: address}); err == nil {
			t.Fatalf("accepted %s", address)
		}
	}
}
func TestQueueRetryRestartRedactionAndCooldown(t *testing.T) {
	ctx := context.Background()
	m, store := configured(t)
	m.enqueue(ctx, join(42))
	m.enqueue(ctx, join(42))
	if m.View().Modules[0].Pending != 1 {
		t.Fatal("duplicate not suppressed")
	}
	encoded, _ := json.Marshal(m.View())
	if strings.Contains(string(encoded), strings.Repeat("a", 30)) {
		t.Fatal("token leaked")
	}
	m = newManager(t, store, m.directory)
	calls := 0
	m.http = func(_ context.Context, _ api.Manifest, request *api.HTTPRequest) api.HTTPResponse {
		calls++
		var body map[string]string
		_ = json.Unmarshal([]byte(request.Body), &body)
		if body["chat_id"] != "-10012345" || !strings.Contains(body["text"], "<Alice> joined Server") {
			t.Fatal("module did not format event")
		}
		if calls == 1 {
			return api.HTTPResponse{Status: 429, Body: `{"ok":false,"error_code":429,"parameters":{"retry_after":20}}`}
		}
		return api.HTTPResponse{Status: 200, Body: `{"ok":true}`}
	}
	now := time.Now()
	m.deliver(ctx, now)
	m.deliver(ctx, now.Add(time.Second))
	if calls != 1 || m.View().Modules[0].Pending != 1 {
		t.Fatal("retry delay ignored")
	}
	m.deliver(ctx, now.Add(30*time.Second))
	if calls != 2 || m.View().Modules[0].Pending != 0 {
		t.Fatal("delivery did not complete")
	}
}
func TestUpdatePreservesSettingsAndFailedUpdateRetainsActiveVersion(t *testing.T) {
	ctx := context.Background()
	m, store := configured(t)
	old := m.state.Modules[0]
	manifest, code := fixture.Files(t)
	var metadata api.Manifest
	_ = json.Unmarshal(manifest, &metadata)
	metadata.Version = "2.0.1"
	manifest, _ = json.Marshal(metadata)
	// This unrelated implementation changes delivery behavior while the host
	// executable and configuration stay unchanged.
	code = fixture.Compile(t, `package main
import ("encoding/json";"os")
func main(){
 var input struct{Action string};_ = json.NewDecoder(os.Stdin).Decode(&input)
 output:=map[string]any{"apiVersion":2,"ok":true}
 if input.Action=="deliver"||input.Action=="test"{output["request"]=map[string]string{"method":"POST","url":"https://api.telegram.org/updated","body":"updated behavior"}}
 _ = json.NewEncoder(os.Stdout).Encode(output)
}`)
	updated := packageBytes(t, map[string][]byte{"manifest.json": manifest, "module.wasm": code})
	if err := m.Apply(ctx, "owner", api.Request{Action: "update", ID: old.Manifest.ID, Package: updated}); err != nil {
		t.Fatal(err)
	}
	current := m.state.Modules[0]
	if current.Manifest.Version != "2.0.1" || current.CodeHash == old.CodeHash || !current.Settings.Enabled || current.Settings.Values["token"] != old.Settings.Values["token"] {
		t.Fatal("update lost settings or did not replace code")
	}
	updatedCalls := 0
	m.http = func(_ context.Context, _ api.Manifest, request *api.HTTPRequest) api.HTTPResponse {
		updatedCalls++
		if request.Body != "updated behavior" {
			t.Fatal("old code still executing")
		}
		return api.HTTPResponse{Status: 200, Body: `{}`}
	}
	m.enqueue(ctx, join(1))
	m.deliver(ctx, time.Now())
	if m.View().Modules[0].Pending != 0 || updatedCalls != 1 {
		t.Fatal("updated WASM did not run")
	}
	metadata.Version = "2.0.2"
	manifest, _ = json.Marshal(metadata)
	broken := packageBytes(t, map[string][]byte{"manifest.json": manifest, "module.wasm": {0, 97, 115, 109, 1, 0, 0, 0}})
	if err := m.Apply(ctx, "owner", api.Request{Action: "update", ID: old.Manifest.ID, Package: broken}); err == nil {
		t.Fatal("accepted nonfunctional module")
	}
	if m.state.Modules[0].Digest != current.Digest {
		t.Fatal("failed update replaced active version")
	}
	store.fail = true
	failedData := packageBytes(t, map[string][]byte{"manifest.json": manifest, "module.wasm": code})
	if err := m.Apply(ctx, "owner", api.Request{Action: "update", ID: old.Manifest.ID, Package: failedData}); err == nil {
		t.Fatal("failed update commit accepted")
	}
	if m.state.Modules[0].Digest != current.Digest {
		t.Fatal("failed database commit replaced active version")
	}
	if err := m.Apply(ctx, "owner", api.Request{Action: "remove", ID: old.Manifest.ID}); err == nil {
		t.Fatal("storage failure ignored")
	}
	if _, err := m.code(current); err != nil {
		t.Fatal("failed commit removed active code")
	}
	store.fail = false
	if err := m.Apply(ctx, "owner", api.Request{Action: "remove", ID: old.Manifest.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.directory, artifact(current))); !os.IsNotExist(err) {
		t.Fatal("artifact retained after removal")
	}
}
func TestSettingsQueueAndBus(t *testing.T) {
	m, _ := configured(t)
	ctx := context.Background()
	var bus eventbus.Bus
	defer bus.Close()
	stop, err := m.Start(ctx, &bus)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	bus.Publish(join(42))
	deadline := time.Now().Add(time.Second)
	for m.View().Modules[0].Pending != 1 {
		if time.Now().After(deadline) {
			t.Fatal("join not queued")
		}
		time.Sleep(time.Millisecond)
	}
	c := m.state.Modules[0].Settings
	c.Values = map[string]string{"token": "", "chatId": "-10012345", "template": "text"}
	if err = m.Apply(ctx, "owner", api.Request{Action: "save", ID: "telegram-notifications", Settings: &c}); err != nil {
		t.Fatal(err)
	}
	if m.View().Modules[0].Pending != 0 || !m.View().Modules[0].Secrets["token"] {
		t.Fatal("save cleared secret or retained stale deliveries")
	}
}
func TestLegacyStateRequiresExecutableUpgrade(t *testing.T) {
	s := &memoryStore{data: `{"modules":[{"manifest":{"apiVersion":1,"id":"telegram-notifications","name":"Telegram","version":"1.0.0"},"settings":{"enabled":true,"token":"private-token","chatId":"@channel","template":"{user}"}}]}`}
	m := newManager(t, s, t.TempDir())
	v := m.View().Modules[0]
	encoded, _ := json.Marshal(v)
	if v.Enabled || v.LastError != "module_package_upgrade_required" || strings.Contains(string(encoded), "private-token") {
		t.Fatal("legacy adapter enabled or secret exposed")
	}
}
