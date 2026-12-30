package panel

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

type fake struct{ report network.Report }

func (f fake) PanelSurvey(_ context.Context, _ int64, _ map[network.ID]int64, collect func(network.Report)) error {
	collect(f.report)
	return context.Canceled
}

func report(id byte, started int64, puts int64, links ...byte) network.Report {
	r := network.Report{ID: network.ID{id}, Started: started, Total: map[string]int64{"sent.put": puts}, Now: map[string]int64{"mail.stored": 2}}
	for _, l := range links {
		r.Links = append(r.Links, network.Link{To: network.ID{l}, Neighbour: true})
	}
	r.Trees = []network.TreePlace{{Root: network.ID{1}, Path: []network.ID{{1}, {links[0]}, {id}}}}
	return r
}

func kinds(events []Event) []string {
	var result []string
	for _, e := range events {
		result = append(result, e.Kind)
	}
	slices.Sort(result)
	return result
}

func TestChangesBecomeEvents(t *testing.T) {
	p := New(fake{}, Config{})
	now := time.Now()
	p.update([]network.Report{report(2, 1, 10, 3), report(3, 1, 0, 2)}, false, now)
	if len(p.events) != 0 {
		t.Errorf("the first picture is a change: %v", kinds(p.events))
	}
	now = now.Add(time.Minute)
	p.update([]network.Report{report(2, 1, 40, 4), report(3, 1, 0, 4), report(4, 1, 5, 2, 3)}, false, now)
	want := []string{"link_lost", "link_new", "link_new", "parent_changed", "parent_changed", "server_new"}
	if got := kinds(p.events); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	values := p.samples[1].Values
	if values["sent.put"] != 30 || values["mail.stored"] != 6 || values["network.links"] != 2 {
		t.Errorf("metrics %v", values)
	}
	p.events = nil
	for range missedRounds {
		p.update([]network.Report{report(2, 9, 3, 4), report(4, 1, 5, 2, 3)}, false, now)
	}
	// 4 still says that it is connected with 3.
	if got := kinds(p.events); !slices.Equal(got, []string{"server_lost", "server_restarted"}) {
		t.Errorf("got %v", got)
	}
}

func TestPartialReportsDoNotInventLinkChanges(t *testing.T) {
	p := New(fake{}, Config{})
	now := time.Now()
	local, remote := report(1, 1, 0, 2), report(2, 1, 0, 1)
	local.Links = nil
	p.update([]network.Report{local, remote}, false, now)
	partial := remote
	partial.Cut, partial.Links = true, nil
	p.update([]network.Report{local, partial}, false, now.Add(time.Minute))
	p.update([]network.Report{local, remote}, false, now.Add(2*time.Minute))
	if len(p.events) != 0 {
		t.Fatalf("partial report caused false events: %v", kinds(p.events))
	}
	remote.Links = nil
	p.update([]network.Report{local, remote}, false, now.Add(3*time.Minute))
	if got := kinds(p.events); !slices.Equal(got, []string{"link_lost"}) {
		t.Fatalf("real link loss: %v", got)
	}
}

func TestRatesUseTimeSinceLastServerReply(t *testing.T) {
	p := New(fake{}, Config{})
	now := time.Now()
	local, remote := report(1, 1, 0, 2), report(2, 1, 10, 1)
	p.update([]network.Report{local, remote}, false, now)
	p.update([]network.Report{local}, false, now.Add(time.Minute))
	remote = report(2, 1, 70, 1)
	p.update([]network.Report{local, remote}, false, now.Add(2*time.Minute))
	if rate := p.samples[2].Values["sent.put"]; rate != 30 {
		t.Fatalf("got %v messages per minute, want 30", rate)
	}
}

func TestPanelIsLocal(t *testing.T) {
	for _, address := range []string{"0.0.0.0:0", "192.0.2.1:80", ":9100", "example.com:80"} {
		if l, err := Listen(address); err == nil {
			l.Close()
			t.Errorf("listens on %s", address)
		}
	}
	handler := New(fake{}, Config{}).Handler()
	for host, want := range map[string]int{"127.0.0.1:9100": 200, "localhost:9100": 200, "[::1]:9100": 200, "evil.example:9100": 403, "127.0.0.1.evil.example": 403} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Host = host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: status %d, want %d", host, w.Code, want)
		}
	}
}

func TestClientJournalAndMissingReports(t *testing.T) {
	p := New(fake{}, Config{})
	now := time.Now()
	local, remote := report(1, 1, 0, 2), report(2, 1, 0, 1)
	key := network.ID{3}
	remote.Survey = 10
	remote.Clients = &network.ClientChanges{
		Full: true, Changes: []network.ClientStatus{{Key: key, Until: now.Add(time.Hour).UnixMilli()}},
		Events: []network.SessionEvent{{Key: key, Sequence: 1, Time: now.UnixMilli(), Online: true}},
	}
	p.update([]network.Report{local, remote}, false, now)
	if p.clientEvents[0].Observed != now.UnixMilli() {
		t.Fatal("client events must be visible at receipt time")
	}
	p.update([]network.Report{local}, false, now.Add(time.Minute))
	if got := kinds(p.clientEvents); !slices.Equal(got, []string{"client_joined"}) {
		t.Fatalf("unexpected events %v", got)
	}
	remote.Survey = 20
	remote.Clients = &network.ClientChanges{Base: 10, Events: []network.SessionEvent{
		{Key: key, Sequence: 1, Time: now.UnixMilli(), Online: true},
		{Key: key, Sequence: 2, Time: now.Add(time.Second).UnixMilli()},
	}}
	p.update([]network.Report{local, remote}, false, now.Add(2*time.Minute))
	if got := kinds(p.clientEvents); !slices.Equal(got, []string{"client_joined", "client_left"}) {
		t.Fatalf("unexpected events %v", got)
	}
	if p.servers[remote.ID].Clients[key].Until == 0 {
		t.Fatal("lost the unchanged mailbox")
	}
	remote.Survey = 30
	remote.Clients = &network.ClientChanges{Base: 25}
	p.update([]network.Report{local, remote}, false, now.Add(3*time.Minute))
	if _, resume := p.cursors(); resume[remote.ID] != 2 {
		t.Fatal("a missing base must request a fresh directory")
	}
}

func TestClientEventsDoNotReplaceNetworkEvents(t *testing.T) {
	p := New(fake{}, Config{})
	now := time.Now()
	local := report(1, 1, 0, 2)
	p.update([]network.Report{local}, false, now)
	remote := report(2, 1, 0, 1)
	changes := &network.ClientChanges{Full: true}
	for i := range maxEvents + 1 {
		changes.Events = append(changes.Events, network.SessionEvent{Key: network.ID{3}, Sequence: int64(i + 1), Time: now.UnixMilli(), Online: i%2 == 0})
	}
	remote.Clients = changes
	p.update([]network.Report{local, remote}, false, now.Add(time.Minute))
	if got := kinds(p.events); !slices.Equal(got, []string{"server_new"}) {
		t.Fatalf("network events: %v", got)
	}
	if len(p.clientEvents) != maxEvents {
		t.Fatalf("%d client events", len(p.clientEvents))
	}
	if got := p.samples[1].Values["network.changes"]; got != 1 {
		t.Fatalf("%v network changes, want 1", got)
	}
}

func TestMissingServersDoNotRestartHealthyDirectories(t *testing.T) {
	p := New(fake{}, Config{})
	now := time.Now()
	local := report(1, 1, 0, 2)
	healthy := report(2, 1, 0, 1)
	healthy.Survey = 10
	healthy.Clients = &network.ClientChanges{Full: true}
	reports := []network.Report{local, healthy}
	for i := range network.MaxClientResets + 1 {
		r := report(byte(i+3), 1, 0, 1)
		r.Survey = 10
		r.Clients = &network.ClientChanges{Full: true}
		reports = append(reports, r)
	}
	p.update(reports, false, now)
	healthy.Survey = 20
	healthy.Clients = &network.ClientChanges{Base: 10}
	p.update([]network.Report{local, healthy}, false, now.Add(time.Minute))
	after, resume := p.cursors()
	if after != healthy.Survey || len(resume) != network.MaxClientResets {
		t.Fatalf("wrong cursor: after=%d, resume=%d", after, len(resume))
	}
	if _, ok := resume[healthy.ID]; ok {
		t.Fatal("requested an unnecessary full directory")
	}
}

func TestSharedSurveyControl(t *testing.T) {
	p := New(fake{}, Config{})
	handler := p.Handler()
	request := func(mode, site string) int {
		r := httptest.NewRequest(http.MethodPost, "http://localhost/control?mode="+mode, nil)
		r.RemoteAddr = "127.0.0.1:32100"
		r.Header.Set("X-Sonoryx-Panel", "1")
		r.Header.Set("Sec-Fetch-Site", site)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	now := time.Now()
	if request("manual", "cross-site") != http.StatusForbidden || p.control.Mode != "economy" {
		t.Fatal("accepted a cross-site command")
	}
	if request("manual", "same-origin") != http.StatusNoContent || p.wait(now, now.Add(time.Minute)) <= 0 {
		t.Fatal("manual mode should pause polling")
	}
	request("refresh", "same-origin")
	if p.wait(now, now.Add(time.Minute)) > 0 {
		t.Fatal("manual refresh did not wake the survey")
	}
	p.control.Pending = false
	request("observe", "same-origin")
	if p.wait(now, now.Add(time.Second)) >= time.Minute {
		t.Fatal("observation did not shorten the interval")
	}
	p.wait(now, now.Add(6*time.Minute))
	if p.control.Mode != "economy" {
		t.Fatal("observation did not expire")
	}
}

func TestViewerGetsPictures(t *testing.T) {
	p := New(fake{report(2, 1, 1, 3)}, Config{Idle: 20 * time.Millisecond})
	listener, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- p.Serve(ctx, listener) }()
	response, err := http.Get("http://" + listener.Addr().String() + "/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := bufio.NewScanner(response.Body)
	lines.Buffer(nil, 1<<20)
	for got := 0; got < 3 && lines.Scan(); {
		data, ok := strings.CutPrefix(lines.Text(), "data: ")
		if !ok {
			continue
		}
		var seen picture
		if err := json.Unmarshal([]byte(data), &seen); err != nil {
			t.Fatal(err)
		}
		if seen.Time == 0 {
			continue
		}
		if len(seen.Servers) != 1 || !seen.Limited {
			t.Fatalf("got %s, %v", data, err)
		}
		got++
	}
	cancel()
	select {
	case err := <-stopped:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("an open page holds the server")
	}
}
