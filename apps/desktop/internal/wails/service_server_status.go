package wailsui

import (
	"net/netip"

	"github.com/wailsapp/wails/v3/pkg/application"
	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/servers"
)

// ConfigureServerStatuses installs the completion event without starting a worker.
func ConfigureServerStatuses(app *application.App, s *Service) func() {
	s.statusChanged = func() { app.Event.Emit("server-status-changed", true) }
	return s.serverStatus.Close
}

func (s *Service) RefreshServerStatuses() error {
	// Resolve outside service locks. Then reserve entries that still exist,
	// excluding history mutations until Begin has reserved the batch.
	s.connectionMu.Lock()
	history := s.sdk.Servers().List()
	s.connectionMu.Unlock()
	endpoints := make(map[string]netip.AddrPort, len(history))
	for _, server := range history {
		address, _ := servers.Parse(server.Address)
		endpoints[servers.Key(server.Address)] = address
	}
	s.connectionMu.Lock()
	s.statusEndpoints = endpoints
	addresses, current := s.statusTargets()
	batch, err := s.serverStatus.Begin(addresses, current)
	s.connectionMu.Unlock()
	if err != nil {
		return err
	}
	if err := batch.Run(); err != nil {
		return err
	}
	if s.statusChanged != nil {
		s.statusChanged()
	}
	return nil
}

func (s *Service) statusTargets() ([]netip.AddrPort, netip.AddrPort) {
	view := s.sdk.State()
	var current netip.AddrPort
	if view.Status == sdk.StatusConnected && view.Fresh {
		s.settingsMu.RLock()
		current = s.statusEndpoints[servers.Key(s.serverAddress)]
		s.settingsMu.RUnlock()
	}
	history := s.sdk.Servers().List()
	addresses := make([]netip.AddrPort, 0, len(history))
	for _, server := range history {
		address := s.statusEndpoints[servers.Key(server.Address)]
		if address.IsValid() {
			addresses = append(addresses, address)
		}
	}
	return addresses, current
}
