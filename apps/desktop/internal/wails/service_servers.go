package wailsui

import (
	"errors"
	"strings"

	clientapp "uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/serverstatus"
	"uniclog.io/sonoryx/sdk"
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
	if errors.Is(err, sdk.ErrUnknownServer) {
		return errServerNotInHistory
	}
	return err
}

func (s *Service) RecentServers() []RecentServerDTO {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	view := viewDTO(s.client.Snapshot(), s.client.LastError())
	s.settingsMu.RLock()
	endpoint, _ := clientapp.ParseServerEndpoint(s.serverAddress)
	s.settingsMu.RUnlock()
	servers := s.sdk.Servers()
	result := make([]RecentServerDTO, 0, len(servers))
	for _, entry := range servers {
		server := clientsettings.RecentServer{Address: entry.Address, Alias: entry.Alias, Version: entry.Version, Favorite: entry.Favorite, LastVisited: entry.LastVisitedMS}
		address, err := clientapp.ParseServerEndpoint(server.Address)
		status := serverstatus.Status{Status: "unknown"}
		if s.serverStatus != nil {
			status = s.serverStatus.Snapshot(address)
		}
		if err != nil {
			status = serverstatus.Status{Status: "unavailable"}
		}
		if status.ServerVersion != "" {
			server.Version = status.ServerVersion
		}
		current := err == nil && view.ConnectionStatus == "connected" && address == endpoint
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
	return historyError(s.sdk.SetServerFavorite(address, favorite))
}

func (s *Service) DeleteRecentServer(address string) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	if err := s.sdk.DeleteServer(address); err != nil {
		return historyError(err)
	}
	if s.serverStatus != nil {
		endpoint, _ := clientapp.ParseServerEndpoint(address)
		s.serverStatus.Forget(endpoint)
	}
	return nil
}

func (s *Service) SetServerAlias(address, alias string) error {
	alias = strings.TrimSpace(alias)
	if len([]rune(alias)) > 64 {
		return errors.New("название сервера должно быть не длиннее 64 символов")
	}
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	return historyError(s.sdk.SetServerAlias(address, alias))
}

func (s *Service) ReconnectServer(address string) error {
	s.connectionMu.Lock()
	defer s.connectionMu.Unlock()
	endpoint, err := clientapp.ParseServerEndpoint(strings.TrimSpace(address))
	if err != nil {
		return err
	}
	view := viewDTO(s.client.Snapshot(), s.client.LastError())
	if view.ConnectionStatus != "connected" {
		return errors.New("дождитесь подключения к серверу")
	}
	found := false
	for _, server := range s.sdk.Servers() {
		if server.Address == endpoint.String() {
			found = true
			break
		}
	}
	if !found {
		return errServerNotInHistory
	}
	s.settingsMu.RLock()
	current, _ := clientapp.ParseServerEndpoint(s.serverAddress)
	skipHistory := s.skipServerHistory
	s.settingsMu.RUnlock()
	if current == endpoint {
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
	return s.connect(ConnectRequest{Name: name, Server: endpoint.String(), SkipHistory: skipHistory})
}
