package panel

import "uniclog.io/sonoryx/internal/network"

func (p *Panel) cursors() (int64, map[network.ID]int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	resume := make(map[network.ID]int64)
	// Prioritize replies that exposed a missing base. A large outage must
	// not force every healthy server to restart its directory transfer.
	for id, s := range p.servers {
		if s.needsReset {
			resume[id] = s.Sequence
			if len(resume) == network.MaxClientResets {
				return p.after, resume
			}
		}
	}
	for id, s := range p.servers {
		if id != p.self && s.Report.Clients != nil && (s.missed == 1 || s.missed > 1 && s.Report.Survey == p.after) {
			resume[id] = s.Sequence
			if len(resume) == network.MaxClientResets {
				break
			}
		}
	}
	return p.after, resume
}

func (s *server) updateClients(old *server, events []Event) []Event {
	details := s.Report.Clients
	if details == nil {
		return events
	}
	sameServer := old != nil && old.Report.Started == s.Report.Started
	if sameServer {
		s.Sequence = old.Sequence
	}
	if details.Full {
		s.Clients = make(map[network.ID]network.ClientStatus)
	} else if sameServer && old.Clients != nil && old.Report.Survey == details.Base && !old.needsReset {
		s.Clients = old.Clients
	} else {
		s.needsReset = true
		s.Report.Clients = &network.ClientChanges{More: true}
		return events
	}
	for _, status := range details.Changes {
		if status.Removed {
			delete(s.Clients, status.Key)
		} else if _, exists := s.Clients[status.Key]; exists || len(s.Clients) < network.MaxReportedClients {
			s.Clients[status.Key] = status
		} else {
			details.More = true
		}
	}
	for _, change := range details.Events {
		if change.Sequence <= s.Sequence {
			continue
		}
		if change.Sequence > s.Sequence+1 || details.Gap && s.Sequence == 0 {
			events = append(events, Event{Time: change.Time, Observed: s.Seen, Kind: "client_gap", Server: s.Report.ID})
		}
		s.Sequence = change.Sequence
		kind := "client_left"
		if change.Online {
			kind = "client_joined"
		}
		events = append(events, Event{Time: change.Time, Observed: s.Seen, Kind: kind, Server: s.Report.ID, Client: &change.Key})
	}
	// The panel sends a materialized directory to new and existing viewers.
	s.Report.Clients = &network.ClientChanges{More: details.More}
	return events
}
