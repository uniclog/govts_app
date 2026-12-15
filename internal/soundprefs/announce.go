package soundprefs

// Spoken announcements of other participants entering, leaving, stepping
// away and coming back in the local channel. The phrases are prerecorded clips in internal/voiceprompts.
const (
	AnnounceVoiceFemale = "female"
	AnnounceVoiceMale   = "male"

	AnnounceLanguageRussian = "ru"
	AnnounceLanguageEnglish = "en"
	AnnounceLanguageKyrgyz  = "ky"

	DefaultAnnounceVoice    = AnnounceVoiceFemale
	DefaultAnnounceLanguage = AnnounceLanguageRussian
)

// Announcements are the spoken join, leave, away and return settings of one
// client. The phrases play at the common Sonoryx sound volume.
type Announcements struct {
	Join     bool
	Leave    bool
	Away     bool
	Returned bool
	Voice    string
	Language string
}

// DefaultAnnouncements speaks every event in a female Russian voice.
func DefaultAnnouncements() Announcements {
	return Announcements{
		Join: true, Leave: true, Away: true, Returned: true,
		Voice: DefaultAnnounceVoice, Language: DefaultAnnounceLanguage,
	}
}

// NormalizeAnnounceVoice reports whether value is a known voice.
func NormalizeAnnounceVoice(value string) (string, bool) {
	switch value {
	case AnnounceVoiceFemale, AnnounceVoiceMale:
		return value, true
	default:
		return DefaultAnnounceVoice, false
	}
}

// NormalizeAnnounceLanguage reports whether value is a language with phrases.
func NormalizeAnnounceLanguage(value string) (string, bool) {
	switch value {
	case AnnounceLanguageRussian, AnnounceLanguageEnglish, AnnounceLanguageKyrgyz:
		return value, true
	default:
		return DefaultAnnounceLanguage, false
	}
}

// SpokenLanguage is the language phrases are spoken in: the saved choice, or
// with an empty choice the interface locale, or Russian when the locale has
// no phrases.
func SpokenLanguage(choice, locale string) string {
	if choice != "" {
		return choice
	}
	language, _ := NormalizeAnnounceLanguage(locale)
	return language
}
