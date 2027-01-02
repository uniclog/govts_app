package node

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// rootedNode knows servers 1 and 2 as roots.
func rootedNode(t *testing.T, n byte, roots ...network.ID) *Node {
	t.Helper()
	node, err := New(Config{Key: key(n), Quick: true, Roots: roots, Version: "1.2.3"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(node.Close)
	return node
}

func survey1(t *testing.T, n *Node, want int) map[network.ID]network.Report {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got := map[network.ID]network.Report{}
	err := n.Survey(ctx, func(r network.Report) {
		if _, twice := got[r.ID]; twice {
			t.Errorf("two reports of %s", r.ID)
		}
		if got[r.ID] = r; len(got) == want {
			time.AfterFunc(100*time.Millisecond, cancel) // more would be wrong
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != want {
		t.Errorf("%d reports, want %d", len(got), want)
	}
	return got
}

func TestSurveyReachesEveryone(t *testing.T) {
	root := network.PublicID(key(1))
	var nodes []*Node
	for i := range 6 {
		nodes = append(nodes, rootedNode(t, byte(i+1), root))
		if i > 0 {
			pair(t, nodes[i], nodes[i-1], nil)
		}
	}
	pair(t, nodes[0], nodes[2], nil) // a ring at the beginning of the chain
	stranger := rootedNode(t, 9, network.PublicID(key(8)))
	pair(t, stranger, nodes[1], nil) // it has another root and does not answer
	reports := survey1(t, nodes[0], 5)
	far := reports[nodes[5].id]
	if far.Version != "1.2.3" || len(far.Links) != 1 || far.Links[0].To != nodes[4].id {
		t.Errorf("the last server reports %+v", far)
	}
	if got := len(reports[nodes[1].id].Links); got != 3 {
		t.Errorf("%d links", got)
	}
	if reports[nodes[1].id].Total["received.survey"] == 0 {
		t.Error("the surveys are not counted")
	}
	if err := nodes[3].Survey(t.Context(), nil); !errors.Is(err, ErrNotRoot) {
		t.Errorf("a server that is no root: %v", err)
	}
}

func TestPanelSurveyIncludesClientChanges(t *testing.T) {
	rootID := network.PublicID(key(1))
	root, remote := rootedNode(t, 1, rootID), rootedNode(t, 2, rootID)
	pair(t, root, remote, nil)
	client := network.ID{42}
	remote.mu.Lock()
	remote.journal.record(client, true)
	remote.journal.record(client, false)
	remote.mu.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var got network.Report
	err := root.PanelSurvey(ctx, 0, nil, func(r network.Report) {
		if r.ID == remote.id {
			got = r
			cancel()
		}
	})
	if err != nil || got.ReceivedBytes == 0 || got.Clients == nil || len(got.Clients.Events) != 2 {
		t.Fatalf("client report: %+v, %v", got, err)
	}
	if got.Clients.Events[0].Key != client || !got.Clients.Events[0].Online || got.Clients.Events[1].Online {
		t.Fatal("wrong session history")
	}
	if remote.Report().Clients != nil {
		t.Fatal("ordinary reports must not include client details")
	}
}

func TestPanelClientChanges(t *testing.T) {
	root := network.PublicID(key(1))
	n := rootedNode(t, 2, root)
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	n.mailbox = true
	n.hosted = make(map[network.ID]hosted)
	for i := range network.MaxClientChanges + 1 {
		id := network.ID{byte(i), 1}
		n.hosted[id] = hosted{mailboxUntil: now.Add(time.Hour).UnixMilli(), record: network.User{Mailbox: []network.ID{n.id}}}
	}
	former := network.ID{2, 2}
	n.hosted[former] = hosted{mailboxUntil: now.Add(time.Hour).UnixMilli(), record: network.User{Mailbox: []network.ID{root}}}
	n.journal.record(former, true)
	n.journal.record(former, false)
	query := network.Survey{Root: root, Clients: true, Issued: now.UnixMilli()}
	first := n.clientChanges(query, now, network.Report{})
	if !first.Full || !first.More || len(first.Changes) != network.MaxClientChanges || len(first.Events) != 2 {
		t.Fatal("expected a partial directory and both short-session events")
	}
	query.After, query.Issued = query.Issued, query.Issued+1000
	second := n.clientChanges(query, now, network.Report{})
	if second.Full || second.More || len(second.Changes) != 1 || len(second.Events) != 0 {
		t.Fatal("expected only the remaining mailbox")
	}
	for _, status := range append(first.Changes, second.Changes...) {
		if status.Key == former || status.Online || status.Until == 0 {
			t.Fatal("wrong mailbox status")
		}
	}
	query.After, query.Issued = query.Issued, query.Issued+1000
	n.journal.record(former, true)
	n.sessions[former] = map[network.NoteID]*session{{}: {}}
	defer delete(n.sessions, former)
	lost := n.clientChanges(query, now, network.Report{})
	if len(lost.Events) != 1 || len(lost.Changes) != 1 || !lost.Changes[0].Online {
		t.Fatal("expected one new connection")
	}
	// Lose a second reply before the panel detects the missing base.
	query.After, query.Issued = query.Issued, query.Issued+1000
	n.clientChanges(query, now, network.Report{})
	query.After, query.Issued, query.Resume = query.Issued, query.Issued+1000, map[network.ID]int64{n.id: 2}
	retry := n.clientChanges(query, now, network.Report{})
	if !retry.Full || len(retry.Events) != 1 || retry.Events[0] != lost.Events[0] {
		t.Fatal("missing report was not replayed")
	}
}

func TestPanelCursorCommitsOnlyFittedEntries(t *testing.T) {
	root := network.PublicID(key(1))
	n := rootedNode(t, 2, root)
	n.mu.Lock()
	defer n.mu.Unlock()
	now := time.Now()
	query := network.Survey{Root: root, Clients: true, Issued: now.UnixMilli()}
	report := network.Report{Now: map[string]int64{}, Total: map[string]int64{}}
	for i := range network.MaxClientChanges {
		name := fmt.Sprintf("counter.%032d", i)
		report.Now[name], report.Total[name] = math.MaxInt64, math.MaxInt64
		n.sessions[network.ID{1, byte(i)}] = map[network.NoteID]*session{{}: {}}
		n.journal.record(network.ID{1, byte(i)}, true)
	}
	defer clear(n.sessions)
	first := n.clientChanges(query, now, report)
	if !first.More || len(first.Changes) >= network.MaxClientChanges {
		t.Fatal("expected a partial client batch")
	}
	seen := map[network.ID]bool{}
	sequence := int64(0)
	for changes := first; ; changes = n.clientChanges(query, now, report) {
		for _, change := range changes.Changes {
			if seen[change.Key] {
				t.Fatal("duplicate client")
			}
			seen[change.Key] = true
		}
		for _, event := range changes.Events {
			sequence++
			if event.Sequence != sequence {
				t.Fatal("skipped a session event")
			}
		}
		if !changes.More {
			break
		}
		if len(changes.Changes)+len(changes.Events) == 0 {
			t.Fatal("cursor stopped advancing")
		}
		query.After, query.Issued = query.Issued, query.Issued+1000
	}
	if len(seen) != network.MaxClientChanges || sequence != network.MaxClientChanges {
		t.Fatal("lost part of the client directory")
	}
}

// TestOldSurveyIsNotAnswered repeats a survey as a neighbour could.
func TestOldSurveyIsNotAnswered(t *testing.T) {
	root := network.PublicID(key(1))
	n, other := rootedNode(t, 2, root), rootedNode(t, 3)
	pair(t, other, n, nil)
	now := time.Now()
	request, err := network.SignSurvey(key(1), network.Survey{Enc: other.surveyKey.Public(), Issued: now.UnixMilli()}, now)
	if err != nil {
		t.Fatal(err)
	}
	asker := other.peer(n.id)
	var once sync.Once
	for range 5 {
		asker.post("survey", wire.NewRequestID(), surveyBody{Req: request, Hops: 3})
		once.Do(func() { time.Sleep(50 * time.Millisecond) })
	}
	waitFor(t, "all surveys arrive", func() bool { return n.counters.copy()["received.survey"] == 5 })
	time.Sleep(100 * time.Millisecond)
	if got := n.counters.copy()["sent.report"]; got != 1 {
		t.Errorf("%d answers to one survey", got)
	}
}
