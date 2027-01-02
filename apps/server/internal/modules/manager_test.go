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
		if _, err := preparePackage(context.Background(), api.Request{Action: "install", URL: address}); err == nil {
			t.Fatalf("accepted %s", address)
		}
	}
}
func TestManifestControls(t *testing.T) {
	manifest := `{
		"apiVersion":2, "id":"controls", "name":"Controls", "version":"1.0.0",
		"runtime":"wasi-command-v1", "entrypoint":"module.wasm", "events":["participant.joined"],
		"fields":[
			{"key":"notify","label":"Notify","kind":"checkbox"},
			{"key":"mode","label":"Mode","kind":"select","required":true,"default":"short",
			 "options":[{"value":"short","label":"Short"},{"value":"full","label":"Full"}]},
			{"key":"scale","label":"Scale","kind":"number","min":0.1,"max":1,"step":0.2,"default":"0.3"}
		]
	}`
	archive := packageBytes(t, map[string][]byte{
		"manifest.json": []byte(manifest), "module.wasm": {0, 97, 115, 109, 1, 0, 0, 0},
	})
	b, err := readPackage(archive)
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := settingsFor(b.Manifest, api.Settings{}, api.Settings{})
	if err != nil || defaults.Values["notify"] != "false" || defaults.Values["mode"] != "short" || defaults.Values["scale"] != "0.3" {
		t.Fatalf("defaults: %+v, %v", defaults, err)
	}
	m := &Manager{store: &memoryStore{}, state: state{Modules: []installed{{Manifest: b.Manifest, Settings: defaults}}}}
	save := func(values map[string]string) error {
		request := api.Request{Action: "save", ID: b.Manifest.ID, Settings: &api.Settings{Values: values}}
		return m.Apply(context.Background(), "owner", request)
	}
	if err := save(map[string]string{"notify": "true", "mode": "full", "scale": "0.7"}); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []map[string]string{
		{"notify": "yes"}, {"notify": ""}, {"mode": "unknown"}, {"scale": "0.4"},
		{"scale": "1.1"}, {"scale": "-0.1"}, {"scale": "NaN"}, {"scale": "1e999"},
	} {
		if err := save(invalid); err == nil {
			t.Errorf("accepted %v", invalid)
		}
	}
	if view := m.View().Modules[0]; view.Values["notify"] != "true" || view.Values["mode"] != "full" || view.Values["scale"] != "0.7" {
		t.Fatalf("invalid save changed settings: %+v", view.Values)
	}
	if _, err := settingsFor(b.Manifest, api.Settings{Enabled: true, Values: map[string]string{"mode": ""}}, defaults); err == nil {
		t.Fatal("enabled without a required selection")
	}
}

func TestInvalidManifestControls(t *testing.T) {
	zero, one := 0.0, 1.0
	options := []api.FieldOption{{Value: "a", Label: "A"}}
	for _, field := range []api.Field{
		{Kind: "checkbox", Default: "1"},
		{Kind: "select"},
		{Kind: "select", Options: append(options, options[0])},
		{Kind: "select", Options: options, Default: "b"},
		{Kind: "number", Min: &one, Max: &zero},
		{Kind: "number", Step: &zero},
		{Kind: "number", Min: &zero, Default: "-1"},
		{Kind: "text", Options: options},
		{Kind: "checkbox", Max: &one},
	} {
		field.Key, field.Label = "control", "Control"
		if validField(field) {
			t.Errorf("accepted %+v", field)
		}
	}
}

func TestQueueSingleAttemptRestartRedactionAndCooldown(t *testing.T) {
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
	if v := m.View().Modules[0]; calls != 1 || v.Pending != 0 || v.LastError != "telegram_rate_limited" {
		t.Fatal("failed delivery was not final")
	}
	m.enqueue(ctx, join(43))
	m.deliver(ctx, now.Add(2*time.Second))
	if calls != 2 || m.View().Modules[0].Pending != 0 {
		t.Fatal("rate limit delayed a different event")
	}
	restored := newManager(t, store, m.directory)
	if restored.View().Modules[0].Pending != 0 {
		t.Fatal("restart restored an attempted event")
	}
}
func TestUpdatePreservesSettingsAndFailedUpdateRetainsActiveVersion(t *testing.T) {
	ctx := context.Background()
	m, store := configured(t)
	old := m.state.Modules[0]
	manifest, code := fixture.Files(t)
	var metadata api.Manifest
	_ = json.Unmarshal(manifest, &metadata)
	metadata.Version = "2.0.2"
	metadata.Fields = append(metadata.Fields, api.Field{Key: "notify", Label: "Notify", Kind: "checkbox"})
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
	if current.Settings.Values["notify"] != "false" {
		t.Fatal("new checkbox did not get its default on update")
	}
	if current.Manifest.Version != "2.0.2" || current.CodeHash == old.CodeHash || !current.Settings.Enabled || current.Settings.Values["token"] != old.Settings.Values["token"] {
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
	metadata.Version = "2.0.3"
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
func TestCooldownPerStreamAndChannel(t *testing.T) {
	m := &Manager{store: &memoryStore{}}
	m.state.Modules = []installed{{
		Manifest: api.Manifest{ID: "test", Events: []subscribe.Kind{
			subscribe.ScreenStreamStarted, subscribe.ScreenStreamStopped,
			subscribe.ChannelUpdated, subscribe.ChannelDeleted,
		}},
		Settings: api.Settings{Enabled: true, CooldownSeconds: 60},
	}}
	for _, id := range []uint64{1, 2} {
		for _, event := range []subscribe.Event{
			{Kind: subscribe.ScreenStreamStarted, ScreenStream: subscribe.ScreenStream{ID: id, OwnerSessionID: id}},
			{Kind: subscribe.ScreenStreamStopped, ScreenStream: subscribe.ScreenStream{ID: id}},
			{Kind: subscribe.ChannelUpdated, Channel: subscribe.Channel{ID: id}},
			{Kind: subscribe.ChannelDeleted, ChannelID: id},
		} {
			m.enqueue(context.Background(), event)
			m.enqueue(context.Background(), event)
		}
	}
	if got := m.View().Modules[0].Pending; got != 8 {
		t.Fatalf("queued %d events, want 8", got)
	}
}

func TestUpdateNeverPublishesSavedSecret(t *testing.T) {
	m, _ := configured(t)
	old := m.state.Modules[0]
	manifest, code := fixture.Files(t)
	var updated api.Manifest
	if err := json.Unmarshal(manifest, &updated); err != nil {
		t.Fatal(err)
	}
	updated.Version = "2.0.2"
	updated.Events = []subscribe.Kind{subscribe.ParticipantLeft}
	for i, field := range updated.Fields {
		if field.Key == "token" {
			updated.Fields[i].Kind = "text"
		}
	}
	manifest, _ = json.Marshal(updated)
	archive := packageBytes(t, map[string][]byte{"manifest.json": manifest, "module.wasm": code})
	if err := m.Apply(context.Background(), "owner", api.Request{Action: "update", ID: old.Manifest.ID, Package: archive}); err != nil {
		t.Fatal(err)
	}
	if item := m.View().Modules[0]; item.Enabled || item.Values["token"] != "" {
		t.Fatal("update exposed a saved secret or enabled changed permissions")
	}
}
