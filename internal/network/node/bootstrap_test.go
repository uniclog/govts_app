package node

import (
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

// listed is a server that is given only the list of bootstraps, as one with
// the built-in list.
type listed struct {
	node  *Node
	relay network.Relay // with a DNS name
}

func newListed(t *testing.T, n byte, change func(*Config)) *listed {
	t.Helper()
	s := &listed{}
	server := listen(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.node.ServeHTTP(w, r) }))
	port := netip.MustParseAddrPort(addrOf(server)).Port()
	s.relay = network.Relay{Addr: strings.Replace(addrOf(server), "127.0.0.1", "localhost", 1), ID: network.PublicID(key(n))}
	config := Config{Key: key(n), Port: port, AllowLocal: true, Quick: true, KnownPath: filepath.Join(t.TempDir(), "known.json")}
	change(&config)
	var err error
	if s.node, err = New(config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.node.Close)
	return s
}

func registeredAt(n *Node, id network.ID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.registered[id]
}

func hasRole(n *Node, role network.Role) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.own.Has(role)
}

func TestNetworkGrowsFromTheList(t *testing.T) {
	var bootstraps []*listed
	var list []network.Relay
	var roots []network.ID
	for i := range 3 {
		b := newListed(t, byte(i+1), func(c *Config) { c.Bootstrap = true })
		bootstraps, list, roots = append(bootstraps, b), append(list, b.relay), append(roots, b.relay.ID)
	}
	for _, b := range bootstraps { // the list was not known when they were made
		b.node.bootstraps = list
		b.node.trees, _ = newTrees(roots)
		b.node.Start()
	}
	all := slices.Clone(bootstraps)
	join := func(n byte, relays ...network.Relay) *listed {
		s := newListed(t, n, func(c *Config) { c.Bootstraps, c.Roots, c.Relays = list, roots, relays })
		s.node.Start()
		return s
	}
	for i := range 5 {
		all = append(all, join(byte(i+10)))
	}
	for _, s := range all {
		waitFor(t, "neighbours", func() bool { return len(s.node.Peers()) >= wantedNeighbours })
		waitFor(t, "a place in the trees", func() bool { return inTrees(s.node) })
		for _, b := range bootstraps {
			if b != s {
				waitFor(t, "registration everywhere", func() bool { return registeredAt(s.node, b.relay.ID) && knows(b.node, s.relay.ID) })
			}
		}
	}
	for i, s := range all {
		if got := hasRole(s.node, network.RoleBootstrap); got != (i < 3) {
			t.Errorf("server %d has the bootstrap role: %v", i, got)
		}
	}
	// Any one of the list is enough to enter.
	bootstraps[0].node.Close()
	bootstraps[1].node.Close()
	late := join(20)
	waitFor(t, "neighbours of a late server", func() bool { return len(late.node.Peers()) >= wantedNeighbours })
	if registeredAt(late.node, bootstraps[0].relay.ID) || !strings.Contains(late.node.Status(), "not registered") {
		t.Error("a stopped bootstrap has registered a server")
	}
	// Without all of them the network stays, and a relay lets others in.
	bootstraps[2].node.Close()
	for _, s := range all[3:] {
		waitFor(t, "neighbours without bootstraps", func() bool { return len(s.node.Peers()) >= wantedNeighbours })
	}
	last := join(21, late.relay)
	waitFor(t, "neighbours through a relay", func() bool { return len(last.node.Peers()) >= wantedNeighbours })
}

// TestRegistrationIsNoNeighbourhood shows that bootstraps do not become the
// centre of the network.
func TestRegistrationIsNoNeighbourhood(t *testing.T) {
	b := newListed(t, 1, func(c *Config) { c.Bootstrap = true })
	s := newListed(t, 2, func(*Config) {})
	s.node.timing.register = time.Hour
	s.node.work(func() { s.node.register(b.relay) })
	waitFor(t, "registration", func() bool { return registeredAt(s.node, b.relay.ID) })
	waitFor(t, "the connection ends", func() bool { return len(s.node.Peers()) == 0 && len(b.node.Peers()) == 0 })
	if !knows(b.node, s.relay.ID) || !knows(s.node, b.relay.ID) || !isReachable(s.node) {
		t.Error("they have not learned of each other")
	}
	if err := s.node.CheckAddress(); err == nil {
		t.Error("the address was checked by nobody")
	}
}

// TestTwoServersMeetAtTheOnlyBootstrap is how the network begins.
func TestTwoServersMeetAtTheOnlyBootstrap(t *testing.T) {
	b := newListed(t, 1, func(c *Config) { c.Bootstrap, c.Roots = true, []network.ID{network.PublicID(key(1))} })
	b.node.Start()
	var others []*listed
	for i := range 2 {
		s := newListed(t, byte(i+2), func(c *Config) { c.Bootstraps, c.Roots = []network.Relay{b.relay}, []network.ID{b.relay.ID} })
		s.node.Start()
		others = append(others, s)
	}
	waitFor(t, "a connection between them", func() bool { return connected(others[0].node, others[1].node) })
	waitFor(t, "the root in the network", func() bool { return inTrees(others[0].node) && inTrees(others[1].node) })
}

func TestClosedPortIsExplained(t *testing.T) {
	b := newListed(t, 1, func(c *Config) { c.Bootstrap = true })
	s := newListed(t, 2, func(c *Config) { c.Port, c.Bootstrap = 1, true })
	if _, err := s.node.connect(t.Context(), b.relay, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "advice", func() bool { return strings.Contains(s.node.Status(), "allow incoming TCP port 1 ") })
	if text := s.node.Status(); !strings.Contains(text, "cannot be a bootstrap") || strings.Contains(text, "keeps messages") {
		t.Errorf("the advice is not about this server:\n%s", text)
	}
	if hasRole(s.node, network.RoleBootstrap) {
		t.Error("a bootstrap that nobody can reach")
	}
	s.node.port = netip.MustParseAddrPort(strings.Replace(s.relay.Addr, "localhost", "127.0.0.1", 1)).Port()
	if err := s.node.CheckAddress(); err != nil || !isReachable(s.node) || !hasRole(s.node, network.RoleBootstrap) {
		t.Errorf("after the port was opened: %v\n%s", err, s.node.Status())
	}
}

func TestBootstrapMakesRoom(t *testing.T) {
	now := time.Now()
	record, signed := signedServer(t, 1, 1, "8.8.8.8:9002")
	fill := func(bootstrap bool) *known {
		k := &known{allowed: network.IsPublic, servers: map[network.ID]*knownServer{}, bootstrap: bootstrap}
		for i := range k.limit() {
			id := network.ID{byte(i), byte(i >> 8), 1}
			k.servers[id] = &knownServer{ID: id, Addrs: record.Addrs, Proven: now, Seen: now, expires: now.Add(time.Hour)}
		}
		k.servers[network.ID{5, 0, 1}].expires = now.Add(-time.Hour)
		return k
	}
	for _, bootstrap := range []bool{false, true} {
		k := fill(bootstrap)
		k.learn(record, signed, now)
		if got := k.servers[record.ID] != nil; got != bootstrap || len(k.servers) != k.limit() {
			t.Errorf("bootstrap %v: took the server: %v, %d servers", bootstrap, got, len(k.servers))
		}
		if gone := k.servers[network.ID{5, 0, 1}] == nil; gone != bootstrap {
			t.Errorf("bootstrap %v: dropped the one that is gone: %v", bootstrap, gone)
		}
	}
}
