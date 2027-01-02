// Package node is a server of the Sonoryx network. It keeps connections to
// other servers and serves the network's path on the media HTTPS port.
package node

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	// maxIncoming bounds connections that others opened, finished or not.
	maxIncoming = 256
	// maxIncomingBootstrap has room for servers that only register.
	maxIncomingBootstrap = 1024
	// maxPendingPerSubnet bounds unfinished handshakes from one subnet.
	maxPendingPerSubnet = 8
)

// timing is separate so that tests need not wait for minutes.
type timing struct {
	handshake    time.Duration // for the whole exchange up to ready
	pingInterval time.Duration
	pingTimeout  time.Duration // with pingInterval: silence that ends a connection
	retryMin     time.Duration
	retryMax     time.Duration
	tick         time.Duration   // how often the neighbours are counted
	askShort     time.Duration   // how often to ask for servers when neighbours are missing
	search       time.Duration   // how long to wait for the first answer
	settle       time.Duration   // and for newer ones after it
	remember     time.Duration   // how long a request may come back
	treeSearch   time.Duration   // like search, but along a tree
	treeRenew    time.Duration   // how often a root signs a new record
	treeStale    time.Duration   // how long a tree lives without one
	treeWait     time.Duration   // after a lost parent, before any other is taken
	treeGap      time.Duration   // between two announcements of our place
	missing      time.Duration   // how long to remember that a user was not found
	put          time.Duration   // how long to wait for a mailbox
	visit        time.Duration   // to connect to it
	visitIdle    time.Duration   // when to leave it
	unreachable  time.Duration   // before connecting to it again
	register     time.Duration   // how often to register at a bootstrap
	resend       []time.Duration // pauses between attempts, the last one repeats
}

var defaultTiming = timing{
	handshake: 10 * time.Second, pingInterval: 30 * time.Second, pingTimeout: 30 * time.Second,
	retryMin: 2 * time.Second, retryMax: 5 * time.Minute,
	tick: 5 * time.Second, askShort: time.Minute, search: 5 * time.Second, settle: 300 * time.Millisecond, remember: 30 * time.Second,
	treeSearch: 2 * time.Second, treeRenew: 5 * time.Minute, treeStale: 15 * time.Minute, treeWait: 2 * time.Second, treeGap: time.Second,
	missing: time.Minute, put: 20 * time.Second, visit: 3 * time.Second, visitIdle: 5 * time.Minute, unreachable: time.Minute,
	register: announceEvery,
	resend:   []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour},
}

// quickTiming lets tests of whole networks end in seconds.
var quickTiming = timing{
	handshake: 2 * time.Second, pingInterval: 500 * time.Millisecond, pingTimeout: 5 * time.Second,
	retryMin: 20 * time.Millisecond, retryMax: 200 * time.Millisecond,
	tick: 100 * time.Millisecond, askShort: 200 * time.Millisecond, search: 500 * time.Millisecond, settle: 50 * time.Millisecond, remember: 5 * time.Second,
	treeSearch: 200 * time.Millisecond, treeRenew: 5 * time.Second, treeStale: 15 * time.Second, treeWait: 100 * time.Millisecond, treeGap: 10 * time.Millisecond,
	missing: 200 * time.Millisecond, put: time.Second, visit: time.Second, visitIdle: 5 * time.Second, unreachable: 200 * time.Millisecond,
	register: 5 * time.Second,
	resend:   []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond},
}

// limits are what one server may ask of us. Tests change them.
type limits struct {
	findsPerMinute, findsPerMinuteTrusted                 float64
	treeFindsPerMinute, treeFindsPerMinuteTrusted         float64
	treeMessagesPerMinute                                 float64
	announcesPerHour, listsPerMinute                      float64
	putsPerMinute, putsPerMinuteTrusted                   float64
	neighbourPutsPerMinute, neighbourPutsPerMinuteTrusted float64
	sendsPerMinute, resolvesPerMinute, receiptsPerMinute  float64
	neighbours                                            int
}

// unlimited is for tests that send far more than people do.
var unlimited = limits{
	findsPerMinute: 1e6, findsPerMinuteTrusted: 1e6, treeFindsPerMinute: 1e6, treeFindsPerMinuteTrusted: 1e6,
	treeMessagesPerMinute: 1e6, announcesPerHour: 1e6, listsPerMinute: 1e6, neighbours: maxNeighbours,
	putsPerMinute: 1e6, putsPerMinuteTrusted: 1e6, neighbourPutsPerMinute: 1e6, neighbourPutsPerMinuteTrusted: 1e6,
	sendsPerMinute: 1e6, resolvesPerMinute: 1e6, receiptsPerMinute: 1e6,
}

var defaultLimits = limits{
	findsPerMinute: 10, findsPerMinuteTrusted: 60, treeFindsPerMinute: 60, treeFindsPerMinuteTrusted: 600,
	treeMessagesPerMinute: treeMessagesPerMinute, announcesPerHour: announcesPerHour, listsPerMinute: listsPerMinute, neighbours: maxNeighbours,
	putsPerMinute: 60, putsPerMinuteTrusted: 600, neighbourPutsPerMinute: 600, neighbourPutsPerMinuteTrusted: 3000,
	sendsPerMinute: sendsPerMinute, resolvesPerMinute: resolvesPerMinute, receiptsPerMinute: receiptsPerMinute,
}

// Config is all a node needs from the server that runs it.
type Config struct {
	// Key is the server's own key, the one its voice clients know.
	Key ed25519.PrivateKey
	// Relays are kept connected all the time.
	Relays []network.Relay
	// Roots are the servers that search trees grow from, in the order they are
	// tried. All servers must have the same list. The keys are enough: the way
	// to a root goes through neighbours.
	Roots []network.ID
	// Bootstraps are the servers to register at and to learn of others from.
	// This server may be one of them.
	Bootstraps []network.Relay
	// Bootstrap makes this server remember the whole network for newcomers.
	Bootstrap bool
	// BlocksPath is the file for the servers and users that the owner blocks.
	BlocksPath string
	// Port is where other servers can connect from outside.
	Port      uint16
	VoicePort uint16
	// KnownPath is the file for the servers to return to after a restart.
	KnownPath string
	// AllowLocal lets records lead to private addresses. It is for tests:
	// with it a stranger can make this server connect inside its own network.
	AllowLocal bool
	// Discovery lets people with an account on this server attach to it and
	// send messages. Mailbox keeps messages for them and for users of other
	// servers.
	Discovery, Mailbox bool
	// StorePath is the database of both.
	StorePath string
	// Account tells whether there is an account with this key, and whether it
	// is banned. Discovery needs it.
	Account func(ctx context.Context, key network.ID) (exists, banned bool, err error)
	// Files opens the file storage of this server to the account. No port in
	// the answer means that the storage is off. It may be nil.
	Files func(ctx context.Context, account network.ID) (wire.Files, error)
	// Version is of the program, for the reports.
	Version string
	// Quick makes all pauses short and lifts the limits, for tests.
	Quick bool
}

// Node is this server's part of the network.
type Node struct {
	key       ed25519.PrivateKey
	id        network.ID
	relays    []network.Relay
	versions  []int
	timing    timing
	limits    limits
	port      uint16
	voicePort uint16
	local     func(network.ID) (network.Signed, bool)
	woken     chan struct{}

	allowLocal bool
	bootstrap  bool
	bootstraps []network.Relay
	lonely     bool // no relay and no bootstrap is given

	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	peers    map[network.ID]*peer
	incoming int
	pending  map[netip.Prefix]int

	own           network.Server
	ownSigned     network.Signed
	version       int64
	confirmations map[network.ID]confirmation
	addressKnown  bool // somebody has checked our address
	seenLocally   bool // somebody sees us at an address that is not public
	registered    map[network.ID]bool

	blocksMu   sync.Mutex // held while blocks change
	blocksPath string
	blocks     []Block

	known      *known
	banned     *lru[network.ID, struct{}]
	announcers *lru[netip.Prefix, *rate.Limiter]

	addresses *lru[network.ID, address]    // user → servers
	routes    *lru[network.ID, network.ID] // server → neighbour
	missing   *lru[network.ID, struct{}]
	finds     map[wire.RequestID]*find
	findQueue []findExpiry
	searches  map[network.ID]*search

	discovery, mailbox bool
	account            func(context.Context, network.ID) (exists, banned bool, err error)
	files              func(context.Context, network.ID) (wire.Files, error)
	store              *store     // nil without these roles
	peopleRevision     uint64     // changes when a chat key is attached or detached
	usersMu            sync.Mutex // held while hosted changes
	hosted             map[network.ID]hosted
	sessions           map[network.ID]map[network.NoteID]*session
	mailMu             sync.Mutex // enqueue for all online devices before the first acknowledgement
	journal            sessionJournal
	users              int // connections, finished or not
	userLimits         *lru[network.ID, *userLimits]

	sources     *lru[network.ID, *rate.Limiter]
	transits    *lru[wire.RequestID, *transit]
	unreachable *lru[network.ID, struct{}]
	visits      map[network.ID]chan struct{}
	sending     map[int64]bool
	queueWoken  chan struct{}

	started   time.Time
	software  string // the version of the program
	counters  counters
	surveyKey *network.SurveyKey
	surveys   *lru[wire.RequestID, *survey]

	trees      []*tree
	treesWoken chan struct{}
	anyParent  bool // tests switch the protection from loops off with it
}

// errAlreadyConnected means another connection to the same server stays.
var errAlreadyConnected = errors.New("already connected to this server")

// New creates a node. It accepts connections through ServeHTTP at once and
// opens its own after Start.
func New(config Config) (*Node, error) {
	if len(config.Key) != ed25519.PrivateKeySize {
		return nil, errors.New("the network needs the server key")
	}
	n := &Node{
		key: config.Key, id: network.PublicID(config.Key), relays: config.Relays,
		versions: []int{1}, timing: defaultTiming,
		limits: defaultLimits, port: config.Port, voicePort: config.VoicePort, allowLocal: config.AllowLocal,
		woken: make(chan struct{}, 1),
		peers: map[network.ID]*peer{}, pending: map[netip.Prefix]int{},
		confirmations: map[network.ID]confirmation{},
		banned:        newLRU[network.ID, struct{}](maxKnown),
		announcers:    newLRU[netip.Prefix, *rate.Limiter](maxKnown),
		addresses:     newLRU[network.ID, address](maxAddresses),
		routes:        newLRU[network.ID, network.ID](maxRoutes),
		missing:       newLRU[network.ID, struct{}](maxMissing),
		finds:         map[wire.RequestID]*find{},
		searches:      map[network.ID]*search{},
		treesWoken:    make(chan struct{}, 1),

		discovery: config.Discovery, mailbox: config.Mailbox, account: config.Account, files: config.Files,
		sessions: map[network.ID]map[network.NoteID]*session{}, userLimits: newLRU[network.ID, *userLimits](maxHosted),
		sources: newLRU[network.ID, *rate.Limiter](maxKnown), transits: newLRU[wire.RequestID, *transit](maxTransits),
		unreachable: newLRU[network.ID, struct{}](maxKnown), visits: map[network.ID]chan struct{}{},
		sending: map[int64]bool{}, queueWoken: make(chan struct{}, 1),

		started: time.Now(), software: config.Version, counters: counters{values: map[string]int64{}},
		surveys: newLRU[wire.RequestID, *survey](maxSurveys),
	}
	n.bootstrap, n.bootstraps, n.registered = config.Bootstrap, config.Bootstraps, map[network.ID]bool{}
	n.lonely = !slices.ContainsFunc(slices.Concat(n.relays, n.bootstraps), func(r network.Relay) bool { return r.ID != n.id })
	n.blocksPath = config.BlocksPath
	var err error
	if n.blocks, err = loadBlocks(n.blocksPath); err != nil {
		return nil, err
	}
	newKnown := func() *known {
		return &known{
			path: config.KnownPath, allowed: n.allowedIP, servers: map[network.ID]*knownServer{}, bootstrap: n.bootstrap,
			blocked: func(id network.ID) bool { return n.blocked(BlockedServer, id) },
		}
	}
	n.known = newKnown()
	if err = n.known.load(time.Now()); err != nil {
		// The list only saves time. The relays and the network restore it.
		log.Printf("network: the list of known servers is damaged, starting without it: %v", err)
		n.known = newKnown()
	}
	if n.surveyKey, err = network.NewSurveyKey(); err != nil {
		return nil, err
	}
	if n.trees, err = newTrees(config.Roots); err != nil {
		return nil, err
	}
	for _, relay := range n.relays {
		if relay.ID == n.id {
			return nil, errors.New("the relay is this server itself")
		}
	}
	if config.Discovery && config.Account == nil {
		return nil, errors.New("Discovery needs to know the accounts")
	}
	if config.Quick {
		n.timing, n.limits = quickTiming, unlimited
	}
	if config.Discovery || config.Mailbox {
		if n.store, err = openStore(config.StorePath); err != nil {
			return nil, err
		}
		if n.hosted, err = n.store.users(); err != nil {
			_ = n.store.close()
			return nil, err
		}
		n.local = n.hostedRecord
	}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	n.refreshOwn()
	return n, nil
}

// ID returns the server's key, which is its name in the network.
func (n *Node) ID() network.ID { return n.id }

// Start connects to the configured relays and to other servers it learns of.
func (n *Node) Start() {
	n.work(n.maintain)
	n.work(n.runTrees)
	if n.discovery {
		n.work(n.runQueue)
	}
	for _, relay := range n.relays {
		n.work(func() { n.keepConnected(relay) })
	}
	for _, bootstrap := range n.bootstraps {
		if bootstrap.ID != n.id {
			n.work(func() { n.register(bootstrap) })
		}
	}
}

// work runs f in a goroutine that Close waits for. It reports false when the
// node is already closed.
func (n *Node) work(f func()) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return false
	}
	n.workers.Go(f)
	return true
}

// Close ends all connections and waits for the goroutines. http.Server does
// not do it: it forgets a connection once it becomes a WebSocket.
func (n *Node) Close() {
	n.mu.Lock()
	again := n.closed
	n.closed = true
	conns := make([]link, 0, len(n.peers)+len(n.sessions))
	for _, p := range n.peers {
		conns = append(conns, p.conn)
	}
	for _, devices := range n.sessions {
		for _, s := range devices {
			conns = append(conns, s.conn)
		}
	}
	n.mu.Unlock()
	var closing sync.WaitGroup
	for _, conn := range conns {
		closing.Go(func() { conn.Close("the server is stopping") })
	}
	closing.Wait()
	n.cancel()
	n.workers.Wait()
	if n.store != nil && !again {
		if err := n.store.close(); err != nil {
			log.Printf("network: cannot close the database: %v", err)
		}
	}
}

// Peers returns the servers that are connected now.
func (n *Node) Peers() []network.ID {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sortedPeers()
}

func (n *Node) sortedPeers() []network.ID {
	ids := make([]network.ID, 0, len(n.peers))
	for id := range n.peers {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b network.ID) int { return slices.Compare(a[:], b[:]) })
	return ids
}

// ServeHTTP accepts a connection from another server or, at wire.ClientPath,
// from a user.
func (n *Node) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ip, err := wire.RemoteIP(r)
	if err != nil {
		http.Error(w, "unknown address", http.StatusBadRequest)
		return
	}
	subnet := subnetOf(ip)
	count, most := &n.incoming, maxIncoming
	if n.bootstrap {
		most = maxIncomingBootstrap
	}
	accept := n.accept
	if r.URL.Path == wire.ClientPath {
		if n.store == nil {
			http.Error(w, "this server serves no users", http.StatusNotFound)
			return
		}
		count, most, accept = &n.users, maxSessions, n.acceptUser
	}
	if !n.reserve(subnet, count, most) {
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	done := make(chan struct{})
	started := n.work(func() {
		defer close(done)
		defer n.release(count)
		finish := sync.OnceFunc(func() { n.finishPending(subnet) })
		defer finish()
		accept(w, r, ip, finish)
	})
	if !started {
		n.finishPending(subnet)
		n.release(count)
		http.Error(w, "the server is stopping", http.StatusServiceUnavailable)
		return
	}
	<-done
}

func (n *Node) accept(w http.ResponseWriter, r *http.Request, ip netip.Addr, finish func()) {
	conn, err := wire.Accept(w, r)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(n.ctx, n.timing.handshake)
	defer cancel()
	id, hello, err := n.welcome(ctx, conn, ip)
	finish()
	if wire.SaidGoodbye(err) {
		conn.Drop()
		return // it only checked our address
	}
	if err != nil {
		log.Printf("network: refused a connection from %s: %v", ip, err)
		conn.Close("handshake failed")
		return
	}
	p, err := n.add(&peer{id: id, conn: conn, ip: ip, seenAt: hello.ip, neighbour: hello.neighbour, visit: hello.visit})
	if err != nil {
		conn.Close(err.Error())
		return
	}
	if !p.visit {
		log.Printf("network: server %s connected from %s", id, ip)
	}
	n.mu.Lock()
	lost := len(n.own.Addrs) == 0
	n.mu.Unlock()
	if !p.visit || lost { // the first bootstrap has nobody else to ask
		n.work(func() { _ = n.announce(p, hello.ip) })
	}
	n.serve(p)
}

// connect opens a connection and returns when both sides proved their keys.
// With keep the connection stays even when the other side has enough neighbours.
func (n *Node) connect(ctx context.Context, relay network.Relay, keep bool) (*peer, error) {
	return n.open(ctx, relay, keep, false)
}

func (n *Node) open(ctx context.Context, relay network.Relay, keep, visit bool) (*peer, error) {
	if n.isBlocked(BlockedServer, relay.ID) {
		return nil, errors.New("the server is blocked by the owner of this one")
	}
	ctx, cancel := context.WithTimeout(ctx, n.timing.handshake)
	defer cancel()
	conn, err := wire.Dial(ctx, relay.Addr, wire.ServerPath)
	if err != nil {
		return nil, err
	}
	hello, err := n.greet(ctx, conn, relay.ID, visit)
	if err != nil {
		conn.Close("handshake failed")
		return nil, err
	}
	p, err := n.add(&peer{id: relay.ID, conn: conn, ip: conn.Remote().Addr(), dialed: conn.Remote(), seenAt: hello.ip, outgoing: true, neighbour: hello.neighbour, visit: visit})
	if err != nil {
		conn.Close(err.Error())
		return nil, err
	}
	if !n.work(func() { n.serve(p) }) {
		n.remove(p)
		conn.Drop()
		return nil, errors.New("the server is stopping")
	}
	if visit {
		return p, nil
	}
	log.Printf("network: connected to server %s at %s, which sees us at %s", relay.ID, relay.Addr, hello.ip)
	n.work(func() { n.joined(p, hello.ip, keep) })
	return p, nil
}

// keepConnected connects to a relay again whenever the connection is lost.
func (n *Node) keepConnected(relay network.Relay) {
	pause := n.timing.retryMin
	for {
		p := n.peer(relay.ID)
		if p == nil || p.visit {
			var err error
			if p, err = n.connect(n.ctx, relay, true); err != nil && !errors.Is(err, errAlreadyConnected) && n.ctx.Err() == nil {
				log.Printf("network: cannot connect to relay %s: %v", relay.Addr, err)
			}
		}
		if p != nil {
			pause = n.timing.retryMin
			select {
			case <-p.done:
			case <-n.ctx.Done():
				return
			}
		}
		// The random part keeps servers from returning all at once.
		select {
		case <-time.After(pause + rand.N(pause/5+1)):
		case <-n.ctx.Done():
			return
		}
		pause = min(pause*2, n.timing.retryMax)
	}
}

func (n *Node) peer(id network.ID) *peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.peers[id]
}

// add registers a connection. Two servers may connect to each other at the
// same moment. Both must then keep the same connection, so the one opened by
// the server with the smaller ID stays. A second connection in the same
// direction replaces the first: its owner has lost the old one. A visit gives
// way to a connection of neighbours.
func (n *Node) add(p *peer) (*peer, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return nil, errors.New("the server is stopping")
	}
	if n.blocked(BlockedServer, p.id) { // while the handshake went on
		return nil, errors.New("blocked")
	}
	old := n.peers[p.id]
	if old != nil && old.outgoing != p.outgoing {
		stays := p.outgoing == (slices.Compare(n.id[:], p.id[:]) < 0)
		if old.visit != p.visit {
			stays = !p.visit
		}
		if !stays {
			return nil, errAlreadyConnected
		}
	}
	p.ctx, p.cancel = context.WithCancelCause(n.ctx)
	p.queue, p.done = make(chan outgoingFrame, queueSize), make(chan struct{})
	p.since, p.used = time.Now(), time.Now()
	p.puts = rate.NewLimiter(rate.Limit(n.limits.neighbourPutsPerMinute/60), int(n.limits.neighbourPutsPerMinute))
	p.waiting = map[wire.RequestID]chan wire.Frame{}
	p.finds = rate.NewLimiter(rate.Limit(n.limits.findsPerMinute/60), int(n.limits.findsPerMinute))
	p.treeFinds = rate.NewLimiter(rate.Limit(n.limits.treeFindsPerMinute/60), int(n.limits.treeFindsPerMinute))
	p.trees = rate.NewLimiter(rate.Limit(n.limits.treeMessagesPerMinute/60), int(n.limits.treeMessagesPerMinute))
	p.lists = rate.NewLimiter(rate.Limit(n.limits.listsPerMinute/60), int(n.limits.listsPerMinute))
	n.peers[p.id] = p
	n.joinTrees(p)
	n.counters.add("links.opened", 1)
	if old != nil {
		n.leaveTrees(old)
		n.workers.Go(func() { old.conn.Close("replaced by a new connection") })
	}
	return p, nil
}

func (n *Node) remove(p *peer) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.leaveTrees(p)
	n.counters.add("links.closed", 1)
	if n.peers[p.id] == p {
		delete(n.peers, p.id)
		// Whatever was reached through it must be found again.
		n.routes.deleteIf(time.Now(), func(via network.ID) bool { return via == p.id })
		if p.outgoing && !p.visit {
			n.known.disconnected(p.id, p.since, time.Now(), n.timing.retryMin)
		}
		n.wake()
	}
	close(p.done)
}

// hasRoom reports whether a server that connects can become a neighbour.
func (n *Node) hasRoom(id network.ID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	count := 0
	for _, p := range n.peers {
		if !p.outgoing && p.neighbour && p.id != id {
			count++
		}
	}
	return count < n.limits.neighbours
}

func (n *Node) isBanned(id network.ID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	_, banned := n.banned.get(id, time.Now())
	return banned
}

func (n *Node) reserve(subnet netip.Prefix, count *int, most int) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if *count >= most || n.pending[subnet] >= maxPendingPerSubnet {
		return false
	}
	*count++
	n.pending[subnet]++
	return true
}

func (n *Node) release(count *int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	*count--
}

func (n *Node) finishPending(subnet netip.Prefix) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.pending[subnet]--; n.pending[subnet] <= 0 {
		delete(n.pending, subnet)
	}
}
