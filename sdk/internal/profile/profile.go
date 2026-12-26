// Package profile keeps a client's settings.json: it loads it, applies the
// audio settings to the core, saves changes after a short delay and gives
// the host application deep copies.
package profile

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/audio"
	"uniclog.io/sonoryx/internal/audio/rnnoise"
	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/soundprefs"
)

// SaveDelay is how long a change waits before it is written: a slider
// commits several values per second.
const SaveDelay = 400 * time.Millisecond

// Store is the saved settings file. It keeps fields it does not manage
// (window, hotkeys, devices) as it read them.
type Store struct {
	core *clientcore.App
	file *clientsettings.Store

	mu    sync.Mutex
	data  clientsettings.Settings
	timer *time.Timer
	// loadErr is why the file could not be read at start, until a save.
	loadErr error
	// saveMu orders writes so a late timer cannot overwrite a newer flush.
	saveMu sync.Mutex
	// closed: Close wrote the last save. Later changes stay in memory, so a
	// setter racing with Close cannot write the file after the client is gone
	// (the web gateway may already have opened it for the same account).
	closed bool
}

func defaults() clientsettings.Settings {
	return clientsettings.Settings{
		VoiceUplinkReserveKiB: 128, RNNoiseEnabled: rnnoise.Available, RNNoiseSensitivity: 1, MicrophoneGain: 1,
		SoundVolume: soundprefs.DefaultSoundVolume, MuteOnAway: true, HotkeyNotifications: true,
		RememberParticipantVolumes: true,
	}
}

// Open loads dir/settings.json and applies it to the core. A missing file
// starts from the defaults; a damaged one is replaced on the next save.
func Open(dir string, core *clientcore.App, logf func(string, ...any)) *Store {
	p := &Store{core: core, file: clientsettings.NewStore(filepath.Join(dir, "settings.json"))}
	data, err := p.file.Load()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logf("load settings failed, using defaults: %v", err)
		}
		p.loadErr = err
		p.data = defaults()
		core.SetRNNoiseEnabled(p.data.RNNoiseEnabled)
		_ = ApplyAnnouncements(core, nil, "")
		return p
	}
	p.data = data
	restore := errors.Join(
		core.SetVoiceReserveKiB(data.VoiceUplinkReserveKiB),
		core.SetVADMode(data.VADMode),
		core.SetVADSensitivity(data.VADSensitivity),
		core.SetRNNoiseSensitivity(data.RNNoiseSensitivity),
		core.SetMicrophoneGain(data.MicrophoneGain),
		core.SetSoundPack(data.SoundPack),
		core.SetSoundVolume(data.SoundVolume),
		core.SetDeafened(data.Deafened),
		ApplyAnnouncements(core, data.Announcements, data.Locale),
	)
	if data.NoiseSuppressor == "" {
		core.SetRNNoiseEnabled(data.RNNoiseEnabled && rnnoise.Available)
	} else if data.NoiseSuppressor == audio.NoiseGTCRN && !core.LocalVQEAvailable() {
		core.SetRNNoiseEnabled(rnnoise.Available)
	} else if data.NoiseSuppressor == audio.NoiseRNNoise && !rnnoise.Available {
		core.SetRNNoiseEnabled(false)
	} else {
		restore = errors.Join(restore, core.SetNoiseSuppressor(data.NoiseSuppressor))
	}
	if data.EchoCancellation && core.EchoCancellationAvailable() {
		restore = errors.Join(restore, core.SetEchoCancellation(true))
	}
	core.SetVADEnabled(data.VADEnabled)
	core.SetMuteOnAway(data.MuteOnAway)
	core.SetDeafenOnAway(data.DeafenOnAway)
	core.SetSoundCues(data.SoundCues)
	if restore != nil {
		logf("restore settings: %v", restore)
	}
	return p
}

// ApplyAnnouncements gives the core the saved phrase settings, or the
// defaults, in the saved language or the interface language.
func ApplyAnnouncements(core *clientcore.App, saved *clientsettings.Announcements, locale string) error {
	value := soundprefs.DefaultAnnouncements()
	language := ""
	if saved != nil {
		value = soundprefs.Announcements{Join: saved.Join, Leave: saved.Leave, Away: saved.Away, Returned: saved.Returned, Voice: saved.Voice}
		language = saved.Language
	}
	value.Language = soundprefs.SpokenLanguage(language, locale)
	return core.SetAnnouncements(value)
}

// Update changes the data under the lock and schedules a write.
func (p *Store) Update(change func(*clientsettings.Settings)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change(&p.data)
	if p.closed {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	p.timer = time.AfterFunc(SaveDelay, func() { _ = p.Flush() })
}

// UpdateNow changes the data and writes it at once.
func (p *Store) UpdateNow(change func(*clientsettings.Settings)) error {
	p.mu.Lock()
	change(&p.data)
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return clientcore.ErrClosed
	}
	return p.Flush()
}

// Read returns a deep copy of the data.
func (p *Store) Read() clientsettings.Settings {
	p.mu.Lock()
	defer p.mu.Unlock()
	return clone(p.data)
}

// Load is Read for the host application: it fails, until the first save,
// when the file could not be read at start (os.ErrNotExist when there was
// none).
func (p *Store) Load() (clientsettings.Settings, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadErr != nil {
		return clientsettings.Settings{}, p.loadErr
	}
	return clone(p.data), nil
}

// Flush writes pending changes now. It writes a copy: setters change maps
// and the server list in place.
func (p *Store) Flush() error {
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	data := clone(p.data)
	p.mu.Unlock()
	if err := p.file.Save(data); err != nil {
		return err
	}
	p.mu.Lock()
	p.loadErr = nil
	p.mu.Unlock()
	return nil
}

// SaveAudio records the core's current audio settings.
func (p *Store) SaveAudio() {
	p.saveAudio(false)
}

// SaveNoiseSuppressor records an explicit choice, even when it matches the
// temporary fallback for an unavailable filter.
func (p *Store) SaveNoiseSuppressor() {
	p.saveAudio(true)
}

func (p *Store) saveAudio(selected bool) {
	view := p.core.Snapshot()
	deafened := p.core.SavedDeafened()
	reserve := p.core.VoiceReserveKiB()
	announcements := p.core.Announcements()
	localVQE, echo := p.core.LocalVQEAvailable(), p.core.EchoCancellationAvailable()
	p.Update(func(s *clientsettings.Settings) {
		s.VoiceUplinkReserveKiB = reserve
		s.Deafened = deafened
		s.RNNoiseEnabled = view.RNNoiseEnabled
		// Keep the saved filter when another setting changes during fallback.
		unavailable := s.NoiseSuppressor == audio.NoiseGTCRN && !localVQE ||
			s.NoiseSuppressor == audio.NoiseRNNoise && !rnnoise.Available
		if selected || !unavailable {
			s.NoiseSuppressor = view.NoiseSuppressor
		}
		if echo {
			s.EchoCancellation = view.EchoCancellation
		}
		s.RNNoiseSensitivity = view.RNNoiseSensitivity
		s.MicrophoneGain = view.MicrophoneGain
		s.VADEnabled = view.VADEnabled
		s.VADMode = view.VADMode
		s.VADSensitivity = view.VADSensitivity
		s.SoundPack = view.SoundPack
		s.SoundVolume = view.SoundVolume
		s.MuteOnAway = view.MuteOnAway
		s.DeafenOnAway = view.DeafenOnAway
		s.SoundCues = soundprefs.NormalizeSoundCues(view.SoundCues)
		language := ""
		if s.Announcements != nil {
			language = s.Announcements.Language
		}
		s.Announcements = &clientsettings.Announcements{Join: announcements.Join, Leave: announcements.Leave, Away: announcements.Away, Returned: announcements.Returned, Voice: announcements.Voice, Language: language}
	})
}

func clone(s clientsettings.Settings) clientsettings.Settings {
	s.RecentServers = append([]clientsettings.RecentServer(nil), s.RecentServers...)
	if s.ParticipantVolumes != nil {
		volumes := make(map[string]map[string]float32, len(s.ParticipantVolumes))
		for account, values := range s.ParticipantVolumes {
			volumes[account] = maps.Clone(values)
		}
		s.ParticipantVolumes = volumes
	}
	s.TrustedMediaKeys = maps.Clone(s.TrustedMediaKeys)
	s.Hotkeys = maps.Clone(s.Hotkeys)
	s.SoundCues = maps.Clone(s.SoundCues)
	if s.Announcements != nil {
		announcements := *s.Announcements
		s.Announcements = &announcements
	}
	return s
}

// MediaPin is the pinned media key of server; see clientsettings.MediaPin.
func (p *Store) MediaPin(server string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return clientsettings.MediaPin(p.data.TrustedMediaKeys, server)
}

// PushVolumes gives the core the saved participant volumes of server (a
// ServerKey), or none while RememberParticipantVolumes is off.
func (p *Store) PushVolumes(server string) {
	data := p.Read()
	volumes := map[int64]map[int64]float32{}
	if data.RememberParticipantVolumes {
		volumes = clientsettings.ServerVolumes(data.ParticipantVolumes, server)
	}
	p.core.SetSavedParticipantVolumes(volumes)
}

// SaveVolume remembers value for the account of the participant in session
// sessionID on server, then pushes the server's volumes again.
func (p *Store) SaveVolume(server string, sessionID uint64, value float32) {
	view := p.core.Snapshot()
	var remote int64
	for _, participant := range view.Participants {
		if participant.SessionID == sessionID {
			remote = participant.UserID
			break
		}
	}
	saved := false
	p.Update(func(s *clientsettings.Settings) {
		if !s.RememberParticipantVolumes {
			return
		}
		s.ParticipantVolumes = clientsettings.SetParticipantVolume(s.ParticipantVolumes, server, view.UserID, remote, value, value == clientcore.DefaultParticipantVolume)
		saved = true
	})
	if saved {
		p.PushVolumes(server)
	}
}

// Close writes pending changes for the last time. Afterwards changes stay in
// memory, UpdateNow fails with clientcore.ErrClosed and Flush does nothing.
func (p *Store) Close() error {
	p.saveMu.Lock()
	defer p.saveMu.Unlock()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	data := clone(p.data)
	p.mu.Unlock()
	return p.file.Save(data)
}
