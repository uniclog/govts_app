package node

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

var fast = timing{
	handshake: 2 * time.Second, pingInterval: 50 * time.Millisecond, pingTimeout: 500 * time.Millisecond,
	retryMin: 20 * time.Millisecond, retryMax: 100 * time.Millisecond,
	tick: 20 * time.Millisecond, askShort: 50 * time.Millisecond, search: 500 * time.Millisecond, settle: 50 * time.Millisecond, remember: 2 * time.Second,
	treeSearch: 500 * time.Millisecond, treeRenew: 5 * time.Second, treeStale: 15 * time.Second, treeWait: 100 * time.Millisecond, treeGap: 10 * time.Millisecond,
	missing: time.Minute, put: 2 * time.Second, visit: time.Second, visitIdle: time.Minute, unreachable: time.Minute,
	resend: []time.Duration{100 * time.Millisecond},
}

func key(n byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{n}, ed25519.SeedSize))
}

// newNode returns a node that nobody can reach yet.
func newNode(t *testing.T, n byte, relays ...network.Relay) *Node {
	t.Helper()
	node, err := New(Config{Key: key(n), Relays: relays})
	if err != nil {
		t.Fatal(err)
	}
	node.timing = fast
	t.Cleanup(node.Close)
	return node
}

func listen(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.EnableHTTP2 = true // as http.Server does with ServeTLS
	server.Config.ErrorLog = nil
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

func addrOf(server *httptest.Server) string { return server.Listener.Addr().String() }

// newServer returns a node that listens, and how to reach it.
func newServer(t *testing.T, n byte) (*Node, network.Relay) {
	t.Helper()
	node := newNode(t, n)
	server := listen(t, node)
	return node, network.Relay{Addr: addrOf(server), ID: node.ID()}
}

func waitFor(t *testing.T, what string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func connected(a, b *Node) bool { return a.peer(b.ID()) != nil && b.peer(a.ID()) != nil }

func TestServersProveTheirKeysToEachOther(t *testing.T) {
	a := newNode(t, 1)
	b, relay := newServer(t, 2)
	if _, err := a.connect(t.Context(), relay, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both sides see each other", func() bool { return connected(a, b) })
	if peers := b.Peers(); len(peers) != 1 || peers[0] != a.ID() {
		t.Errorf("b sees %v", peers)
	}
	// Several pings pass; an idle connection must survive them.
	time.Sleep(5 * fast.pingInterval)
	if !connected(a, b) {
		t.Error("the idle connection was closed")
	}
}

func TestGreetingTellsTheOutsideAddress(t *testing.T) {
	a := newNode(t, 1)
	_, relay := newServer(t, 2)
	conn, err := wire.Dial(t.Context(), relay.Addr, wire.ServerPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Drop()
	if hello, err := a.greet(t.Context(), conn, relay.ID, false); err != nil || hello.ip != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("seen at %v: %v", hello.ip, err)
	}
}

func TestUnexpectedKeyIsRefused(t *testing.T) {
	a := newNode(t, 1)
	b, relay := newServer(t, 2)
	relay.ID = network.PublicID(key(3))
	if _, err := a.connect(t.Context(), relay, true); err == nil || !strings.Contains(err.Error(), "another server") {
		t.Errorf("connected to a server with another key: %v", err)
	}
	if len(a.Peers())+len(b.Peers()) != 0 {
		t.Error("a refused server is among the peers")
	}
}

// TestManInTheMiddle passes every message on unchanged between two TLS
// connections, as someone who answers at B's address can.
func TestManInTheMiddle(t *testing.T) {
	a := newNode(t, 1)
	b, relay := newServer(t, 2)
	var forwarded atomic.Int32
	middle := listen(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		victim, err := wire.Accept(w, r)
		if err != nil {
			return
		}
		defer victim.Drop()
		target, err := wire.Dial(r.Context(), relay.Addr, wire.ServerPath)
		if err != nil {
			return
		}
		defer target.Drop()
		pass := func(from, to *wire.Conn) {
			for {
				frame, err := from.Receive(context.Background())
				if err != nil {
					from.Drop()
					to.Drop()
					return
				}
				forwarded.Add(1)
				_ = to.Send(context.Background(), frame.Type, frame.Request(), frame.Body)
			}
		}
		go pass(target, victim)
		pass(victim, target)
	}))
	_, err := a.connect(t.Context(), network.Relay{Addr: addrOf(middle), ID: b.ID()}, true)
	if err == nil || !strings.Contains(err.Error(), "did not prove its key") {
		t.Errorf("connected through a server in the middle: %v", err)
	}
	if forwarded.Load() < 2 {
		t.Error("the test did not get as far as the signature")
	}
	if len(a.Peers())+len(b.Peers()) != 0 {
		t.Error("the connection through the middle is among the peers")
	}
}

// TestStolenSignatureIsRefused shows that a client cannot take part under
// a key it does not have, even with that key's signature from elsewhere.
func TestStolenSignatureIsRefused(t *testing.T) {
	b, relay := newServer(t, 2)
	victim := key(1)
	id := network.PublicID(victim)
	for name, sign := range map[string]func(binding []byte) []byte{
		"signature of another connection": func([]byte) []byte {
			return ed25519.Sign(victim, helloBytes(sideClient, id, b.ID(), make([]byte, 32)))
		},
		"signature by another key": func(binding []byte) []byte {
			return ed25519.Sign(key(9), helloBytes(sideClient, id, b.ID(), binding))
		},
		"signature of the other side": func(binding []byte) []byte {
			return ed25519.Sign(victim, helloBytes(sideServer, id, b.ID(), binding))
		},
		"no signature": func([]byte) []byte { return nil },
	} {
		conn, err := wire.Dial(t.Context(), relay.Addr, wire.ServerPath)
		if err != nil {
			t.Fatal(err)
		}
		request := wire.NewRequestID()
		_ = conn.Send(t.Context(), "hello", request, clientHello{ID: id, Versions: []int{1}})
		if _, err := expect[serverHello](t.Context(), conn, "hello", request); err != nil {
			t.Fatal(err)
		}
		_ = conn.Send(t.Context(), "auth", request, authBody{Sig: sign(conn.Binding())})
		if _, err := expect[struct{}](t.Context(), conn, "ready", request); err == nil {
			t.Errorf("%s was accepted", name)
		}
		conn.Drop()
	}
	if len(b.Peers()) != 0 {
		t.Errorf("peers: %v", b.Peers())
	}
}

func TestVersions(t *testing.T) {
	a := newNode(t, 1)
	b, relay := newServer(t, 2)
	a.versions, b.versions = []int{1, 2, 7}, []int{1, 2, 3}
	conn, err := wire.Dial(t.Context(), relay.Addr, wire.ServerPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Drop()
	request := wire.NewRequestID()
	_ = conn.Send(t.Context(), "hello", request, clientHello{ID: a.ID(), Versions: a.versions})
	if hello, err := expect[serverHello](t.Context(), conn, "hello", request); err != nil || hello.Version != 2 {
		t.Errorf("chose version %d: %v", hello.Version, err)
	}
	a.versions = []int{7}
	if _, err := a.connect(t.Context(), relay, true); err == nil || !strings.Contains(err.Error(), codeVersion) {
		t.Errorf("connected without a common version: %v", err)
	}
}

func TestOldTLSIsRefused(t *testing.T) {
	_, relay := newServer(t, 2)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MaxVersion: tls.VersionTLS12}}}
	defer client.CloseIdleConnections()
	response, err := client.Get("https://" + relay.Addr + wire.ServerPath)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body, _ := io.ReadAll(response.Body); response.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "TLS 1.3") {
		t.Errorf("TLS 1.2: status %d, %s", response.StatusCode, body)
	}
}

func TestSilentServerAndClientTimeOut(t *testing.T) {
	silent := listen(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := wire.Accept(w, r); err == nil {
			defer conn.Drop()
			_, _ = conn.Receive(r.Context())
			_, _ = conn.Receive(r.Context())
		}
	}))
	a := newNode(t, 1)
	a.timing.handshake = 200 * time.Millisecond
	start := time.Now()
	if _, err := a.connect(t.Context(), network.Relay{Addr: addrOf(silent), ID: network.PublicID(key(2))}, true); err == nil {
		t.Error("connected to a silent server")
	}
	if spent := time.Since(start); spent > 3*time.Second {
		t.Errorf("gave up after %s", spent)
	}

	b := newNode(t, 2)
	b.timing.handshake = 200 * time.Millisecond
	conn, err := wire.Dial(t.Context(), addrOf(listen(t, b)), wire.ServerPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Drop()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := conn.Receive(ctx); err == nil || ctx.Err() != nil {
		t.Errorf("a silent client stays connected: %v", err)
	}
}

func TestUnfinishedHandshakesAreLimited(t *testing.T) {
	a := newNode(t, 1)
	b, relay := newServer(t, 2)
	var conns []*wire.Conn
	for range maxPendingPerSubnet {
		conn, err := wire.Dial(t.Context(), relay.Addr, wire.ServerPath)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Drop()
		conns = append(conns, conn)
	}
	if _, err := a.connect(t.Context(), relay, true); err == nil {
		t.Error("one handshake too many was accepted")
	}
	for _, conn := range conns {
		conn.Drop()
	}
	waitFor(t, "the places are free again", func() bool { _, err := a.connect(t.Context(), relay, true); return err == nil })
	waitFor(t, "nothing is pending", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return len(b.pending) == 0 && b.incoming == 1
	})
}

func TestUnknownMessageKeepsTheConnection(t *testing.T) {
	a := newNode(t, 1)
	_, relay := newServer(t, 2)
	conn := handshaken(t, a, relay)
	request := wire.NewRequestID()
	// The answer to an error would come before the answer to the second one.
	_ = conn.Send(t.Context(), "error", wire.NewRequestID(), errorBody{Code: "any"})
	_ = conn.Send(t.Context(), "from-the-future", request, map[string]int{"x": 1})
	frame, err := conn.Receive(t.Context())
	var body errorBody
	if err != nil || frame.Type != "error" || frame.Request() != request || json.Unmarshal(frame.Body, &body) != nil || body.Code != codeUnsupported {
		t.Errorf("answer %+v: %v", frame, err)
	}
}

func TestBadMessagesCloseTheConnection(t *testing.T) {
	a := newNode(t, 1)
	b, relay := newServer(t, 2)
	conn := handshaken(t, a, relay)
	waitFor(t, "connected", func() bool { return len(b.Peers()) == 1 })
	if err := conn.Send(t.Context(), "big", wire.NewRequestID(), strings.Repeat("a", wire.MaxFrame)); err == nil {
		t.Error("our side sent a message that is too long")
	}
	if len(b.Peers()) != 1 {
		t.Error("a message that was not sent closed the connection")
	}
	// A dishonest server does not check the size.
	if err := conn.SendRaw(t.Context(), bytes.Repeat([]byte(" "), wire.MaxFrame+1)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a long message closes the connection", func() bool { return len(b.Peers()) == 0 })

	for _, raw := range []string{"", "[]", `{"t":"x"}`, `{"t":"","id":"AAAAAAAAAAAAAAAAAAAAAA=="}`, "{"} {
		conn := handshaken(t, a, relay)
		waitFor(t, "connected again", func() bool { return len(b.Peers()) == 1 })
		if err := conn.SendRaw(t.Context(), []byte(raw)); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "malformed message "+raw, func() bool { return len(b.Peers()) == 0 })
	}
}

// handshaken returns a connection that the test drives itself.
func handshaken(t *testing.T, a *Node, relay network.Relay) *wire.Conn {
	t.Helper()
	conn, err := wire.Dial(t.Context(), relay.Addr, wire.ServerPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(conn.Drop)
	if _, err := a.greet(t.Context(), conn, relay.ID, false); err != nil {
		t.Fatal(err)
	}
	return conn
}

// tcpProxy passes bytes until it is frozen or cut.
type tcpProxy struct {
	net.Listener
	target string
	frozen atomic.Bool
	mu     sync.Mutex
	conns  []net.Conn
}

func newProxy(t *testing.T, target string) *tcpProxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &tcpProxy{Listener: listener, target: target}
	t.Cleanup(func() { listener.Close(); p.cut() })
	go func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			p.mu.Lock()
			p.conns = append(p.conns, in, out)
			p.mu.Unlock()
			go p.pass(in, out)
			go p.pass(out, in)
		}
	}()
	return p
}

func (p *tcpProxy) pass(from, to net.Conn) {
	buffer := make([]byte, 4096)
	for {
		n, err := from.Read(buffer)
		if err != nil {
			to.Close()
			return
		}
		if !p.frozen.Load() {
			_, _ = to.Write(buffer[:n])
		}
	}
}

func (p *tcpProxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range p.conns {
		conn.Close()
	}
	p.conns = nil
}

func TestRelayIsConnectedAgainAfterABreak(t *testing.T) {
	b, relay := newServer(t, 2)
	proxy := newProxy(t, relay.Addr)
	relay.Addr = proxy.Addr().String()
	a := newNode(t, 1, relay)
	a.Start()
	waitFor(t, "first connection", func() bool { return connected(a, b) })
	for range 3 {
		first := a.peer(b.ID())
		proxy.cut()
		waitFor(t, "a new connection", func() bool { p := a.peer(b.ID()); return p != nil && p != first && connected(a, b) })
	}
}

func TestSilentConnectionIsClosed(t *testing.T) {
	b, relay := newServer(t, 2)
	proxy := newProxy(t, relay.Addr)
	a := newNode(t, 1)
	if _, err := a.connect(t.Context(), network.Relay{Addr: proxy.Addr().String(), ID: b.ID()}, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "connected", func() bool { return connected(a, b) })
	proxy.frozen.Store(true) // TCP stays open, but nothing arrives
	waitFor(t, "both sides notice", func() bool { return len(a.Peers())+len(b.Peers()) == 0 })
}

// TestServersThatConnectToEachOther makes both connect at the same moment.
// They must agree on one of the two connections and keep it.
func TestServersThatConnectToEachOther(t *testing.T) {
	for range 20 {
		a, b := newNode(t, 1), newNode(t, 2)
		aAddr, bAddr := addrOf(listen(t, a)), addrOf(listen(t, b))
		a.relays = []network.Relay{{Addr: bAddr, ID: b.ID()}}
		b.relays = []network.Relay{{Addr: aAddr, ID: a.ID()}}
		a.Start()
		b.Start()
		stable := func() bool {
			pa, pb := a.peer(b.ID()), b.peer(a.ID())
			if pa == nil || pb == nil || pa.outgoing == pb.outgoing {
				return false
			}
			time.Sleep(3 * fast.retryMin)
			return a.peer(b.ID()) == pa && b.peer(a.ID()) == pb
		}
		waitFor(t, "one stable connection", stable)
		a.Close()
		b.Close()
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var visited atomic.Bool
	inside := listen(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { visited.Store(true) }))
	outside := listen(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inside.URL, http.StatusTemporaryRedirect)
	}))
	if _, err := wire.Dial(t.Context(), addrOf(outside), wire.ServerPath); err == nil || visited.Load() {
		t.Errorf("followed a redirect: %v", err)
	}
}

func TestCloseEndsEverything(t *testing.T) {
	before := runtime.NumGoroutine()
	b := newNode(t, 2)
	server := listen(t, b)
	a := newNode(t, 1, network.Relay{Addr: addrOf(server), ID: b.ID()}, network.Relay{Addr: "127.0.0.1:1", ID: network.PublicID(key(3))})
	a.Start()
	waitFor(t, "connected", func() bool { return connected(a, b) })
	start := time.Now()
	a.Close()
	a.Close() // the server may close it twice
	if spent := time.Since(start); spent > 2*time.Second {
		t.Errorf("Close took %s", spent)
	}
	waitFor(t, "the other side notices", func() bool { return len(b.Peers()) == 0 })
	b.Close()
	if _, err := a.connect(t.Context(), network.Relay{Addr: addrOf(server), ID: b.ID()}, true); err == nil {
		t.Error("a closed node connected")
	}
	server.Close()
	waitFor(t, "goroutines end", func() bool { return runtime.NumGoroutine() <= before+1 })
}

func TestNewRefusesItself(t *testing.T) {
	if _, err := New(Config{Key: key(1), Relays: []network.Relay{{Addr: "a:1", ID: network.PublicID(key(1))}}}); err == nil {
		t.Error("a server is its own relay")
	}
	if _, err := New(Config{}); err == nil {
		t.Error("a node without a key")
	}
	a := newNode(t, 1)
	if _, err := a.connect(t.Context(), network.Relay{Addr: addrOf(listen(t, a)), ID: a.ID()}, true); err == nil {
		t.Error("a server connected to itself")
	}
}
