package wailsui

// The SDK keeps participant volumes per server and account in
// settings.json, writes them once a slider settles and applies them on the
// next connection.

func (s *Service) RememberParticipantVolumes() bool {
	return s.sdk.Preferences().RememberVolumes
}

func (s *Service) SetRememberParticipantVolumes(value bool) error {
	s.sdk.Voice().SetRememberVolumes(value)
	return nil
}
