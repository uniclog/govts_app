package node

import (
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

const journalSize = 1000

// The journal and the per-root cursors are protected by Node.mu.
type sessionJournal struct {
	sequence int64
	events   [journalSize]network.SessionEvent
}

func (j *sessionJournal) record(key network.ID, online bool) {
	j.sequence++
	j.events[(j.sequence-1)%journalSize] = network.SessionEvent{
		Sequence: j.sequence, Time: time.Now().UnixMilli(), Key: key, Online: online,
	}
}

type clientCursor struct {
	survey   int64
	sequence int64
	sent     map[network.ID]network.ClientStatus
}

func (n *Node) clientChanges(request network.Survey, now time.Time, report network.Report) *network.ClientChanges {
	current := make(map[network.ID]network.ClientStatus, len(n.hosted)+len(n.sessions))
	for key, h := range n.hosted {
		// A former mailbox may still drain old messages after the user moves.
		if n.mailbox && h.hasMailbox(now) && slices.Contains(h.record.Mailbox, n.id) {
			current[key] = network.ClientStatus{Key: key, Until: h.mailboxUntil}
		}
	}
	for key := range n.sessions {
		status := current[key]
		status.Key, status.Online = key, true
		current[key] = status
	}
	if request.Root == n.id {
		changes := &network.ClientChanges{Full: true}
		for _, status := range current {
			changes.Changes = append(changes.Changes, status)
		}
		n.journal.read(changes, 0, journalSize)
		return changes
	}
	cursor := &n.tree(request.Root).clients
	sequence, resume := request.Resume[n.id]
	full := cursor.survey == 0 || request.After != cursor.survey || resume
	changes := &network.ClientChanges{Full: full}
	if !full {
		changes.Base = cursor.survey
	}
	if full {
		cursor.sent = make(map[network.ID]network.ClientStatus)
		// An unacknowledged reply must never advance the journal. If the root
		// has no checkpoint, replay from the beginning of the retained history.
		cursor.sequence = sequence
		if cursor.survey == 0 || sequence > n.journal.sequence {
			cursor.sequence = 0
		}
	}
	cursor.survey = request.Issued
	n.journal.read(changes, cursor.sequence, network.MaxSessionEvents)
	for key := range cursor.sent {
		if _, ok := current[key]; !ok {
			if len(changes.Changes) == network.MaxClientChanges {
				changes.More = true
				break
			}
			changes.Changes = append(changes.Changes, network.ClientStatus{Key: key, Removed: true})
		}
	}
	for key, status := range current {
		if cursor.sent[key] == status {
			continue
		}
		if len(changes.Changes) == network.MaxClientChanges {
			changes.More = true
			break
		}
		changes.Changes = append(changes.Changes, status)
	}
	// Commit only what actually fits. The next survey must pick up any
	// entries dropped to make room for a large set of metrics.
	report.Survey, report.Clients = request.Issued, changes
	report.FitClients()
	for _, status := range changes.Changes {
		if status.Removed {
			delete(cursor.sent, status.Key)
		} else {
			cursor.sent[status.Key] = status
		}
	}
	if count := len(changes.Events); count > 0 {
		cursor.sequence = changes.Events[count-1].Sequence
	}
	return changes
}

func (j *sessionJournal) read(changes *network.ClientChanges, after int64, limit int) {
	if after < j.sequence-journalSize {
		changes.Gap = true
		after = j.sequence - journalSize
	}
	end := min(j.sequence, after+int64(limit))
	for i := after; i < end; i++ {
		changes.Events = append(changes.Events, j.events[i%journalSize])
	}
	changes.More = end < j.sequence
}
