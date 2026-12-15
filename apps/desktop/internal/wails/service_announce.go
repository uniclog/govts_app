package wailsui

import (
	"strings"

	"uniclog.io/sonoryx/internal/soundprefs"
	"uniclog.io/sonoryx/sdk"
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
	err := s.sdk.SetAnnouncements(sdk.Announcements{
		Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned, Voice: value.Voice, Language: language,
	})
	if err != nil {
		return &validationError{Field: "announcements", Message: err.Error()}
	}
	return nil
}

// PresencePopup shows a participant's arrival in the message popup while the
// main window is inactive. It plays no sound: the core already spoke the
// phrase.
func (s *Service) PresencePopup(title, body string) {
	s.showGroupedPopup(PopupGroupPresence, title, body)
}

// announcementsDTO is the applied value with the saved language choice.
func (s *Service) announcementsDTO(value soundprefs.Announcements) AnnouncementsDTO {
	language := ""
	if s.sdk != nil {
		language = s.sdk.Preferences().Announcements.Language
	}
	return AnnouncementsDTO{Join: value.Join, Leave: value.Leave, Away: value.Away, Returned: value.Returned, Voice: value.Voice, Language: language}
}

// PreviewAnnouncements speaks every phrase in the selected voice and language.
func (s *Service) PreviewAnnouncements() error { return s.audio.PreviewAnnouncements() }
