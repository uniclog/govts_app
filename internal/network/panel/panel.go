// Package panel shows the owner of a root server how the network is connected
// and how it changes. It serves a page on this computer only and changes
// nothing in the network.
package panel

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

//go:embed web
var web embed.FS

const (
	maxServers = 2000
	maxEvents  = 1000
	maxSamples = 720
	// missedRounds without a report make a server lost.
	missedRounds = 3
	// forgetAfter is when a lost server leaves the map.
	forgetAfter = time.Hour
	maxViewers  = 16
)

// Source is the server the panel works in.
type Source interface {
	Report() network.Report
	// Survey collects the reports of the other servers until ctx ends.
	Survey(ctx context.Context, collect func(network.Report)) error
}

// Config sets the pauses between two pictures of the network. Zero values are
// replaced with usual ones.
type Config struct {
	// Watched is the pause while somebody looks. In a large network it grows.
	Watched time.Duration
	// Idle is the pause for the log of events while nobody does.
	Idle time.Duration
}

// Panel collects reports and shows them to the viewers.
type Panel struct {
	source Source
	config Config
	woken  chan struct{}

	mu      sync.Mutex
	servers map[network.ID]*server
	events  []Event
	samples []Sample
	limited bool // only this server is seen
	taken   time.Time
	viewers map[chan []byte]bool
}

type server struct {
	Report network.Report `json:"report"`
	// Seen is when the last report came.
	Seen   int64 `json:"seen"`
	Lost   bool  `json:"lost,omitempty"`
	missed int
}

// Event is a change in the network.
type Event struct {
	Time   int64      `json:"time"`
	Kind   string     `json:"kind"`
	Server network.ID `json:"server"`
	// Other is the other end of a link or the new parent, Before the old one.
	Other  *network.ID `json:"other,omitempty"`
	Before *network.ID `json:"before,omitempty"`
	Root   *network.ID `json:"root,omitempty"`
}

// Sample holds the metrics of the whole network at one moment. Rates are per
// minute.
type Sample struct {
	Time   int64              `json:"time"`
	Values map[string]float64 `json:"values"`
}

type picture struct {
	Self    network.ID `json:"self"`
	Time    int64      `json:"time"`
	Limited bool       `json:"limited"`
	Servers []*server  `json:"servers"`
	// Events and Samples are all of them in the first picture and only the new
	// ones after it.
	Events  []Event  `json:"events"`
	Samples []Sample `json:"samples"`
}

func New(source Source, config Config) *Panel {
	if config.Watched <= 0 {
		config.Watched = 3 * time.Second
	}
	if config.Idle <= 0 {
		config.Idle = time.Minute
	}
	return &Panel{source: source, config: config, woken: make(chan struct{}, 1), servers: map[network.ID]*server{}, viewers: map[chan []byte]bool{}}
}

// Run takes pictures of the network until ctx ends.
func (p *Panel) Run(ctx context.Context) {
	for ctx.Err() == nil {
		p.mu.Lock()
		pause := p.config.Idle
		if len(p.viewers) > 0 {
			// A hundred servers answer with half a megabyte.
			pause = p.config.Watched + time.Duration(len(p.servers))*50*time.Millisecond
		}
		p.mu.Unlock()
		collecting, cancel := context.WithTimeout(ctx, min(pause, 5*time.Second))
		started := time.Now()
		var reports []network.Report
		err := p.source.Survey(collecting, func(r network.Report) {
			if len(reports) < maxServers {
				reports = append(reports, r)
			}
		})
		cancel()
		if ctx.Err() != nil {
			return
		}
		p.update(append(reports, p.source.Report()), err != nil, time.Now())
		timer := time.NewTimer(pause - time.Since(started))
		select {
		case <-timer.C:
		case <-p.woken:
		case <-ctx.Done():
		}
		timer.Stop()
	}
}

// update compares the new reports with the old ones.
func (p *Panel) update(reports []network.Report, limited bool, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	first := p.taken.IsZero()
	minutes := now.Sub(p.taken).Minutes()
	p.taken, p.limited = now, limited
	var events []Event
	event := func(kind string, id network.ID, other, before, root *network.ID) {
		if !first { // the first picture is not a change
			events = append(events, Event{now.UnixMilli(), kind, id, other, before, root})
		}
	}
	values := map[string]float64{}
	came, before, after := map[network.ID]bool{}, map[pair]bool{}, map[pair]bool{}
	for id, s := range p.servers {
		if !s.Lost {
			addLinks(before, id, s.Report)
		}
	}
	for _, r := range reports {
		if came[r.ID] {
			continue
		}
		came[r.ID] = true
		old := p.servers[r.ID]
		switch {
		case old == nil:
			event("server_new", r.ID, nil, nil, nil)
		case old.Report.Started != r.Started:
			event("server_restarted", r.ID, nil, nil, nil)
		case old.Lost:
			event("server_back", r.ID, nil, nil, nil)
		}
		if old != nil {
			if was, is := len(old.Report.Addrs) > 0, len(r.Addrs) > 0; was != is {
				kind := "server_grey"
				if is {
					kind = "server_white"
				}
				event(kind, r.ID, nil, nil, nil)
			}
			for _, t := range r.Trees {
				if a, b := parentIn(old.Report, t.Root), parentIn(r, t.Root); t.Root != r.ID && (a == nil) != (b == nil) || a != nil && b != nil && *a != *b {
					event("parent_changed", r.ID, b, a, &t.Root)
				}
			}
			for name, total := range r.Total {
				grown := total
				if old.Report.Started == r.Started {
					grown -= old.Report.Total[name]
				}
				if minutes > 0 && grown >= 0 {
					values[name] += float64(grown) / minutes
				}
			}
		}
		for name, value := range r.Now {
			values[name] += float64(value)
		}
		p.servers[r.ID] = &server{Report: r, Seen: now.UnixMilli()}
	}
	online, grey, pings, pinged := 0, 0, int64(0), 0
	for id, s := range p.servers {
		if !came[id] {
			if s.missed++; s.missed == missedRounds {
				s.Lost = true
				event("server_lost", id, nil, nil, nil)
			}
			if now.Sub(time.UnixMilli(s.Seen)) > forgetAfter {
				delete(p.servers, id)
			}
		}
		if s.Lost {
			continue
		}
		online++
		if len(s.Report.Addrs) == 0 {
			grey++
		}
		addLinks(after, id, s.Report)
		for _, l := range s.Report.Links {
			if l.Ping > 0 {
				pings, pinged = pings+l.Ping, pinged+1
			}
		}
	}
	for link := range after {
		if !before[link] {
			event("link_new", link[0], &link[1], nil, nil)
		}
	}
	for link := range before {
		if !after[link] {
			event("link_lost", link[0], &link[1], nil, nil)
		}
	}
	values["network.servers"], values["network.grey"], values["network.links"] = float64(online), float64(grey), float64(len(after))
	if pinged > 0 {
		values["network.ping_ms"] = float64(pings) / float64(pinged) / 1000
	}
	if len(events) > 0 {
		values["network.changes"] = float64(len(events))
	}
	sample := Sample{now.UnixMilli(), values}
	p.events = last(append(p.events, events...), maxEvents)
	p.samples = last(append(p.samples, sample), maxSamples)
	if len(p.viewers) == 0 {
		return
	}
	data := p.picture(events, []Sample{sample})
	for viewer := range p.viewers {
		select {
		case viewer <- data:
		default:
			// It is too slow: it connects again and gets everything anew.
			delete(p.viewers, viewer)
			close(viewer)
		}
	}
}

func last[T any](items []T, count int) []T {
	if len(items) > count {
		return slices.Clone(items[len(items)-count:])
	}
	return items
}

// pair is a link without a direction.
type pair [2]network.ID

func addLinks(links map[pair]bool, id network.ID, r network.Report) {
	for _, l := range r.Links {
		if l.Visit {
			continue // it lives for minutes and is no part of the network
		}
		if slices.Compare(id[:], l.To[:]) < 0 {
			links[pair{id, l.To}] = true
		} else {
			links[pair{l.To, id}] = true
		}
	}
}

func parentIn(r network.Report, root network.ID) *network.ID {
	for _, t := range r.Trees {
		if t.Root == root && len(t.Path) > 1 {
			return &t.Path[len(t.Path)-2]
		}
	}
	return nil
}

func (p *Panel) picture(events []Event, samples []Sample) []byte {
	result := picture{Self: p.source.Report().ID, Time: p.taken.UnixMilli(), Limited: p.limited, Servers: []*server{}, Events: events, Samples: samples}
	for _, s := range p.servers {
		result.Servers = append(result.Servers, s)
	}
	slices.SortFunc(result.Servers, func(a, b *server) int { return slices.Compare(a.Report.ID[:], b.Report.ID[:]) })
	data, err := json.Marshal(result)
	if err != nil {
		return []byte("{}")
	}
	return data
}

// Handler serves the page and its events. It answers only when the browser
// has asked for a local address: otherwise any site could point its own name
// to this computer and read the panel.
func (p *Panel) Handler() http.Handler {
	files, err := fs.Sub(web, "web")
	if err != nil {
		panic(err) // the files are inside the program
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /events", p.stream)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localHost(r.Host) {
			http.Error(w, "open the panel by a local address", http.StatusForbidden)
			return
		}
		header := w.Header()
		header.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func localHost(host string) bool {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && ip.IsLoopback()
}

func (p *Panel) stream(w http.ResponseWriter, r *http.Request) {
	viewer := make(chan []byte, 4)
	p.mu.Lock()
	if len(p.viewers) >= maxViewers {
		p.mu.Unlock()
		http.Error(w, "too many viewers", http.StatusServiceUnavailable)
		return
	}
	p.viewers[viewer] = true
	if !p.taken.IsZero() {
		viewer <- p.picture(p.events, p.samples)
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.viewers, viewer)
	}()
	select { // do not wait for the end of an idle pause
	case p.woken <- struct{}{}:
	default:
	}
	w.Header().Set("Content-Type", "text/event-stream")
	control := http.NewResponseController(w)
	for {
		select {
		case data, ok := <-viewer:
			if !ok {
				return
			}
			_ = control.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			if control.Flush() != nil {
				return
			}
		case <-r.Context().Done():
			return
		}
	}
}

// Listen opens the address of the panel, which must be on this computer.
func Listen(address string) (net.Listener, error) {
	addr, err := netip.ParseAddrPort(address)
	if err != nil || !addr.Addr().IsLoopback() {
		return nil, errors.New("the panel needs a local address, such as 127.0.0.1:9100; from another computer use an SSH tunnel")
	}
	return net.Listen("tcp", address)
}

// Serve shows the panel until ctx ends.
func (p *Panel) Serve(ctx context.Context, listener net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	site := &http.Server{Handler: p.Handler(), ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	var running sync.WaitGroup
	running.Go(func() { p.Run(ctx) })
	running.Go(func() {
		<-ctx.Done()
		_ = site.Close()
	})
	err := site.Serve(listener)
	cancel()
	running.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
