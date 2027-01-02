package network

import (
	"crypto/ed25519"
	"crypto/sha256"
	"net/netip"
	"slices"
	"time"
)

const (
	labelServer = "sono-server-v1"
	labelUser   = "sono-user-v1"
	labelTicket = "sono-ticket-v1"
	labelPut    = "sono-put-v1"
	labelReply  = "sono-reply-v1"
	labelTree   = "sono-tree-v1"
)

// Role is something a server does for the network.
type Role string

const (
	RoleRelay     Role = "relay"
	RoleDiscovery Role = "discovery"
	RoleMailbox   Role = "mailbox"
	RoleBootstrap Role = "bootstrap"
)

// Server describes a server and is signed by it. Roles this version does not
// know are kept: a newer server may have them.
type Server struct {
	ID ID `json:"id"`
	// Addrs has at most one IPv4 and one IPv6 address. It is empty when the
	// server cannot be reached from outside.
	Addrs []netip.AddrPort `json:"addrs"`
	// Voice contains only UDP endpoints confirmed by a neighbouring node.
	Voice   []netip.AddrPort `json:"voice,omitempty"`
	Roles   []Role           `json:"roles"`
	Version int64            `json:"version"`
	Issued  int64            `json:"issued"`
	Expires int64            `json:"expires"`
}

// Has reports whether the server has the role.
func (s Server) Has(role Role) bool { return slices.Contains(s.Roles, role) }

// Reachable reports whether the server accepts connections from outside.
func (s Server) Reachable() bool { return len(s.Addrs) > 0 }

func (s Server) check(now time.Time) error {
	if s.Version <= 0 {
		return invalid("wrong version")
	}
	if len(s.Addrs) > MaxServerAddrs {
		return invalid("too many addresses")
	}
	if len(s.Voice) > MaxServerAddrs {
		return invalid("too many voice addresses")
	}
	for _, addr := range s.Voice {
		if !addr.IsValid() || addr.Port() == 0 || !IsPublic(addr.Addr()) || addr.Addr().Is4In6() || addr.Addr().Zone() != "" {
			return invalid("wrong voice address")
		}
	}
	for i, addr := range s.Addrs {
		ip := addr.Addr()
		// A mapped or zoned address would be a second spelling of another one.
		if !addr.IsValid() || addr.Port() == 0 || ip.IsUnspecified() || ip.IsMulticast() || ip.Is4In6() || ip.Zone() != "" {
			return invalid("wrong address")
		}
		if i > 0 && ip.Is4() == s.Addrs[0].Addr().Is4() {
			return invalid("two addresses of one kind")
		}
	}
	if len(s.Roles) == 0 || len(s.Roles) > MaxServerRoles {
		return invalid("wrong number of roles")
	}
	for i, role := range s.Roles {
		if role == "" || len(role) > maxTypeName || slices.Contains(s.Roles[:i], role) {
			return invalid("wrong role")
		}
	}
	if s.Has(RoleBootstrap) && !s.Reachable() {
		return invalid("a bootstrap needs an address")
	}
	return checkPeriod(s.Issued, s.Expires, ServerTTL, now)
}

// SignServer signs a server's own record. The ID is taken from the key.
func SignServer(key ed25519.PrivateKey, record Server, now time.Time) (Signed, error) {
	return signRecord(labelServer, key, record, func(r *Server, id ID) { r.ID = id }, now)
}

// OpenServer checks a server record and returns it.
func OpenServer(signed Signed, now time.Time) (Server, error) {
	return openRecord(labelServer, signed, func(r *Server) ID { return r.ID }, now)
}

// User tells where to find a user and how to encrypt for them. The user signs
// it, so no server can send their messages elsewhere. It names servers by ID
// only: a server's new address does not change its users' records.
type User struct {
	Key       ID     `json:"key"`
	Enc       EncKey `json:"enc"`
	Discovery []ID   `json:"discovery"`
	Mailbox   []ID   `json:"mailbox"`
	Version   int64  `json:"version"`
	// Since is when the list of servers last changed.
	Since   int64 `json:"since"`
	Issued  int64 `json:"issued"`
	Expires int64 `json:"expires"`
}

func (u User) check(now time.Time) error {
	if u.Version <= 0 {
		return invalid("wrong version")
	}
	if u.Enc.IsZero() {
		return invalid("no encryption key")
	}
	if err := checkIDs(u.Discovery); err != nil {
		return err
	}
	if err := checkIDs(u.Mailbox); err != nil {
		return err
	}
	if u.Since <= 0 || u.Since > u.Issued {
		return invalid("wrong time of the last change")
	}
	return checkPeriod(u.Issued, u.Expires, UserTTL, now)
}

// SignUser signs the user's own record. Both keys are taken from keys.
func SignUser(keys *ChatKeys, record User, now time.Time) (Signed, error) {
	record.Enc = keys.EncKey()
	return signRecord(labelUser, keys.sign, record, func(r *User, id ID) { r.Key = id }, now)
}

// OpenUser checks a user record and returns it.
func OpenUser(signed Signed, now time.Time) (User, error) {
	return openRecord(labelUser, signed, func(r *User) ID { return r.Key }, now)
}

// Root is the word of a tree's root that it is alive. Each next record has a
// higher number.
type Root struct {
	ID     ID    `json:"id"`
	Number int64 `json:"number"`
	Issued int64 `json:"issued"`
}

func (r Root) check(now time.Time) error {
	if r.Number <= 0 {
		return invalid("wrong number")
	}
	return checkPeriod(r.Issued, r.Issued+RootTTL.Milliseconds(), RootTTL, now)
}

// SignRoot signs a root's record. The ID is taken from the key.
func SignRoot(key ed25519.PrivateKey, record Root, now time.Time) (Signed, error) {
	return signRecord(labelTree, key, record, func(r *Root, id ID) { r.ID = id }, now)
}

// OpenRoot checks a root's record. Whether the signer is a root at all is for
// the caller to decide.
func OpenRoot(signed Signed, now time.Time) (Root, error) {
	return openRecord(labelTree, signed, func(r *Root) ID { return r.ID }, now)
}

// Ticket is a Discovery server's word that the user has an account there.
// With it the user opens a mailbox on another server.
type Ticket struct {
	User      ID    `json:"user"`
	Discovery ID    `json:"discovery"`
	Issued    int64 `json:"issued"`
	Expires   int64 `json:"expires"`
}

func (t Ticket) check(now time.Time) error {
	if t.User.IsZero() {
		return invalid("no user")
	}
	return checkPeriod(t.Issued, t.Expires, TicketTTL, now)
}

// SignTicket signs a ticket. Discovery is taken from the key.
func SignTicket(key ed25519.PrivateKey, record Ticket, now time.Time) (Signed, error) {
	return signRecord(labelTicket, key, record, func(r *Ticket, id ID) { r.Discovery = id }, now)
}

// OpenTicket checks a ticket and returns it. The caller decides whether it
// trusts the Discovery server and compares User with whoever showed the ticket.
func OpenTicket(signed Signed, now time.Time) (Ticket, error) {
	return openRecord(labelTicket, signed, func(r *Ticket) ID { return r.Discovery }, now)
}

// MsgID identifies a ciphertext: it is its SHA-256. Servers drop repeated
// messages by it and never see the sender's own message ID.
type MsgID [sha256.Size]byte

func (id MsgID) MarshalText() ([]byte, error)     { return encodeText(id[:]), nil }
func (id *MsgID) UnmarshalText(text []byte) error { return decodeText(id[:], text) }

// Put asks a mailbox to keep a message. The first relay signs it. The sender
// is not named: only the recipient learns who wrote.
type Put struct {
	Origin  ID    `json:"origin"`
	Mailbox ID    `json:"mailbox"`
	To      ID    `json:"to"`
	Msg     MsgID `json:"msg"`
	Expires int64 `json:"expires"`
}

func (p Put) check(now time.Time) error {
	if p.Mailbox.IsZero() || p.To.IsZero() || p.Msg == (MsgID{}) {
		return invalid("incomplete request")
	}
	if p.Expires <= now.UnixMilli() {
		return ErrExpired
	}
	if p.Expires > now.Add(MessageTTL+ClockSkew).UnixMilli() {
		return invalid("wrong period")
	}
	return nil
}

// SignPut signs a request to keep ciphertext. Origin is taken from the key
// and Msg from the ciphertext.
func SignPut(key ed25519.PrivateKey, record Put, ciphertext []byte, now time.Time) (Signed, error) {
	if err := CheckCiphertext(ciphertext); err != nil {
		return Signed{}, err
	}
	record.Msg = MessageID(ciphertext)
	return signRecord(labelPut, key, record, func(r *Put, id ID) { r.Origin = id }, now)
}

// OpenPut checks a request together with the ciphertext it came with. Every
// server on the way does this, so nobody can replace the ciphertext.
func OpenPut(signed Signed, ciphertext []byte, now time.Time) (Put, error) {
	if err := CheckCiphertext(ciphertext); err != nil {
		return Put{}, err
	}
	record, err := openRecord(labelPut, signed, func(r *Put) ID { return r.Origin }, now)
	if err != nil {
		return Put{}, err
	}
	if record.Msg != MessageID(ciphertext) {
		return Put{}, invalid("the ciphertext was replaced")
	}
	return record, nil
}

// ReplyCode is a mailbox's final answer to a Put.
type ReplyCode string

const (
	ReplyStored  ReplyCode = "stored"
	ReplyNotHere ReplyCode = "not_here"
	ReplyFull    ReplyCode = "full"
	ReplyInvalid ReplyCode = "invalid"
)

// Reply is signed by the mailbox, so a relay on the way cannot claim that a
// message was stored or refused.
type Reply struct {
	Server ID        `json:"server"`
	Msg    MsgID     `json:"msg"`
	Code   ReplyCode `json:"code"`
	Time   int64     `json:"time"`
}

func (r Reply) check(now time.Time) error {
	switch r.Code {
	case ReplyStored, ReplyNotHere, ReplyFull, ReplyInvalid:
	default:
		return invalid("unknown reply code")
	}
	if r.Time <= 0 {
		return invalid("no time")
	}
	if r.Time > now.Add(ClockSkew).UnixMilli() {
		return ErrFuture
	}
	return nil
}

// SignReply signs a mailbox's answer. Server is taken from the key.
func SignReply(key ed25519.PrivateKey, record Reply, now time.Time) (Signed, error) {
	return signRecord(labelReply, key, record, func(r *Reply, id ID) { r.Server = id }, now)
}

// OpenReply checks that signed is the answer of this mailbox about this
// message.
func OpenReply(signed Signed, mailbox ID, msg MsgID, now time.Time) (Reply, error) {
	record, err := openRecord(labelReply, signed, func(r *Reply) ID { return r.Server }, now)
	if err != nil {
		return Reply{}, err
	}
	if record.Server != mailbox || record.Msg != msg {
		return Reply{}, invalid("an answer to another request")
	}
	return record, nil
}

type checker interface{ check(now time.Time) error }

// signRecord refuses to sign what the other side would reject.
func signRecord[T checker](label string, key ed25519.PrivateKey, record T, setSigner func(*T, ID), now time.Time) (Signed, error) {
	if len(key) != ed25519.PrivateKeySize {
		return Signed{}, invalid("no signing key")
	}
	setSigner(&record, PublicID(key))
	if err := record.check(now); err != nil {
		return Signed{}, err
	}
	return sign(label, key, record)
}

func openRecord[T checker](label string, signed Signed, signer func(*T) ID, now time.Time) (T, error) {
	var none T
	record, err := open(label, signed, signer)
	if err != nil {
		return none, err
	}
	if err := record.check(now); err != nil {
		return none, err
	}
	return record, nil
}
