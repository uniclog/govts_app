package wailsui

import (
	"errors"
	"strings"

	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/serverstatus"
	"uniclog.io/sonoryx/sdk/servers"
)

// The SDK keeps the server history: it adds a server once a connection to
// it works, keeps favorites first and the thirty most recent after them.

type RecentServerDTO struct {
	clientsettings.RecentServer
	serverstatus.Status
	Current bool `json:"current"`
}

var errServerNotInHistory = errors.New("сервер отсутствует в истории")

// historyError gives the frontend's message for a server missing from the
// history.
func historyError(err error) error {
	if errors.Is(err, servers.ErrUnknown) {
		return errServerNotInHistory
	}
	return err
}

func (s *Service) RecentServers() []RecentServerDTO {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	view := viewDTO(s.sdk.State(), s.sdk.LastError())
	s.settingsMu.RLock()
	currentKey := servers.Key(s.serverAddress)
	s.settingsMu.RUnlock()
	history := s.sdk.Servers().List()
	result := make([]RecentServerDTO, 0, len(history))
	for _, entry := range history {
		server := clientsettings.RecentServer{Address: entry.Address, Alias: entry.Alias, Version: entry.Version, Favorite: entry.Favorite, LastVisited: entry.LastVisitedMS}
		address, checked := s.statusEndpoints[servers.Key(server.Address)]
		status := serverstatus.Status{Status: "unknown"}
		if s.serverStatus != nil {
			status = s.serverStatus.Snapshot(address)
		}
		if checked && !address.IsValid() {
			status = serverstatus.Status{Status: "unavailable"}
		}
		if status.ServerVersion != "" {
			server.Version = status.ServerVersion
		}
		current := view.ConnectionStatus == "connected" && servers.Key(server.Address) == currentKey
		if current && view.SnapshotFresh {
			server.Version = view.Server.Version
			count := uint32(len(view.Participants))
			status = serverstatus.Status{OnlineCount: &count, Status: "available"}
		} else if current {
			status = serverstatus.Status{Status: "unavailable"}
			if len(view.Participants) > 0 {
				count := uint32(len(view.Participants))
				status.OnlineCount = &count
			}
		}
		result = append(result, RecentServerDTO{RecentServer: server, Current: current, Status: status})
	}
	return result
}

func (s *Service) SetServerFavorite(address string, favorite bool) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	return historyError(s.sdk.Servers().SetFavorite(address, favorite))
}

func (s *Service) DeleteRecentServer(address string) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	if err := s.sdk.Servers().Delete(address); err != nil {
		return historyError(err)
	}
	if s.serverStatus != nil {
		endpoint := s.statusEndpoints[servers.Key(address)]
		s.serverStatus.Forget(endpoint)
	}
	delete(s.statusEndpoints, servers.Key(address))
	return nil
}

func (s *Service) SetServerAlias(address, alias string) error {
	alias = strings.TrimSpace(alias)
	if len([]rune(alias)) > 64 {
		return errors.New("название сервера должно быть не длиннее 64 символов")
	}
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	return historyError(s.sdk.Servers().SetAlias(address, alias))
}

func (s *Service) ReconnectServer(address string) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	if err := servers.Validate(address); err != nil {
		return err
	}
	address = servers.Key(address)
	view := viewDTO(s.sdk.State(), s.sdk.LastError())
	if view.ConnectionStatus != "connected" {
		return errors.New("дождитесь подключения к серверу")
	}
	found := false
	for _, server := range s.sdk.Servers().List() {
		if server.Address == address {
			found = true
			break
		}
	}
	if !found {
		return errServerNotInHistory
	}
	s.settingsMu.RLock()
	current := servers.Key(s.serverAddress)
	skipHistory := s.skipServerHistory
	s.settingsMu.RUnlock()
	if current == address {
		return nil
	}
	name := s.SavedDisplayName()
	for _, participant := range view.Participants {
		if participant.Local {
			name = participant.DisplayName
			break
		}
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("не удалось определить текущий ник")
	}
	if err := s.disconnect(); err != nil {
		return err
	}
	return s.connect(ConnectRequest{Name: name, Server: address, SkipHistory: skipHistory})
}
