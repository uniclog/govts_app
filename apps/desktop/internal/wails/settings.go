package wailsui

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/sdkhost"
	"uniclog.io/sonoryx/sdk"
)

// preferences are the settings only the desktop has: theme, tray, hotkeys
// and audio devices. The SDK client keeps the rest (name, language, audio,
// announcements, server history, volumes, media keys) in the same
// settings.json and saves it on its own.
type preferences struct {
	sdk      *sdk.Client
	settings sdkhost.SettingsStore
	// fileProxy sends requests to the file server of the voice server.
	fileProxy sdkhost.FileProxy
	// settingsMu guards the fields below and the hotkey preferences.
	settingsMu  sync.RWMutex
	theme       string
	closeToTray bool
}

// Attach connects the service to its SDK client and the settings file it
// shares with the SDK. It restores the desktop's own settings; the SDK has
// applied the rest to the core.
func Attach(s *Service, host *sdkhost.Host) error {
	s.sdk = host.Client.(*sdk.Client)
	s.settings = host.Settings
	s.fileProxy = host.Files
	settings, err := host.Settings.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	s.settingsMu.Lock()
	s.theme = clientsettings.NormalizeTheme(settings.Theme)
	s.closeToTray = settings.CloseToTray
	s.hotkeyKeys = clientsettings.NormalizeHotkeys(settings.Hotkeys)
	s.hotkeyNotifications = settings.HotkeyNotifications
	s.hotkeysEnabled = settings.HotkeysEnabled
	s.settingsMu.Unlock()
	var restoreErrors []error
	if s.audio != nil && settings.CaptureDeviceID != "" {
		if err := s.audio.SetCaptureDevice(settings.CaptureDeviceID); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("restore capture device: %w", err))
		}
	}
	if s.audio != nil && settings.PlaybackDeviceID != "" {
		if err := s.audio.SetPlaybackDevice(settings.PlaybackDeviceID); err != nil {
			restoreErrors = append(restoreErrors, fmt.Errorf("restore playback device: %w", err))
		}
	}
	return errors.Join(restoreErrors...)
}

// saveSettings records the desktop's own fields (theme, tray, hotkeys,
// devices) in place in the SDK's copy of settings.json; the SDK saves its
// own fields itself, so neither overwrites the other.
func (s *Service) saveSettings() (saveErr error) {
	defer func() {
		if saveErr != nil {
			log.Printf("save client settings failed: error=%v", saveErr)
		}
	}()
	if s.settings == nil {
		return nil
	}
	// The values are read under the SDK's lock, so concurrent saves write
	// them in order and the last one carries the newest values.
	return s.settings.Update(func(settings *clientsettings.Settings) {
		if s.audio != nil {
			devices := s.audio.DeviceSelection()
			settings.CaptureDeviceID, settings.PlaybackDeviceID = devices.CaptureID, devices.PlaybackID
		}
		s.settingsMu.RLock()
		defer s.settingsMu.RUnlock()
		settings.Theme = clientsettings.NormalizeTheme(s.theme)
		settings.CloseToTray = s.closeToTray
		settings.Hotkeys = cloneStringMap(s.hotkeyKeys)
		settings.HotkeyNotifications = s.hotkeyNotifications
		settings.HotkeysEnabled = s.hotkeysEnabled
	})
}

func cloneStringMap(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

// SavedDisplayName is the name the next connection uses.
func (s *Service) SavedDisplayName() string {
	if s.sdk == nil {
		return ""
	}
	return s.sdk.Preferences().DisplayName
}

func (s *Service) Theme() string {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return clientsettings.NormalizeTheme(s.theme)
}

func (s *Service) SetTheme(value string) error {
	normalized := clientsettings.NormalizeTheme(strings.TrimSpace(value))
	if normalized != value {
		return &validationError{Field: "theme", Message: "неизвестная тема"}
	}
	s.settingsMu.Lock()
	s.theme = normalized
	s.settingsMu.Unlock()
	return s.saveSettings()
}

// Locale is the interface language; an unset one is Russian.
func (s *Service) Locale() string {
	if s.sdk == nil {
		return "ru"
	}
	if locale := s.sdk.Preferences().Locale; locale != "" {
		return locale
	}
	return "ru"
}

// SetLocale saves the interface language. Announcements without their own
// language follow it.
func (s *Service) SetLocale(value string) error {
	value = strings.TrimSpace(value)
	if _, ok := clientsettings.NormalizeLocale(value); !ok || value == "" {
		return &validationError{Field: "locale", Message: "неизвестный язык"}
	}
	return s.sdk.SetLocale(value)
}

func (s *Service) CloseToTray() bool {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.closeToTray
}

func (s *Service) SetCloseToTray(value bool) error {
	s.settingsMu.Lock()
	s.closeToTray = value
	s.settingsMu.Unlock()
	return s.saveSettings()
}
