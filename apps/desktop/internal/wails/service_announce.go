package wailsui

import (
	"strings"

	clientsettings "uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/soundprefs"
)

// AnnouncementsDTO are the spoken join, leave, away and return settings.
// Language is the saved choice: ru, en, ky, or empty to follow the
// interface language. The phrases play at the common sound volume.
type AnnouncementsDTO struct {
	Join     bool   `json:"join"`
	Leave    bool   `json:"leave"`
	Away     bool   `json:"away"`
	Returned bool   `json:"returned"`
	Voice    string `json:"voice"`
	Language string `json:"language"`
}

// SetAnnouncements replaces the spoken phrase settings. Another
// participant's event has no tone: it is spoken or, with its phrase off,
// silent.
func (s *Service) SetAnnouncements(value AnnouncementsDTO) error {
	language := strings.TrimSpace(value.Language)
	if language != "" {
		if _, ok := soundprefs.NormalizeAnnounceLanguage(language); !ok {
			return &validationError{Field: "language", Message: "неизвестный язык озвучки"}
		}
	}
	s.settingsMu.RLock()
	locale := s.locale
	s.settingsMu.RUnlock()
	err := s.client.SetAnnouncements(soundprefs.Announcements{
		Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned,
		Voice: value.Voice, Language: spokenLanguage(language, locale),
	})
	if err != nil {
		return &validationError{Field: "announcements", Message: err.Error()}
	}
	s.settingsMu.Lock()
	s.announceLanguage = language
	s.settingsMu.Unlock()
	return s.saveSettings()
}

// PresencePopup shows a participant's arrival in the message popup while the
// main window is inactive. It plays no sound: the core already spoke the
// phrase.
func (s *Service) PresencePopup(title, body string) {
	s.showGroupedPopup(PopupGroupPresence, title, body)
}

// spokenLanguage resolves an empty choice to the interface language, or to
// Russian when the interface language has no phrases.
func spokenLanguage(choice, locale string) string {
	if choice != "" {
		return choice
	}
	language, _ := soundprefs.NormalizeAnnounceLanguage(locale)
	return language
}

// restoreAnnouncements applies saved settings, or the defaults in the
// interface language. The caller does not hold settingsMu.
func (s *Service) restoreAnnouncements(saved *clientsettings.Announcements) error {
	value := soundprefs.DefaultAnnouncements()
	language := ""
	if saved != nil {
		value = soundprefs.Announcements{Join: saved.Join, Leave: saved.Leave, Away: saved.Away, Returned: saved.Returned, Voice: saved.Voice}
		language = saved.Language
	}
	s.settingsMu.Lock()
	s.announceLanguage = language
	value.Language = spokenLanguage(language, s.locale)
	s.settingsMu.Unlock()
	return s.client.SetAnnouncements(value)
}

// followLocale keeps an automatic announcement language in step with the
// interface. The caller does not hold settingsMu.
func (s *Service) followLocale() {
	s.settingsMu.RLock()
	language, locale := s.announceLanguage, s.locale
	s.settingsMu.RUnlock()
	if language != "" {
		return
	}
	value := s.client.Announcements()
	value.Language = spokenLanguage("", locale)
	_ = s.client.SetAnnouncements(value)
}

func (s *Service) announcementsDTO(value soundprefs.Announcements) AnnouncementsDTO {
	s.settingsMu.RLock()
	language := s.announceLanguage
	s.settingsMu.RUnlock()
	return AnnouncementsDTO{Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned, Voice: value.Voice, Language: language}
}

func (s *Service) savedAnnouncements(value soundprefs.Announcements, language string) *clientsettings.Announcements {
	return &clientsettings.Announcements{Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned, Voice: value.Voice, Language: language}
}

// PreviewAnnouncements speaks every phrase in the selected voice and language.
func (s *Service) PreviewAnnouncements() error { return s.audio.PreviewAnnouncements() }
