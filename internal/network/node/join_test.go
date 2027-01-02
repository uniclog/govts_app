package node

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// localServer returns a node that knows its own port, as a real server does.
// With open false the port in its record does not answer.
func localServer(t *testing.T, n byte, open bool, relays ...network.Relay) (*Node, *httptest.Server, network.Relay) {
	t.Helper()
	var node *Node
	server := listen(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { node.ServeHTTP(w, r) }))
	addr := netip.MustParseAddrPort(addrOf(server))
	port := addr.Port()
	if !open {
		port = 1
	}
	node, err := New(Config{Key: key(n), Relays: relays, Port: port, AllowLocal: true, KnownPath: filepath.Join(t.TempDir(), "known.json")})
	if err != nil {
		t.Fatal(err)
	}
	node.timing = fast
	node.limits.announcesPerHour = 1000 // all are in one subnet here
	node.limits.listsPerMinute = 10000
	t.Cleanup(node.Close)
	return node, server, network.Relay{Addr: addr.String(), ID: node.id}
}

func loadKnown(path string, allowed func(netip.Addr) bool, now time.Time) (*known, error) {
	k := &known{path: path, allowed: allowed, servers: map[network.ID]*knownServer{}}
	return k, k.load(now)
}

func knows(n *Node, id network.ID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.known.servers[id] != nil
}

func isReachable(n *Node) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.own.Reachable()
}

func TestNewcomersFindNeighboursThroughOneRelay(t *testing.T) {
	first, _, relay := localServer(t, 1, true)
	first.Start()
	nodes := []*Node{first}
	for i := range 7 {
		n, _, _ := localServer(t, byte(i+2), true, relay)
		n.Start()
		nodes = append(nodes, n)
	}
	for _, n := range nodes {
		waitFor(t, "four neighbours", func() bool { return len(n.Peers()) >= wantedNeighbours })
		waitFor(t, "a confirmed address", func() bool { return isReachable(n) })
	}
	// One server stops for good; whoever lost it finds another.
	nodes[3].Close()
	for i, n := range nodes {
		if i != 3 {
			waitFor(t, "neighbours after a loss", func() bool {
				peers := n.Peers()
				return len(peers) >= wantedNeighbours && !slices.Contains(peers, nodes[3].id)
			})
		}
	}
}

// TestFirstServerLearnsItsAddress covers a server that never connects to
// anyone itself, as the first one of a network.
func TestFirstServerLearnsItsAddress(t *testing.T) {
	first, _, relay := localServer(t, 1, true)
	n, _, _ := localServer(t, 2, true)
	if _, err := n.connect(t.Context(), relay, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first server is reachable and known", func() bool { return isReachable(first) && knows(n, first.id) })
}

func TestStrangersDoNotChangeTheAddress(t *testing.T) {
	n := newNode(t, 1)
	right, wrong := netip.MustParseAddrPort("8.8.8.8:1"), netip.MustParseAddrPort("9.9.9.9:1")
	now := time.Now()
	for i := range 20 {
		n.confirmations[network.ID{byte(i), 1}] = confirmation{addr: wrong, ok: true, at: now}
	}
	if got := n.confirmedAddrs(now); !slices.Equal(got, []netip.AddrPort{wrong}) {
		t.Errorf("only strangers: %v", got)
	}
	n.confirmations[network.ID{1, 2}] = confirmation{addr: right, ok: true, at: now, chosen: true}
	for range 20 { // the order of a map changes
		if got := n.confirmedAddrs(now); !slices.Equal(got, []netip.AddrPort{right}) {
			t.Fatalf("with a server we chose: %v", got)
		}
	}
	n.confirmations[network.ID{1, 2}] = confirmation{addr: right, at: now, chosen: true}
	if got := n.confirmedAddrs(now); len(got) != 0 {
		t.Errorf("a server we chose cannot reach us, but we claim %v", got)
	}
	if n.confirmedAddrs(now.Add(confirmationFor + time.Second)); len(n.confirmations) != 0 {
		t.Error("old confirmations are kept")
	}
}

func TestVoiceAddressNeedsSeparateConfirmation(t *testing.T) {
	n := newNode(t, 1)
	n.voicePort = 9011
	https := netip.MustParseAddrPort("8.8.8.8:9002")
	peer := network.ID{1}
	n.confirmations[peer] = confirmation{addr: https, at: time.Now(), ok: true, chosen: true}
	n.refreshOwn()
	if len(n.own.Voice) != 0 {
		t.Fatal("HTTPS availability was used as UDP confirmation")
	}
	n.confirmations[peer] = confirmation{addr: https, at: time.Now(), ok: true, chosen: true, voice: true}
	n.refreshOwn()
	record, err := network.OpenServer(n.ownSigned, time.Now())
	if err != nil || !slices.Equal(record.Voice, []netip.AddrPort{netip.MustParseAddrPort("8.8.8.8:9011")}) {
		t.Fatalf("signed voice address: %v %v", record.Voice, err)
	}
	n.confirmations[peer] = confirmation{addr: https, at: time.Now().Add(-2 * confirmationFor), ok: true, chosen: true, voice: true}
	n.refreshOwn()
	if len(n.own.Voice) != 0 {
		t.Fatal("stale UDP address advertised")
	}
}

func TestServerWithAClosedPort(t *testing.T) {
	relay, _, address := localServer(t, 1, true)
	grey, server, _ := localServer(t, 2, false, address)
	grey.Start()
	waitFor(t, "the address was checked", func() bool { return strings.Contains(grey.Status(), "allow incoming TCP port") })
	if isReachable(grey) || knows(relay, grey.id) {
		t.Error("a server with a closed port is offered to others")
	}
	if !connected(grey, relay) {
		t.Error("it lost its neighbour")
	}
	// The owner opens the port.
	grey.port = netip.MustParseAddrPort(addrOf(server)).Port()
	grey.announceAll()
	waitFor(t, "it is reachable", func() bool { return isReachable(grey) && knows(relay, grey.id) })
}

// TestAddressIsCheckedOnlyWhereTheRequestCameFrom shows that nobody can make
// a server knock on someone else's address.
func TestAddressIsCheckedOnlyWhereTheRequestCameFrom(t *testing.T) {
	var knocked atomic.Bool
	victim := listen(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { knocked.Store(true) }))
	port := netip.MustParseAddrPort(addrOf(victim)).Port()
	relay, _, address := localServer(t, 1, true)
	liar := newNode(t, 2)
	p, err := liar.connect(t.Context(), address, true)
	if err != nil {
		t.Fatal(err)
	}
	announce := func(addr netip.AddrPort) error {
		signed, _, err := liar.ownRecord([]netip.AddrPort{addr})
		if err != nil {
			t.Fatal(err)
		}
		_, err = call[struct{}](t.Context(), liar, p, "announce", announceBody{Record: signed}, "announced")
		return err
	}
	var refused *refusal
	if err := announce(netip.AddrPortFrom(netip.MustParseAddr("127.0.0.2"), port)); !errors.As(err, &refused) || refused.Code != codeUnreachable || knocked.Load() {
		t.Errorf("another address: %v, connected = %v", err, knocked.Load())
	}
	// At its own IP another server answers, without the liar's key.
	other, _, _ := localServer(t, 3, true)
	if err := announce(netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), other.port)); !errors.As(err, &refused) || refused.Code != codeUnreachable {
		t.Errorf("another server's port: %v", err)
	}
	// A record of another server is refused as well.
	if _, err := call[struct{}](t.Context(), liar, p, "announce", announceBody{Record: relay.ownSigned}, "announced"); !errors.As(err, &refused) || refused.Code != codeRefused {
		t.Errorf("someone else's record: %v", err)
	}
	relay.allowLocal = false
	if err := announce(netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), port)); err == nil || knocked.Load() {
		t.Error("connected to a private address")
	}
}

func TestAnnouncesAreLimited(t *testing.T) {
	relay, _, address := localServer(t, 1, true)
	relay.limits.announcesPerHour = 2
	n, _, _ := localServer(t, 2, true)
	p, err := n.connect(t.Context(), address, true)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first announce", func() bool { return isReachable(n) })
	codes := []string{}
	for range 3 {
		signed, _, _ := n.ownRecord([]netip.AddrPort{netip.AddrPortFrom(p.ip, n.port)})
		_, err := call[struct{}](t.Context(), n, p, "announce", announceBody{Record: signed}, "announced")
		var refused *refusal
		if errors.As(err, &refused) {
			codes = append(codes, refused.Code)
		}
	}
	if !slices.Equal(codes, []string{codeRate, codeRate}) {
		t.Errorf("refusals: %v", codes)
	}
}

func TestFullServerStillHelpsToJoin(t *testing.T) {
	full, _, address := localServer(t, 1, true)
	full.limits.neighbours = 0
	third, _, _ := localServer(t, 3, true)
	if _, err := third.connect(t.Context(), address, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the third is known", func() bool { return knows(full, third.id) })
	waitFor(t, "a connection without a purpose is closed", func() bool { return len(third.Peers()) == 0 })
	newcomer := newNode(t, 2)
	newcomer.allowLocal = true
	p, err := newcomer.connect(t.Context(), address, true)
	if err != nil || p.neighbour {
		t.Fatalf("neighbour = %v: %v", p != nil && p.neighbour, err)
	}
	waitFor(t, "it learned about the third", func() bool { return knows(newcomer, third.id) })
	waitFor(t, "a relay given by hand stays connected", func() bool { return newcomer.peer(full.id) != nil })
	// A search does not go through such a connection.
	if _, err := resolve(t, newcomer, chatKeys(t, 1).ID(), false); !errors.Is(err, ErrOffline) {
		t.Errorf("search: %v", err)
	}
}

func signedServer(t *testing.T, n byte, version int64, addrs ...string) (network.Server, network.Signed) {
	t.Helper()
	now := time.Now()
	record := network.Server{Roles: []network.Role{network.RoleRelay}, Version: version, Issued: now.UnixMilli(), Expires: now.Add(network.ServerTTL).UnixMilli()}
	for _, addr := range addrs {
		record.Addrs = append(record.Addrs, netip.MustParseAddrPort(addr))
	}
	signed, err := network.SignServer(key(n), record, now)
	if err != nil {
		t.Fatal(err)
	}
	record.ID = network.PublicID(key(n))
	return record, signed
}

func TestListsOfServersAreChecked(t *testing.T) {
	_, private := signedServer(t, 5, 1, "192.168.1.1:9002")
	_, public := signedServer(t, 6, 1, "8.8.8.8:9002")
	_, forged := signedServer(t, 7, 1, "8.8.4.4:9002")
	forged.Sig = public.Sig
	ask := func(servers ...network.Signed) (*Node, network.ID) {
		liar := listen(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := wire.Accept(w, r)
			if err != nil {
				return
			}
			defer conn.Drop()
			fake := &Node{key: key(2), id: network.PublicID(key(2)), versions: []int{1}, limits: defaultLimits, banned: newLRU[network.ID, struct{}](1)}
			if _, _, err := fake.welcome(r.Context(), conn, netip.MustParseAddr("127.0.0.1")); err != nil {
				return
			}
			for {
				frame, err := conn.Receive(r.Context())
				if err != nil {
					return
				}
				if frame.Type == "peers" {
					_ = conn.Send(r.Context(), "peers_list", frame.Request(), peersListBody{Servers: servers})
				}
			}
		}))
		n := newNode(t, 1)
		if _, err := n.connect(t.Context(), network.Relay{Addr: addrOf(liar), ID: network.PublicID(key(2))}, true); err != nil {
			t.Fatal(err)
		}
		return n, network.PublicID(key(2))
	}
	n, liar := ask(private, public)
	waitFor(t, "the public server is known", func() bool { return knows(n, network.PublicID(key(6))) })
	if knows(n, network.PublicID(key(5))) || n.isBanned(liar) {
		t.Error("a private address was taken from a stranger's list")
	}
	n, liar = ask(public, forged)
	waitFor(t, "a forger is banned", func() bool { return n.isBanned(liar) && n.peer(liar) == nil })
}

func TestIsPublic(t *testing.T) {
	for text, want := range map[string]bool{
		"8.8.8.8": true, "2a00:1450:4001::1": true,
		"127.0.0.1": false, "10.1.1.1": false, "192.168.0.1": false, "172.16.0.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "224.0.0.1": false, "255.255.255.255": false, "203.0.113.1": false,
		"::1": false, "::": false, "fe80::1": false, "fd00::1": false, "ff02::1": false,
		// Each of these carries an IPv4 address inside.
		"::ffff:127.0.0.1": false, "64:ff9b::7f00:1": false, "2002:7f00:1::": false,
	} {
		if got := network.IsPublic(netip.MustParseAddr(text)); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
	if network.IsPublic(netip.Addr{}) {
		t.Error("an empty address is public")
	}
}

func chosenCount(n *Node, now time.Time) int {
	chosen, _ := n.chooseNeighbours(now)
	return len(chosen)
}

func TestNoMoreThanTwoNeighboursInASubnet(t *testing.T) {
	n := newNode(t, 1)
	now := time.Now()
	for i := range 20 {
		record, signed := signedServer(t, byte(i+2), 1, netip.AddrPortFrom(netip.AddrFrom4([4]byte{8, 8, 8, byte(i)}), 9002).String())
		n.known.learn(record, signed, now)
	}
	if got := chosenCount(n, now); got != maxPerSubnet {
		t.Errorf("chose %d servers of one subnet", got)
	}
	for i := range 5 {
		record, signed := signedServer(t, byte(i+50), 1, netip.AddrPortFrom(netip.AddrFrom4([4]byte{9, 9, byte(i), 9}), 9002).String())
		n.known.learn(record, signed, now)
	}
	if got := chosenCount(n, now); got != wantedNeighbours {
		t.Errorf("chose %d servers", got)
	}
}

func TestKnownServersSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "known.json")
	now := time.Now()
	k, err := loadKnown(path, network.IsPublic, now)
	if err != nil {
		t.Fatal(err)
	}
	record, signed := signedServer(t, 1, 5, "8.8.8.8:9002")
	k.learn(record, signed, now)
	k.proved(record.ID, now.Add(-trustAfter))
	if err := saveFile(path, k.encode()); err != nil {
		t.Fatal(err)
	}
	if k.encode() != nil {
		t.Error("an unchanged list would be written again")
	}
	k, err = loadKnown(path, network.IsPublic, now)
	if err != nil || len(k.servers) != 1 || !k.trusted(record.ID, now) || k.servers[record.ID].version != 5 {
		t.Fatalf("loaded %+v: %v", k, err)
	}
	// After two days the record has expired, but the address still helps.
	later := now.Add(48 * time.Hour)
	k, _ = loadKnown(path, network.IsPublic, later)
	if _, valid := k.record(record.ID, later); len(k.servers) != 1 || valid || len(k.sample(10, 1<<20, network.ID{}, later)) != 0 {
		t.Error("an expired record is passed on, or its address was lost")
	}
	if k, _ = loadKnown(path, network.IsPublic, now.Add(forgetAfter+time.Hour)); len(k.servers) != 0 {
		t.Error("a server nobody has seen for a month is kept")
	}
	if err := os.WriteFile(path, []byte("[{"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := New(Config{Key: key(1), KnownPath: path})
	if err != nil {
		t.Fatalf("a damaged list stops the server: %v", err)
	}
	n.Close()
}

func TestKnownServersAreLimited(t *testing.T) {
	now := time.Now()
	k, _ := loadKnown("", network.IsPublic, now)
	proven, signed := signedServer(t, 1, 1, "8.8.8.8:9002")
	k.learn(proven, signed, now.Add(-time.Hour))
	k.proved(proven.ID, now.Add(-time.Hour))
	for i := range maxKnown + 50 {
		record := proven
		record.ID = network.ID{byte(i), byte(i >> 8), 1}
		k.learn(record, signed, now)
	}
	if len(k.servers) != maxKnown || k.servers[proven.ID] == nil {
		t.Errorf("%d servers, the proven one is kept: %v", len(k.servers), k.servers[proven.ID] != nil)
	}
	// An older record changes nothing; a newer one without an address removes.
	older := proven
	older.Version, older.Addrs = 0, nil
	k.learn(older, signed, now)
	if k.servers[proven.ID] == nil {
		t.Error("an old record removed the server")
	}
	older.Version = 2
	k.learn(older, signed, now)
	if k.servers[proven.ID] != nil {
		t.Error("a server that became unreachable is kept")
	}
}

func TestPausesGrow(t *testing.T) {
	now := time.Now()
	k, _ := loadKnown("", network.IsPublic, now)
	record, signed := signedServer(t, 1, 1, "8.8.8.8:9002")
	k.learn(record, signed, now)
	last := time.Duration(0)
	for range 40 {
		k.postpone(record.ID, now, time.Second)
		pause := k.servers[record.ID].retryAt.Sub(now)
		if pause < last || pause > maxBackoff*6/5+time.Second {
			t.Fatalf("a pause of %s after %s", pause, last)
		}
		last = pause
	}
	if last < maxBackoff {
		t.Errorf("the longest pause is %s", last)
	}
}

func TestLongRecordsDoNotOverflowTheList(t *testing.T) {
	now := time.Now()
	k, _ := loadKnown("", network.IsPublic, now)
	record, signed := signedServer(t, 1, 1, "8.8.8.8:9002")
	signed.Body = append(signed.Body, []byte(strings.Repeat(" ", network.MaxRecordBody-len(signed.Body)))...)
	for i := range 100 {
		record.ID = network.ID{byte(i), 1}
		k.learn(record, signed, now)
	}
	data, err := json.Marshal(peersListBody{Servers: k.sample(maxPeersList, maxPeersListBytes, network.ID{}, now)})
	if err != nil || len(data) > wire.MaxFrame-8*1024 || len(data) < 8*1024 {
		t.Errorf("a list of %d bytes: %v", len(data), err)
	}
}

func TestTableForgets(t *testing.T) {
	now := time.Now()
	table := newLRU[int, string](3)
	for i := range 3 {
		table.put(i, "x", now.Add(time.Minute))
	}
	table.get(0, now) // now 1 is the one not used for the longest time
	table.put(3, "x", now.Add(time.Minute))
	if _, ok := table.get(1, now); ok || table.len() != 3 {
		t.Error("the wrong entry was dropped")
	}
	if _, ok := table.get(0, now); !ok {
		t.Error("a used entry was dropped")
	}
	if _, ok := table.get(0, now.Add(time.Minute)); ok {
		t.Error("an expired entry was returned")
	}
	table.put(4, "y", now.Add(time.Hour))
	table.deleteIf(now.Add(2*time.Minute), nil)
	if table.len() != 1 {
		t.Errorf("%d entries after the cleaning", table.len())
	}
	table.deleteIf(now, func(v string) bool { return v == "y" })
	if table.len() != 0 {
		t.Error("a matching entry is kept")
	}
}

// TestFullListOfRequests shows that a request ID is never dropped early:
// otherwise its repetition would pass as a new request.
func TestFullListOfRequests(t *testing.T) {
	n := newNode(t, 1)
	now := time.Now()
	first := wire.RequestID{1}
	n.mu.Lock()
	defer n.mu.Unlock()
	for i := range maxFinds {
		if !n.rememberFind(wire.RequestID{1, byte(i), byte(i >> 8), byte(i >> 16)}, &find{}, now) {
			t.Fatalf("request %d was refused", i)
		}
	}
	if n.rememberFind(wire.RequestID{2}, &find{}, now) || n.rememberFind(first, &find{}, now) {
		t.Error("a request was accepted into a full list")
	}
	if !n.rememberFind(wire.RequestID{2}, &find{}, now.Add(n.timing.remember)) || len(n.finds) != 1 || len(n.findQueue) != 1 {
		t.Error("old requests are kept")
	}
}
