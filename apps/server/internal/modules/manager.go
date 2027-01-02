// Package modules installs and hosts independently versioned WASI modules.
package modules

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	api "uniclog.io/sonoryx/sdk/modules"
	"uniclog.io/sonoryx/sdk/subscribe"
)

type Store interface {
	ModulesState(context.Context) (string, error)
	SaveModulesState(context.Context, string, string, string, string) error
}
type installed struct {
	Manifest   api.Manifest `json:"manifest"`
	Digest     string       `json:"digest"`
	CodeHash   string       `json:"codeHash"`
	Settings   api.Settings `json:"settings"`
	LastError  string       `json:"lastError"`
	LastSentMS int64        `json:"lastSentMs"`
}
type job struct {
	ModuleID  string          `json:"moduleId"`
	Event     subscribe.Event `json:"event"`
	CreatedMS int64           `json:"createdMs"`
}
type state struct {
	Modules []installed      `json:"modules"`
	Jobs    []job            `json:"jobs"`
	Recent  map[string]int64 `json:"recent"`
}
type Manager struct {
	mu          sync.Mutex
	operations  sync.Mutex
	store       Store
	state       state
	sourceError string
	nextSend    time.Time
	directory   string
	engine      *engine
	http        func(context.Context, api.Manifest, *api.HTTPRequest) api.HTTPResponse
}

func New(ctx context.Context, store Store, directory ...string) (*Manager, error) {
	path := "./modules"
	if len(directory) > 0 {
		path = directory[0]
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(absolute, 0700); err != nil {
		return nil, err
	}
	m := &Manager{store: store, directory: absolute, engine: newEngine(), http: outbound}
	data, err := store.ModulesState(ctx)
	if err == nil {
		m.state, err = loadState(data)
	}
	if err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}
func (m *Manager) Close() { m.engine.close() }
func loadState(data string) (state, error) {
	var s state
	if data == "" {
		return s, nil
	}
	if json.Unmarshal([]byte(data), &s) != nil {
		return s, errors.New("invalid_modules_state")
	}
	for _, entry := range s.Modules {
		if validateManifest(entry.Manifest) != nil {
			return state{}, errors.New("invalid_modules_state")
		}
	}
	return s, nil
}
func (m *Manager) save(ctx context.Context, next state, actor, action, detail string) error {
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = m.store.SaveModulesState(ctx, actor, action, detail, string(b)); err != nil {
		return errors.New("modules_storage_failed")
	}
	m.state = next
	return nil
}
func (m *Manager) clone() state {
	// Manifests and settings are immutable after installation. Only the
	// collections and per-module delivery status change in a transaction.
	return state{
		Modules: slices.Clone(m.state.Modules),
		Jobs:    slices.Clone(m.state.Jobs),
		Recent:  maps.Clone(m.state.Recent),
	}
}
func (m *Manager) View() api.View {
	m.mu.Lock()
	defer m.mu.Unlock()
	view := api.View{Modules: []api.Module{}, Error: m.sourceError}
	for _, entry := range m.state.Modules {
		item := api.Module{Manifest: entry.Manifest, Enabled: entry.Settings.Enabled, Values: map[string]string{}, Secrets: map[string]bool{}, CooldownSeconds: entry.Settings.CooldownSeconds, LastError: entry.LastError, LastSentMS: entry.LastSentMS}
		for _, field := range entry.Manifest.Fields {
			value := entry.Settings.Values[field.Key]
			if field.Kind == "secret" {
				item.Secrets[field.Key] = value != ""
			} else {
				item.Values[field.Key] = value
			}
		}
		for _, j := range m.state.Jobs {
			if j.ModuleID == entry.Manifest.ID {
				item.Pending++
			}
		}
		view.Modules = append(view.Modules, item)
	}
	return view
}
func preparePackage(ctx context.Context, request api.Request) (bundle, error) {
	if (request.URL == "") == (len(request.Package) == 0) {
		return bundle{}, errors.New("choose_github_or_zip")
	}
	if request.URL != "" {
		data, err := downloadPackage(ctx, request.URL)
		if err != nil {
			return bundle{}, err
		}
		return readPackage(data)
	}
	return readPackage(request.Package)
}
func settingsFor(manifest api.Manifest, input api.Settings, previous api.Settings) (api.Settings, error) {
	if input.CooldownSeconds < 0 || input.CooldownSeconds > 3600 {
		return input, errors.New("invalid_module_settings")
	}
	values := map[string]string{}
	known := map[string]bool{}
	for _, field := range manifest.Fields {
		known[field.Key] = true
		value, ok := input.Values[field.Key]
		if !ok {
			value = field.Default
		}
		if field.Kind == "secret" && value == "" {
			value = previous.Values[field.Key]
		}
		if len(value) > 4096 || (input.Enabled && field.Required && strings.TrimSpace(value) == "") {
			return input, errors.New("invalid_module_settings")
		}
		values[field.Key] = value
	}
	for key := range input.Values {
		if !known[key] {
			return input, errors.New("invalid_module_settings")
		}
	}
	input.Values = values
	return input, nil
}
func (m *Manager) check(ctx context.Context, code []byte, settings api.Settings) error {
	result, err := m.engine.invoke(ctx, code, api.Invocation{Action: "validate", Settings: settings.Values})
	if err != nil {
		return err
	}
	if result.Request != nil {
		return errors.New("invalid_module_response")
	}
	if !result.OK {
		return moduleError(result)
	}
	return nil
}
func moduleError(result api.Result) error {
	if result.Error == "" {
		return errors.New("module_failed")
	}
	return errors.New(result.Error)
}
func (m *Manager) Apply(ctx context.Context, actor string, request api.Request, authorize ...func() (func(), error)) error {
	var b bundle
	if request.Action == "install" || request.Action == "update" {
		var err error
		b, err = preparePackage(ctx, request)
		if err != nil {
			return err
		}
		if request.Action == "install" {
			request.ID = b.Manifest.ID
		}
	}
	m.operations.Lock()
	defer m.operations.Unlock()
	m.mu.Lock()
	var old installed
	exists := false
	for _, entry := range m.state.Modules {
		if entry.Manifest.ID == request.ID {
			old = entry
			exists = true
		}
	}
	count := len(m.state.Modules)
	m.mu.Unlock()
	var candidate installed
	created := false
	switch request.Action {
	case "install", "update":
		if request.Action == "install" {
			if count >= 16 {
				return errors.New("modules_limit")
			}
			if exists {
				return errors.New("module_already_installed")
			}
		} else if !exists || request.ID != b.Manifest.ID {
			return errors.New("module_update_id_mismatch")
		}
		result, err := m.engine.invoke(ctx, b.Code, api.Invocation{Action: "probe"})
		if err != nil {
			return err
		}
		if !result.OK || result.Request != nil {
			return errors.New("invalid_module_response")
		}
		input := api.Settings{CooldownSeconds: 60, Values: map[string]string{}}
		if exists {
			input = old.Settings
			input.Values = map[string]string{}
			oldSecrets := map[string]bool{}
			for _, field := range old.Manifest.Fields {
				if field.Kind == "secret" {
					oldSecrets[field.Key] = true
				}
			}
			for _, f := range b.Manifest.Fields {
				if value, ok := old.Settings.Values[f.Key]; ok && !(oldSecrets[f.Key] && f.Kind != "secret") {
					input.Values[f.Key] = value
				} else {
					input.Values[f.Key] = f.Default
				}
			}
			// New permissions require an explicit enable after reviewing the manifest.
			a, _ := json.Marshal([]any{old.Manifest.Events, old.Manifest.Network})
			c, _ := json.Marshal([]any{b.Manifest.Events, b.Manifest.Network})
			if string(a) != string(c) {
				input.Enabled = false
			}
		}
		settings, err := settingsFor(b.Manifest, input, api.Settings{})
		if err != nil {
			return err
		}
		if settings.Enabled {
			if err = m.check(ctx, b.Code, settings); err != nil {
				return err
			}
		}
		candidate, created, err = m.stage(ctx, b)
		if err != nil {
			return errors.New("module_artifact_install_failed")
		}
		candidate.Settings = settings
		candidate.LastSentMS = old.LastSentMS
	case "save":
		if !exists {
			return errors.New("module_not_found")
		}
		if request.Settings == nil {
			return errors.New("module_settings_required")
		}
		settings, err := settingsFor(old.Manifest, *request.Settings, old.Settings)
		if err != nil {
			return err
		}
		if settings.Enabled {
			code, err := m.code(old)
			if err != nil {
				return err
			}
			if err = m.check(ctx, code, settings); err != nil {
				return err
			}
		}
		candidate = old
		candidate.Settings = settings
		candidate.LastError = ""
	case "remove":
		if !exists {
			return errors.New("module_not_found")
		}
	default:
		return errors.New("invalid_module_action")
	}
	committed := false
	defer func() {
		if created && !committed {
			m.removeArtifact(candidate)
		}
	}()
	if len(authorize) > 0 {
		release, err := authorize[0]()
		if err != nil {
			return err
		}
		defer release()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.clone()
	index := -1
	for i, entry := range next.Modules {
		if entry.Manifest.ID == request.ID {
			index = i
			break
		}
	}
	switch request.Action {
	case "install":
		next.Modules = append(next.Modules, candidate)
	case "update", "save":
		next.Modules[index] = candidate
	case "remove":
		next.Modules = append(next.Modules[:index], next.Modules[index+1:]...)
	}
	if request.Action != "install" {
		next.Jobs = withoutJobs(next.Jobs, request.ID)
	}
	for key := range next.Recent {
		if strings.HasPrefix(key, request.ID+":") {
			delete(next.Recent, key)
		}
	}
	if err := m.save(ctx, next, actor, "module-"+request.Action, request.ID); err != nil {
		return err
	}
	committed = true
	if request.Action == "remove" || (request.Action == "update" && old.Digest != candidate.Digest) {
		m.removeArtifact(old)
		m.engine.close()
		m.engine = newEngine()
	}
	return nil
}
func withoutJobs(jobs []job, id string) []job {
	out := jobs[:0]
	for _, j := range jobs {
		if j.ModuleID != id {
			out = append(out, j)
		}
	}
	return out
}
func (m *Manager) run(ctx context.Context, code []byte, entry installed, action string, event *subscribe.Event) error {
	input := api.Invocation{Action: action, Settings: entry.Settings.Values, Event: event}
	result, err := m.engine.invoke(ctx, code, input)
	if err != nil {
		return err
	}
	if !result.OK {
		return moduleError(result)
	}
	if result.Request == nil {
		return nil
	}
	response := m.http(ctx, entry.Manifest, result.Request)
	result, err = m.engine.invoke(ctx, code, api.Invocation{Action: "response", Settings: entry.Settings.Values, Response: &response})
	if err != nil {
		return err
	}
	if result.Request != nil {
		return errors.New("invalid_module_response")
	}
	if !result.OK {
		return moduleError(result)
	}
	return nil
}
func (m *Manager) Test(ctx context.Context, actor, id string, authorize ...func() (func(), error)) error {
	m.operations.Lock()
	defer m.operations.Unlock()
	if len(authorize) > 0 {
		release, err := authorize[0]()
		if err != nil {
			return err
		}
		release()
	}
	m.mu.Lock()
	var entry installed
	found := false
	for _, item := range m.state.Modules {
		if item.Manifest.ID == id {
			entry = item
			found = true
		}
	}
	m.mu.Unlock()
	if !found {
		return errors.New("module_not_found")
	}
	settings := entry.Settings
	settings.Enabled = true
	if _, err := settingsFor(entry.Manifest, settings, entry.Settings); err != nil {
		return err
	}
	code, err := m.code(entry)
	if err != nil {
		return err
	}
	if err = m.check(ctx, code, settings); err != nil {
		return err
	}
	if time.Now().Before(m.nextSend) {
		return errors.New("module_rate_limited")
	}
	m.nextSend = time.Now().Add(1100 * time.Millisecond)
	sendErr := m.run(ctx, code, entry, "test", nil)
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.clone()
	recordDelivery(&next, id, sendErr)
	if err = m.save(ctx, next, actor, "module-test", id); err != nil {
		return err
	}
	return sendErr
}
func (m *Manager) Start(ctx context.Context, source subscribe.Source) (func(), error) {
	m.operations.Lock()
	data, loadErr := m.store.ModulesState(ctx)
	var latest state
	if loadErr == nil {
		latest, loadErr = loadState(data)
	}
	if loadErr == nil {
		m.mu.Lock()
		m.state = latest
		m.mu.Unlock()
	}
	m.operations.Unlock()
	if loadErr != nil {
		return nil, errors.New("modules_storage_failed")
	}
	ctx, cancel := context.WithCancel(ctx)
	sub, err := source.Subscribe(ctx, subscribe.Options{Buffer: 4096})
	if err != nil {
		cancel()
		return nil, err
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		defer sub.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-sub.Events():
				if !ok {
					m.mu.Lock()
					m.sourceError = "module_event_subscription_ended"
					m.mu.Unlock()
					return
				}
				m.enqueue(ctx, event)
			}
		}
	})
	wg.Go(func() {
		ticker := time.NewTicker(1100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				m.deliver(ctx, now)
			}
		}
	})
	return func() { cancel(); wg.Wait() }, nil
}
func eventEntity(event subscribe.Event) string {
	switch event.Kind {
	case subscribe.ParticipantJoined:
		if event.Participant.UserID != 0 {
			return strconv.FormatInt(event.Participant.UserID, 10)
		}
		return strconv.FormatUint(event.Participant.SessionID, 10)
	case subscribe.ScreenStreamStarted, subscribe.ScreenStreamStopped:
		return strconv.FormatUint(event.ScreenStream.ID, 10)
	case subscribe.ChannelUpdated:
		return strconv.FormatUint(event.Channel.ID, 10)
	case subscribe.ChannelDeleted:
		return strconv.FormatUint(event.ChannelID, 10)
	default:
		return strconv.FormatUint(event.SessionID, 10)
	}
}

func (m *Manager) enqueue(ctx context.Context, event subscribe.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UnixMilli()
	var next state
	var entity string
	for i, entry := range m.state.Modules {
		if !entry.Settings.Enabled || !slices.Contains(entry.Manifest.Events, event.Kind) {
			continue
		}
		if entity == "" {
			entity = eventEntity(event)
		}
		key := entry.Manifest.ID + ":" + string(event.Kind) + ":" + entity
		if at, ok := m.state.Recent[key]; ok && now-at < int64(entry.Settings.CooldownSeconds)*1000 {
			continue
		}
		if next.Modules == nil {
			next = m.clone()
			if next.Recent == nil {
				next.Recent = map[string]int64{}
			}
			for key, at := range next.Recent {
				if now-at > 3600000 {
					delete(next.Recent, key)
				}
			}
		}
		_, known := next.Recent[key]
		if len(next.Jobs) >= 512 || (!known && len(next.Recent) >= 10000) {
			next.Modules[i].LastError = "module_queue_full"
			continue
		}
		next.Jobs = append(next.Jobs, job{ModuleID: entry.Manifest.ID, Event: event, CreatedMS: now})
		next.Recent[key] = now
	}
	if next.Modules != nil {
		if err := m.save(ctx, next, "", "", ""); err != nil {
			m.sourceError = err.Error()
		}
	}
}

func recordDelivery(next *state, id string, err error) {
	for i := range next.Modules {
		entry := &next.Modules[i]
		if entry.Manifest.ID != id {
			continue
		}
		if err != nil {
			entry.LastError = err.Error()
		} else {
			entry.LastError = ""
			entry.LastSentMS = time.Now().UnixMilli()
		}
		return
	}
}

func (m *Manager) deliver(ctx context.Context, now time.Time) {
	m.operations.Lock()
	defer m.operations.Unlock()
	if now.Before(m.nextSend) {
		return
	}
	m.mu.Lock()
	if len(m.state.Jobs) == 0 {
		m.mu.Unlock()
		return
	}
	selected := m.state.Jobs[0]
	var entry installed
	for _, item := range m.state.Modules {
		if item.Manifest.ID == selected.ModuleID {
			entry = item
			break
		}
	}
	// Commit removal before invoking the guest so a restart cannot replay
	// an attempted delivery, even if persisting its final status fails.
	next := m.state
	next.Jobs = next.Jobs[1:]
	if err := m.save(ctx, next, "", "", ""); err != nil {
		m.sourceError = err.Error()
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	var sendErr error
	if !entry.Settings.Enabled || now.UnixMilli()-selected.CreatedMS > 3600000 {
		sendErr = errors.New("module_notification_expired")
	} else {
		m.nextSend = now.Add(1100 * time.Millisecond)
		code, err := m.code(entry)
		sendErr = err
		if err == nil {
			sendErr = m.run(ctx, code, entry, "deliver", &selected.Event)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next = m.state
	next.Modules = slices.Clone(next.Modules)
	recordDelivery(&next, selected.ModuleID, sendErr)
	if err := m.save(ctx, next, "", "", ""); err != nil {
		m.sourceError = err.Error()
	}
}
