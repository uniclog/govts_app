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

func (f fake) Report() network.Report                                   { return f.report }
func (f fake) Survey(ctx context.Context, _ func(network.Report)) error { return context.Canceled }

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

func TestViewerGetsPictures(t *testing.T) {
	p := New(fake{report(2, 1, 1, 3)}, Config{Watched: 20 * time.Millisecond})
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
		if err := json.Unmarshal([]byte(data), &seen); err != nil || len(seen.Servers) != 1 || !seen.Limited {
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
