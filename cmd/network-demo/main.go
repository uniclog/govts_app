//go:build !ios

// Command network-demo runs a whole network in one process and shows it on the
// panel: servers stop and return, people write to each other. Nothing leaves
// this computer.
//
//	go run ./cmd/network-demo -servers 24
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"log"
	mathrand "math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
	"uniclog.io/sonoryx/internal/network/node"
	"uniclog.io/sonoryx/internal/network/panel"
)

func main() {
	servers := flag.Int("servers", 24, "how many servers to run")
	people := flag.Int("people", 8, "how many people write to each other")
	change := flag.Duration("change", 15*time.Second, "how often a server stops or returns; 0 never")
	address := flag.String("panel", "127.0.0.1:9100", "local address of the panel")
	flag.Parse()
	log.SetOutput(io.Discard) // dozens of servers write there
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *servers, *people, *change, *address); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// server can stop and return at the same address.
type server struct {
	config node.Config
	relay  network.Relay
	node   atomic.Pointer[node.Node]
}

func (s *server) start() error {
	started, err := node.New(s.config)
	if err != nil {
		return err
	}
	s.node.Store(started)
	started.Start()
	return nil
}

func (s *server) stop() {
	if old := s.node.Swap(nil); old != nil {
		old.Close()
	}
}

func run(ctx context.Context, count, people int, change time.Duration, address string) error {
	if count < 3 || count > 100 {
		return fmt.Errorf("-servers must be from 3 to 100")
	}
	listener, err := panel.Listen(address)
	if err != nil {
		return err
	}
	defer listener.Close()
	directory, err := os.MkdirTemp("", "sonoryx-demo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	var all []*server
	defer func() {
		var stopping sync.WaitGroup
		for _, s := range all {
			stopping.Go(s.stop)
		}
		stopping.Wait()
	}()
	for i := range count {
		s := &server{}
		site := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if current := s.node.Load(); current != nil {
				current.ServeHTTP(w, r)
				return
			}
			http.Error(w, "stopped", http.StatusServiceUnavailable)
		}))
		site.Config.ErrorLog = log.New(io.Discard, "", 0)
		site.StartTLS()
		defer site.Close()
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		addr := netip.MustParseAddrPort(site.Listener.Addr().String())
		s.relay = network.Relay{Addr: addr.String(), ID: network.PublicID(key)}
		s.config = node.Config{
			Key: key, Port: addr.Port(), Quick: true, AllowLocal: true, Discovery: true, Mailbox: true, Version: "demo",
			StorePath: filepath.Join(directory, fmt.Sprintf("%d.db", i)),
			Account:   func(context.Context, network.ID) (bool, bool, error) { return true, false, nil },
		}
		if i >= 2 && i%3 == 2 {
			s.config.Port = 0 // behind NAT: nobody can connect to it
		}
		if i > 0 {
			for { // not to one behind NAT
				if relay := all[mathrand.N(i)]; relay.config.Port != 0 {
					s.config.Relays = []network.Relay{relay.relay}
					break
				}
			}
		}
		all = append(all, s)
	}
	for _, s := range all {
		s.config.Roots = []network.ID{all[0].relay.ID, all[1].relay.ID}
		if err := s.start(); err != nil {
			return err
		}
	}
	var working sync.WaitGroup
	defer working.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	working.Go(func() { chat(ctx, directory, all, people) })
	if change > 0 {
		working.Go(func() { disturb(ctx, all, change) })
	}
	fmt.Printf("panel: http://%s\n", listener.Addr())
	return panel.New(all[0].node.Load(), panel.Config{Watched: time.Second}).Serve(ctx, listener)
}

func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

// disturb stops a server or returns one, but leaves the root with the panel.
func disturb(ctx context.Context, all []*server, every time.Duration) {
	var stopped []*server
	for pause(ctx, every) {
		if len(stopped) > 0 && (len(stopped) > len(all)/5 || mathrand.N(2) == 0) {
			if err := stopped[0].start(); err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			stopped = stopped[1:]
			continue
		}
		if s := all[1+mathrand.N(len(all)-1)]; s.node.Load() != nil {
			s.stop()
			stopped = append(stopped, s)
		}
	}
}

func chat(ctx context.Context, directory string, all []*server, people int) {
	var clients []*client.Client
	var ids []network.ID
	defer func() {
		for _, c := range clients {
			c.Close()
		}
	}()
	for i := range people {
		_, account, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return
		}
		person, err := client.Open(client.Config{
			Account: account, Path: filepath.Join(directory, fmt.Sprintf("person-%d.db", i)), AllowLocal: true, Pause: 200 * time.Millisecond,
		})
		if err != nil {
			log.Printf("person %d: %v", i, err)
			return
		}
		clients = append(clients, person)
		if err := person.AddServer(all[len(all)-1-i%len(all)].relay); err != nil {
			log.Printf("person %d: %v", i, err)
			return
		}
		ids = append(ids, person.ID())
	}
	for _, person := range clients {
		for _, id := range ids {
			if id != person.ID() {
				if err := person.AddContact(id, ""); err != nil {
					log.Printf("a friend was not added: %v", err)
				}
			}
		}
	}
	for people > 1 && pause(ctx, 700*time.Millisecond) {
		from := mathrand.N(people)
		_, _ = clients[from].Send(ids[(from+1+mathrand.N(people-1))%people], "hello")
	}
}
