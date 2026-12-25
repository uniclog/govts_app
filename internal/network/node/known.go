package node

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

const (
	maxKnown = 1000
	// maxKnownBootstrap is how many a bootstrap remembers. Its file then has
	// about 6 MB.
	maxKnownBootstrap = 10_000
	// forgetAfter is when a server that nobody has seen is dropped.
	forgetAfter = 30 * 24 * time.Hour
	// trustAfter is how long we must know a server to raise its limits.
	trustAfter = 72 * time.Hour
	maxBackoff = time.Hour
)

// knownServer is a server with an address. The address and key outlive the
// signed record: a server that was off for a week can still find its way back,
// because the key proves who answers there.
type knownServer struct {
	ID    network.ID       `json:"id"`
	Addrs []netip.AddrPort `json:"addrs"`
	// Proven is when we first saw the server prove its key at its address.
	// It is zero while we only heard of it.
	Proven time.Time `json:"proven,omitzero"`
	Seen   time.Time `json:"seen"`
	// Record is the server's own record. It may have expired.
	Record network.Signed `json:"record"`

	version int64
	expires time.Time
	mailbox bool
	fails   int
	retryAt time.Time
}

// known are the servers this one can connect to. The caller does the locking.
type known struct {
	path    string // empty keeps them in memory only
	allowed func(netip.Addr) bool
	servers map[network.ID]*knownServer
	changed bool
	// bootstrap keeps the addresses of the whole network for newcomers.
	bootstrap bool
	blocked   func(network.ID) bool // nil when nobody is
}

func (k *known) limit() int {
	if k.bootstrap {
		return maxKnownBootstrap
	}
	return maxKnown
}

// load reads the saved list.
func (k *known) load(now time.Time) error {
	if k.path == "" {
		return nil
	}
	data, err := os.ReadFile(k.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved []*knownServer
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	for _, s := range saved {
		if s == nil || s.ID.IsZero() || now.Sub(s.Seen) > forgetAfter || len(k.servers) >= k.limit() || k.isBlocked(s.ID) {
			continue
		}
		if s.Addrs = k.reachable(s.Addrs); len(s.Addrs) == 0 {
			continue
		}
		if record, err := network.OpenServer(s.Record, now); err == nil && record.ID == s.ID {
			s.version, s.expires, s.mailbox = record.Version, time.UnixMilli(record.Expires), record.Has(network.RoleMailbox)
		}
		k.servers[s.ID] = s
	}
	return nil
}

func (k *known) isBlocked(id network.ID) bool { return k.blocked != nil && k.blocked(id) }

func (k *known) remove(id network.ID) {
	if k.servers[id] != nil {
		delete(k.servers, id)
		k.changed = true
	}
}

// saveFile replaces a file at once, so a crash leaves the old or the new one.
func saveFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	file, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// encode returns what to save, or nil when nothing has changed.
func (k *known) encode() []byte {
	if k.path == "" || !k.changed {
		return nil
	}
	k.changed = false
	all := make([]*knownServer, 0, len(k.servers))
	for _, s := range k.servers {
		all = append(all, s)
	}
	data, err := json.Marshal(all)
	if err != nil {
		return nil
	}
	return data
}

func (k *known) reachable(addrs []netip.AddrPort) []netip.AddrPort {
	var result []netip.AddrPort
	for _, addr := range addrs {
		if addr.IsValid() && addr.Port() != 0 && k.allowed(addr.Addr()) && len(result) < network.MaxServerAddrs {
			result = append(result, addr)
		}
	}
	return result
}

// learn remembers a server from its checked record. Servers without an address
// are not kept: nobody can connect to them.
func (k *known) learn(record network.Server, signed network.Signed, now time.Time) {
	if k.isBlocked(record.ID) {
		return
	}
	addrs := k.reachable(record.Addrs)
	s := k.servers[record.ID]
	if len(addrs) == 0 {
		if s != nil && record.Version > s.version {
			delete(k.servers, record.ID) // it can no longer be reached
			k.changed = true
		}
		return
	}
	if s == nil {
		if len(k.servers) >= k.limit() && !k.dropWorst(now) {
			return
		}
		s = &knownServer{ID: record.ID}
		k.servers[record.ID] = s
	} else if record.Version <= s.version {
		return
	}
	if !slices.Equal(s.Addrs, addrs) {
		s.fails, s.retryAt = 0, time.Time{}
	}
	s.Addrs, s.Record, s.version, s.expires = addrs, signed, record.Version, time.UnixMilli(record.Expires)
	s.Seen, s.mailbox = now, record.Has(network.RoleMailbox)
	k.changed = true
}

// dropWorst makes room by dropping a server we only heard of. Servers that
// proved their key stay, so a stranger's list cannot push them out. Only a
// bootstrap gives up those that have not registered for a day.
func (k *known) dropWorst(now time.Time) bool {
	var worst *knownServer
	for _, s := range k.servers {
		if s.Proven.IsZero() && (worst == nil || s.fails > worst.fails || (s.fails == worst.fails && s.Seen.Before(worst.Seen))) {
			worst = s
		}
	}
	if worst == nil && k.bootstrap {
		for _, s := range k.servers {
			if !now.Before(s.expires) && (worst == nil || s.Seen.Before(worst.Seen)) {
				worst = s
			}
		}
	}
	if worst == nil {
		return false
	}
	delete(k.servers, worst.ID)
	return true
}

func (k *known) proved(id network.ID, now time.Time) {
	if s := k.servers[id]; s != nil {
		if s.Proven.IsZero() {
			s.Proven = now
		}
		s.Seen = now
		k.changed = true
	}
}

// postpone puts off the next attempt to connect, longer after each failure.
func (k *known) postpone(id network.ID, now time.Time, least time.Duration) {
	if s := k.servers[id]; s != nil {
		s.fails++
		pause := min(maxBackoff, least<<min(s.fails-1, 20))
		if pause <= 0 {
			pause = maxBackoff
		}
		if next := now.Add(pause + rand.N(pause/5+1)); next.After(s.retryAt) {
			s.retryAt = next
		}
	}
}

// disconnected puts off the next attempt after a connection we opened ended.
// Only one that lasted clears the failures: a server that accepts and hangs up
// at once must not be called again and again.
func (k *known) disconnected(id network.ID, since, now time.Time, least time.Duration) {
	if s := k.servers[id]; s != nil && now.Sub(since) >= time.Minute {
		s.fails = 0
	}
	k.postpone(id, now, least)
}

// trusted reports whether the server has had an address for days. One without
// an address never earns it: such servers are too easy to make.
func (k *known) trusted(id network.ID, now time.Time) bool {
	s := k.servers[id]
	return s != nil && !s.Proven.IsZero() && now.Sub(s.Proven) >= trustAfter
}

func (k *known) forgetOld(now time.Time) {
	for id, s := range k.servers {
		if now.Sub(s.Seen) > forgetAfter {
			delete(k.servers, id)
			k.changed = true
		}
	}
}

// record returns the server's record while it is valid.
func (k *known) record(id network.ID, now time.Time) (network.Signed, bool) {
	s := k.servers[id]
	if s == nil || !now.Before(s.expires) {
		return network.Signed{}, false
	}
	return s.Record, true
}

// mailboxes returns random servers that keep mail for users of others.
func (k *known) mailboxes(count int, now time.Time) []network.Signed {
	records := []network.Signed{}
	for _, s := range k.servers {
		// A server we only heard of may not exist.
		if s.mailbox && !s.Proven.IsZero() && now.Before(s.expires) && len(records) < count {
			records = append(records, s.Record)
		}
	}
	return records
}

// sample returns records of random servers for another one to choose from.
func (k *known) sample(count, maxBytes int, except network.ID, now time.Time) []network.Signed {
	var records []network.Signed
	// Go visits a map in a random enough order to spread the load.
	for id, s := range k.servers {
		if id == except || !now.Before(s.expires) {
			continue
		}
		size := (len(s.Record.Body)+len(s.Record.Sig))*4/3 + 40
		if len(records) >= count || size > maxBytes {
			break
		}
		maxBytes -= size
		records = append(records, s.Record)
	}
	return records
}
