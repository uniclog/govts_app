// Package modules installs and hosts independently versioned WASI modules.
package modules

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	ID        uint64          `json:"id"`
	ModuleID  string          `json:"moduleId"`
	Event     subscribe.Event `json:"event"`
	CreatedMS int64           `json:"createdMs"`
	DueMS     int64           `json:"dueMs"`
	Attempts  int             `json:"attempts"`
}
type state struct {
	Modules []installed      `json:"modules"`
	Jobs    []job            `json:"jobs"`
	Recent  map[string]int64 `json:"recent"`
	NextID  uint64           `json:"nextId"`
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
	// Preserve legacy string settings as opaque values, but never run the old
	// built-in integration or expose unknown fields as public values.
	var legacy struct {
		Modules []struct {
			Settings map[string]json.RawMessage `json:"settings"`
		} `json:"modules"`
	}
	_ = json.Unmarshal([]byte(data), &legacy)
	for i := range s.Modules {
		if s.Modules[i].Manifest.APIVersion != api.APIVersion {
			s.Modules[i].Settings.Enabled = false
			s.Modules[i].LastError = "module_package_upgrade_required"
			if s.Modules[i].Settings.Values == nil {
				s.Modules[i].Settings.Values = map[string]string{}
			}
			if i < len(legacy.Modules) {
				for key, raw := range legacy.Modules[i].Settings {
					var value string
					if json.Unmarshal(raw, &value) == nil {
						s.Modules[i].Settings.Values[key] = value
					}
				}
			}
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
	b, _ := json.Marshal(m.state)
	var next state
	_ = json.Unmarshal(b, &next)
	return next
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
func Prepare(ctx context.Context, request api.Request) (api.Request, error) {
	if request.Action != "install" && request.Action != "update" {
		return request, nil
	}
	if (request.URL == "") == (len(request.Package) == 0) {
		return request, errors.New("choose_github_or_zip")
	}
	if request.URL != "" {
		data, err := downloadPackage(ctx, request.URL)
		if err != nil {
			return request, err
		}
		request.Package = data
		request.URL = ""
	}
	_, err := readPackage(request.Package)
	return request, err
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
		b, err := readPackage(request.Package)
		if err != nil {
			return err
		}
		if request.Action == "install" {
			if count >= 16 {
				return errors.New("modules_limit")
			}
			m.mu.Lock()
			for _, entry := range m.state.Modules {
				if entry.Manifest.ID == b.Manifest.ID {
					exists = true
				}
			}
			m.mu.Unlock()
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
		settings, err := settingsFor(b.Manifest, input, old.Settings)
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
		request.ID = b.Manifest.ID
	case "save":
		if !exists {
			return errors.New("module_not_found")
		}
		if old.Manifest.APIVersion != api.APIVersion {
			return errors.New("module_package_upgrade_required")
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
func (m *Manager) run(ctx context.Context, entry installed, action string, event *subscribe.Event) (time.Duration, error, bool) {
	code, err := m.code(entry)
	if err != nil {
		return 0, err, true
	}
	input := api.Invocation{Action: action, Settings: entry.Settings.Values, Event: event}
	result, err := m.engine.invoke(ctx, code, input)
	if err != nil {
		return 0, err, false
	}
	if result.Request != nil {
		response := m.http(ctx, entry.Manifest, result.Request)
		result, err = m.engine.invoke(ctx, code, api.Invocation{Action: "response", Settings: entry.Settings.Values, Response: &response})
		if err != nil {
			return 0, err, false
		}
		if result.Request != nil {
			return 0, errors.New("invalid_module_response"), true
		}
	}
	if result.OK {
		return 0, nil, false
	}
	return time.Duration(max(0, min(result.RetryAfterSeconds, 3600))) * time.Second, moduleError(result), result.Permanent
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
	retry, sendErr, _ := m.run(ctx, entry, "test", nil)
	if retry > 0 {
		m.nextSend = time.Now().Add(retry)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.clone()
	for i := range next.Modules {
		if next.Modules[i].Manifest.ID == id {
			next.Modules[i].LastError = ""
			if sendErr != nil {
				next.Modules[i].LastError = sendErr.Error()
			} else {
				next.Modules[i].LastSentMS = time.Now().UnixMilli()
			}
		}
	}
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
func (m *Manager) enqueue(ctx context.Context, event subscribe.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.clone()
	now := time.Now().UnixMilli()
	changed := false
	if next.Recent == nil {
		next.Recent = map[string]int64{}
	}
	for key, at := range next.Recent {
		if now-at > 3600000 {
			delete(next.Recent, key)
		}
	}
	for i, entry := range next.Modules {
		if !entry.Settings.Enabled {
			continue
		}
		matches := false
		for _, kind := range entry.Manifest.Events {
			if event.Kind == kind {
				matches = true
			}
		}
		if !matches {
			continue
		}
		entity := strconv.FormatUint(event.SessionID, 10)
		if event.Participant.UserID != 0 {
			entity = strconv.FormatInt(event.Participant.UserID, 10)
		} else if event.Participant.SessionID != 0 {
			entity = strconv.FormatUint(event.Participant.SessionID, 10)
		}
		key := entry.Manifest.ID + ":" + string(event.Kind) + ":" + entity
		if at, ok := next.Recent[key]; ok && now-at < int64(entry.Settings.CooldownSeconds)*1000 {
			continue
		}
		_, known := next.Recent[key]
		if len(next.Jobs) >= 512 || (!known && len(next.Recent) >= 10000) {
			next.Modules[i].LastError = "module_queue_full"
			changed = true
			continue
		}
		next.NextID++
		next.Jobs = append(next.Jobs, job{ID: next.NextID, ModuleID: entry.Manifest.ID, Event: event, CreatedMS: now, DueMS: now})
		next.Recent[key] = now
		changed = true
	}
	if changed {
		if err := m.save(ctx, next, "", "", ""); err != nil {
			m.sourceError = err.Error()
		}
	}
}
func (m *Manager) deliver(ctx context.Context, now time.Time) {
	m.operations.Lock()
	defer m.operations.Unlock()
	if now.Before(m.nextSend) {
		return
	}
	m.mu.Lock()
	var selected job
	var entry installed
	for _, j := range m.state.Jobs {
		if j.DueMS <= now.UnixMilli() {
			selected = j
			break
		}
	}
	if selected.ID == 0 {
		m.mu.Unlock()
		return
	}
	for _, item := range m.state.Modules {
		if item.Manifest.ID == selected.ModuleID {
			entry = item
		}
	}
	m.mu.Unlock()
	var retry time.Duration
	var sendErr error
	permanent := false
	if !entry.Settings.Enabled || now.UnixMilli()-selected.CreatedMS > 3600000 {
		sendErr = errors.New("module_notification_expired")
		permanent = true
	} else {
		m.nextSend = now.Add(1100 * time.Millisecond)
		retry, sendErr, permanent = m.run(ctx, entry, "deliver", &selected.Event)
	}
	if ctx.Err() != nil {
		return
	}
	completed := time.Now()
	if completed.Before(now) {
		completed = now
	}
	if retry > 0 {
		m.nextSend = completed.Add(retry)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.clone()
	for i := range next.Modules {
		if next.Modules[i].Manifest.ID == selected.ModuleID {
			if sendErr != nil {
				next.Modules[i].LastError = sendErr.Error()
			} else {
				next.Modules[i].LastError = ""
				next.Modules[i].LastSentMS = completed.UnixMilli()
			}
		}
	}
	for i, j := range next.Jobs {
		if j.ID != selected.ID {
			continue
		}
		if sendErr == nil || permanent || j.Attempts >= 7 {
			next.Jobs = append(next.Jobs[:i], next.Jobs[i+1:]...)
		} else {
			if retry <= 0 {
				retry = time.Duration(1<<min(j.Attempts+1, 8)) * time.Second
			}
			next.Jobs[i].Attempts++
			next.Jobs[i].DueMS = completed.Add(retry).UnixMilli()
			for k := range next.Jobs {
				if next.Jobs[k].ModuleID == selected.ModuleID && next.Jobs[k].DueMS < next.Jobs[i].DueMS {
					next.Jobs[k].DueMS = next.Jobs[i].DueMS
				}
			}
		}
		break
	}
	if err := m.save(ctx, next, "", "", ""); err != nil {
		m.sourceError = err.Error()
	}
}
