package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

const (
	// wantedNeighbours is how many connections a server opens itself.
	wantedNeighbours = 4
	// maxNeighbours is how many others it accepts as neighbours.
	maxNeighbours = 32
	// maxPerSubnet keeps one owner from surrounding a newcomer.
	maxPerSubnet = 2

	maxPeersList      = 50
	maxPeersListBytes = 48 * 1024
	announcesPerHour  = 10
	listsPerMinute    = 6

	announceEvery   = 6 * time.Hour
	confirmationFor = 2 * announceEvery
	askEvery        = 10 * time.Minute
	banTime         = time.Hour
)

type announceBody struct {
	Record    network.Signed `json:"record"`
	VoicePort uint16         `json:"voicePort,omitempty"`
}

type announceResult struct {
	Voice bool `json:"voice,omitempty"`
}

type peersListBody struct {
	// Servers begins with the record of the server that answers.
	Servers []network.Signed `json:"servers"`
}

// confirmation is what one server said about our address.
type confirmation struct {
	addr  netip.AddrPort
	voice bool
	ok    bool
	at    time.Time
	// chosen is true for a server we chose to connect to. Anyone can connect
	// to us, so what the others say counts only when there is no such server.
	chosen bool
}

// ownRecord signs the record of this server with the given addresses.
func (n *Node) ownRecord(addrs []netip.AddrPort) (network.Signed, network.Server, error) {
	now := time.Now()
	n.mu.Lock()
	n.version = max(n.version+1, now.UnixMilli())
	roles := []network.Role{network.RoleRelay}
	if n.discovery {
		roles = append(roles, network.RoleDiscovery)
	}
	if n.mailbox {
		roles = append(roles, network.RoleMailbox)
	}
	if n.bootstrap && len(addrs) > 0 {
		roles = append(roles, network.RoleBootstrap)
	}
	record := network.Server{
		ID: n.id, Addrs: addrs, Roles: roles, Version: n.version,
		Issued: now.UnixMilli(), Expires: now.Add(network.ServerTTL).UnixMilli(),
	}
	for _, addr := range addrs {
		if n.voicePort == 0 || !network.IsPublic(addr.Addr()) {
			continue
		}
		for _, c := range n.confirmations {
			if c.addr == addr && c.voice && now.Sub(c.at) <= confirmationFor {
				record.Voice = append(record.Voice, netip.AddrPortFrom(addr.Addr(), n.voicePort))
				break
			}
		}
	}
	n.mu.Unlock()
	signed, err := network.SignServer(n.key, record, now)
	return signed, record, err
}

// refreshOwn makes a new record of this server from the confirmed addresses.
func (n *Node) refreshOwn() {
	now := time.Now()
	n.mu.Lock()
	addrs := n.confirmedAddrs(now)
	n.mu.Unlock()
	signed, record, err := n.ownRecord(addrs)
	if err != nil {
		log.Printf("network: cannot sign the server record: %v", err)
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if record.Version > n.own.Version {
		n.own, n.ownSigned = record, signed
	}
}

// confirmedAddrs returns at most one IPv4 and one IPv6 address that others
// have reached lately.
func (n *Node) confirmedAddrs(now time.Time) []netip.AddrPort {
	votes, chosen := map[netip.AddrPort]int{}, false
	for id, c := range n.confirmations {
		if now.Sub(c.at) > confirmationFor {
			delete(n.confirmations, id)
			continue
		}
		if c.chosen && !chosen {
			chosen = true
			clear(votes)
		}
		if c.ok && c.chosen == chosen {
			votes[c.addr]++
		}
	}
	addrs := []netip.AddrPort{}
	for _, v4 := range []bool{true, false} {
		var best netip.AddrPort
		for addr, count := range votes {
			if addr.Addr().Is4() == v4 && (count > votes[best] || count == votes[best] && addr.Compare(best) < 0) {
				best = addr
			}
		}
		if best.IsValid() {
			addrs = append(addrs, best)
		}
	}
	return addrs
}

// announce asks a server that sees us at ip to check our address there. It
// returns an error when there was no answer about the address.
func (n *Node) announce(p *peer, seenAt netip.Addr) error {
	seenAt = seenAt.Unmap()
	port := n.port
	if port == 0 {
		return nil
	}
	if !n.allowedIP(seenAt) { // both are in one local network, for example
		n.mu.Lock()
		n.seenLocally = true
		n.mu.Unlock()
		return nil
	}
	addr := netip.AddrPortFrom(seenAt, port)
	signed, _, err := n.ownRecord([]netip.AddrPort{addr})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(p.ctx, 2*n.timing.handshake)
	defer cancel()
	result, err := call[announceResult](ctx, n, p, "announce", announceBody{Record: signed, VoicePort: n.voicePort}, "announced")
	var refused *refusal
	if err != nil && (!errors.As(err, &refused) || refused.Code != codeUnreachable) {
		return err
	}
	n.mu.Lock()
	n.confirmations[p.id] = confirmation{addr: addr, ok: err == nil, voice: err == nil && result.Voice, at: time.Now(), chosen: p.outgoing}
	before, now := len(n.own.Addrs) > 0, len(n.confirmedAddrs(time.Now())) > 0
	first := !n.addressKnown
	n.addressKnown = true
	n.mu.Unlock()
	n.refreshOwn()
	switch {
	case now && (first || !before):
		log.Printf("network: other servers can connect to this one at %s", addr)
	case !now && (first || before):
		log.Printf("network: nobody can connect to this server at %s\n%s", addr, n.closedPort(port))
	}
	return nil
}

// closedPort explains to the owner what a server that cannot be reached does
// and what to change.
func (n *Node) closedPort(port uint16) string {
	limits := "no newcomers can join through it"
	if n.discovery {
		limits += "; people can use it for personal messages only from its own local network"
	}
	if n.mailbox {
		limits += "; it keeps messages only for its own users"
	}
	if n.bootstrap {
		limits += "; it cannot be a bootstrap"
	}
	return fmt.Sprintf("  it still works: it connects to other servers itself and messages go through them\n"+
		"  what is limited: %s\n"+
		"  what to do: allow incoming TCP port %d in the firewall; behind a router also forward this port to this computer\n"+
		"  the server checks the port again every %d hours; \"network check\" in the console checks it now\n", limits, port, int(n.timing.register.Hours()))
}

// CheckAddress asks the servers this one has chosen to connect to it again.
func (n *Node) CheckAddress() error {
	if n.port == 0 {
		return errors.New("the server has no port for the network")
	}
	n.mu.Lock()
	var peers []*peer
	for _, p := range n.peers {
		if p.outgoing && p.seenAt.IsValid() {
			peers = append(peers, p)
		}
	}
	n.mu.Unlock()
	if len(peers) == 0 {
		return errors.New("this server is not connected to others, so nobody can check it")
	}
	errs := make([]error, len(peers))
	var asking sync.WaitGroup
	for i, p := range peers {
		asking.Go(func() { errs[i] = n.announce(p, p.seenAt) })
	}
	asking.Wait()
	if slices.Contains(errs, nil) {
		return nil
	}
	return errors.Join(errs...)
}

// handleAnnounce checks the address of a server by connecting to it. It
// connects only to the IP the request came from: otherwise anyone could make
// us knock on other people's addresses.
func (n *Node) handleAnnounce(p *peer, frame wire.Frame) {
	id := frame.Request()
	var body announceBody
	if json.Unmarshal(frame.Body, &body) != nil {
		p.refuse(id, codeRefused, "wrong announce")
		return
	}
	now := time.Now()
	record, err := network.OpenServer(body.Record, now)
	if err != nil || record.ID != p.id {
		p.refuse(id, codeRefused, "wrong server record")
		return
	}
	var addr netip.AddrPort
	for _, candidate := range record.Addrs {
		if candidate.Addr() == p.ip {
			addr = candidate
		}
	}
	if !addr.IsValid() || !n.allowedIP(p.ip) || p.outgoing && addr != p.dialed {
		p.refuse(id, codeUnreachable, "the address is not the one of this connection")
		return
	}
	if p.outgoing && body.VoicePort == 0 { // we have just reached it there
		n.mu.Lock()
		n.known.learn(record, body.Record, now)
		n.known.proved(p.id, now)
		n.mu.Unlock()
		p.post("announced", id, struct{}{})
		return
	}
	n.mu.Lock()
	limiter, ok := n.announcers.get(subnetOf(p.ip), now)
	if !ok {
		limiter = rate.NewLimiter(rate.Limit(n.limits.announcesPerHour/3600), int(n.limits.announcesPerHour))
	}
	n.announcers.put(subnetOf(p.ip), limiter, now.Add(time.Hour))
	allowed := !p.announces && limiter.Allow()
	if allowed {
		p.announces = true
	}
	n.mu.Unlock()
	if !allowed {
		p.refuse(id, codeRate, "too many announces")
		return
	}
	n.work(func() {
		ctx, cancel := context.WithTimeout(p.ctx, n.timing.handshake)
		var err error
		if !p.outgoing {
			err = n.probe(ctx, addr.String(), p.id)
		}
		cancel()
		n.mu.Lock()
		p.announces = false
		if err == nil {
			n.known.learn(record, body.Record, time.Now())
			n.known.proved(p.id, time.Now())
		}
		n.mu.Unlock()
		if err != nil {
			p.refuse(id, codeUnreachable, "nobody proved your key at this address")
			return
		}
		result := announceResult{}
		if body.VoicePort != 0 && network.IsPublic(p.ip) {
			result.Voice = verifyVoiceEndpoint(p.ctx, netip.AddrPortFrom(p.ip, body.VoicePort), p.id)
		}
		p.post("announced", id, result)
	})
}

func (n *Node) handlePeers(p *peer, frame wire.Frame) {
	if !p.lists.Allow() {
		p.refuse(frame.Request(), codeRate, "too many requests")
		return
	}
	n.mu.Lock()
	servers := []network.Signed{n.ownSigned}
	servers = append(servers, n.known.sample(maxPeersList-1, maxPeersListBytes, p.id, time.Now())...)
	n.mu.Unlock()
	p.post("peers_list", frame.Request(), peersListBody{Servers: servers})
}

// askPeers learns about other servers from a connected one.
func (n *Node) askPeers(p *peer) error {
	ctx, cancel := context.WithTimeout(p.ctx, n.timing.handshake)
	defer cancel()
	list, err := call[peersListBody](ctx, n, p, "peers", struct{}{}, "peers_list")
	if err != nil {
		return err
	}
	now := time.Now()
	for i, signed := range list.Servers {
		if i >= maxPeersList {
			break
		}
		record, err := network.OpenServer(signed, now)
		if errors.Is(err, network.ErrSignature) || errors.Is(err, network.ErrInvalid) {
			n.punish(p, err)
			return err
		}
		if err != nil || record.ID == n.id {
			continue // a clock may be a little wrong
		}
		n.mu.Lock()
		n.known.learn(record, signed, now)
		if record.ID == p.id && p.outgoing {
			n.known.proved(p.id, now)
		}
		n.mu.Unlock()
	}
	n.wake()
	return nil
}

// joined runs after this server has opened a connection.
func (n *Node) joined(p *peer, seenAt netip.Addr, keep bool) {
	n.mu.Lock()
	n.known.proved(p.id, time.Now())
	n.mu.Unlock()
	_ = n.askPeers(p) // without an answer it is asked again later
	_ = n.announce(p, seenAt)
	if !p.neighbour && !keep {
		// It has no room for us. It told us about others; that is enough.
		n.mu.Lock()
		n.known.postpone(p.id, time.Now(), askEvery)
		n.mu.Unlock()
		p.conn.Close("no room for a neighbour")
	}
}

// maintain keeps enough neighbours and fresh records until the node closes.
func (n *Node) maintain() {
	tick := time.NewTicker(n.timing.tick)
	defer tick.Stop()
	var asked, announced, cleaned time.Time
	var alone time.Time
	n.refreshOwn()
	announced, cleaned = time.Now(), time.Now()
	for {
		short := n.fillNeighbours()
		now := time.Now()
		if now.Sub(asked) >= askEvery || short && now.Sub(asked) >= n.timing.askShort {
			if p := n.randomPeer(); p != nil {
				asked = now
				_ = n.askPeers(p)
			}
		}
		if now.Sub(announced) >= announceEvery {
			announced = now
			n.refreshOwn()
			n.announceAll()
		}
		if now.Sub(cleaned) >= time.Minute {
			cleaned = now
			n.clean(now)
		}
		switch {
		case len(n.Peers()) > 0:
			alone = time.Time{}
		case alone.IsZero():
			alone = now.Add(n.timing.handshake)
		case now.After(alone):
			alone = now.Add(time.Hour)
			n.mu.Lock()
			nobody := n.lonely && len(n.known.servers) == 0
			n.mu.Unlock()
			if nobody {
				log.Print("network: this server knows no others: give one with -network-relay, or wait until others connect to it")
			} else {
				log.Print("network: no access to the Sonoryx network: allow outgoing connections or give a relay with -network-relay")
			}
		}
		select {
		case <-tick.C:
		case <-n.woken:
		case <-n.ctx.Done():
			n.saveKnown()
			return
		}
	}
}

// wake makes maintain look at once instead of at the next tick.
func (n *Node) wake() {
	select {
	case n.woken <- struct{}{}:
	default:
	}
}

func (n *Node) announceAll() {
	n.mu.Lock()
	var peers []*peer
	for _, p := range n.peers {
		if p.seenAt.IsValid() {
			peers = append(peers, p)
		}
	}
	n.mu.Unlock()
	for _, p := range peers {
		n.work(func() { _ = n.announce(p, p.seenAt) })
	}
}

func (n *Node) clean(now time.Time) {
	n.mu.Lock()
	n.addresses.deleteIf(now, nil)
	n.routes.deleteIf(now, nil)
	n.missing.deleteIf(now, nil)
	n.banned.deleteIf(now, nil)
	n.announcers.deleteIf(now, nil)
	n.forgetFinds(now)
	n.known.forgetOld(now)
	n.sources.deleteIf(now, nil)
	n.surveys.deleteIf(now, nil)
	n.transits.deleteIf(now, nil)
	n.unreachable.deleteIf(now, nil)
	n.userLimits.deleteIf(now, nil)
	n.mu.Unlock()
	if n.store != nil {
		n.closeOldMailboxes(now)
		if err := n.store.deleteExpired(now); err != nil {
			log.Printf("network: cannot delete old messages: %v", err)
		}
	}
	n.saveKnown()
}

func (n *Node) saveKnown() {
	n.mu.Lock()
	data := n.known.encode()
	n.mu.Unlock()
	if data == nil {
		return
	}
	if err := saveFile(n.known.path, data); err != nil {
		log.Printf("network: cannot save the known servers: %v", err)
	}
}

func (n *Node) randomPeer() *peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, p := range n.peers { // in a random order
		return p
	}
	return nil
}

// fillNeighbours connects to random known servers. It reports whether more
// neighbours are needed than there are servers to choose from.
func (n *Node) fillNeighbours() (short bool) {
	var attempts sync.WaitGroup
	targets, missing := n.chooseNeighbours(time.Now())
	for _, target := range targets {
		attempts.Go(func() {
			if _, err := n.connect(n.ctx, target, false); err != nil && n.ctx.Err() == nil && !errors.Is(err, errAlreadyConnected) {
				n.mu.Lock()
				n.known.postpone(target.ID, time.Now(), n.timing.retryMin)
				n.mu.Unlock()
			}
		})
	}
	attempts.Wait()
	return len(targets) < missing
}

func (n *Node) chooseNeighbours(now time.Time) (chosen []network.Relay, missing int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	missing = wantedNeighbours
	subnets := map[netip.Prefix]int{}
	for _, p := range n.peers {
		if p.outgoing && p.neighbour {
			missing--
			subnets[subnetOf(p.ip)]++
		}
	}
	if missing <= 0 {
		return nil, 0
	}
	candidates := make([]*knownServer, 0, len(n.known.servers))
	for id, s := range n.known.servers {
		if _, banned := n.banned.get(id, now); id != n.id && !banned && (n.peers[id] == nil || n.peers[id].visit) && !now.Before(s.retryAt) {
			candidates = append(candidates, s)
		}
	}
	rand.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	for _, s := range candidates {
		if len(chosen) == missing {
			break
		}
		addr := s.Addrs[rand.N(len(s.Addrs))]
		subnet := subnetOf(addr.Addr())
		if !n.allowLocal && subnets[subnet] >= maxPerSubnet {
			continue
		}
		subnets[subnet]++
		chosen = append(chosen, network.Relay{Addr: addr.String(), ID: s.ID})
	}
	return chosen, missing
}

func (n *Node) allowedIP(ip netip.Addr) bool {
	return n.allowLocal && ip.IsValid() && !ip.IsUnspecified() && !ip.IsMulticast() || network.IsPublic(ip)
}

// rolesText needs Node.mu.
func (n *Node) rolesText() string {
	var names []string
	for _, role := range n.own.Roles {
		names = append(names, string(role))
	}
	return strings.Join(names, ", ")
}

// Status describes the node for the owner of the server.
func (n *Node) Status() string {
	mail := n.mailStatus()
	n.mu.Lock()
	defer n.mu.Unlock()
	mode := "not checked yet"
	if len(n.own.Addrs) > 0 {
		mode = fmt.Sprintf("reachable at %v", n.own.Addrs)
	} else if n.addressKnown {
		mode = fmt.Sprintf("nobody can connect to TCP port %d from outside\n%s", n.port, strings.TrimSuffix(n.closedPort(n.port), "\n"))
	} else if n.seenLocally {
		mode = "not checked: the servers it is connected to are in the same local network"
	}
	text := fmt.Sprintf("id: %s\nroles: %s\naddress: %s\nknown servers: %d\nknown users: %d\nconnections: %d\n", n.id, n.rolesText(), mode, len(n.known.servers), n.addresses.len(), len(n.peers))
	for _, id := range n.sortedPeers() {
		p := n.peers[id]
		direction := "incoming"
		if p.outgoing {
			direction = "outgoing"
		}
		if p.visit {
			direction += ", to hand messages over"
		} else if !p.neighbour {
			direction += ", not a neighbour"
		}
		text += fmt.Sprintf("  %s %s (%s)\n", id, p.ip, direction)
	}
	for _, server := range n.bootstraps {
		if server.ID != n.id {
			state := "not registered"
			if n.registered[server.ID] {
				state = "registered"
			}
			text += fmt.Sprintf("bootstrap %s: %s\n", server.Addr, state)
		}
	}
	if len(n.blocks) > 0 {
		text += fmt.Sprintf("blocked by the owner: %d\n", len(n.blocks))
	}
	return text + n.treeStatus() + n.usersStatus() + mail
}
