package node

import (
	"context"
	"errors"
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
