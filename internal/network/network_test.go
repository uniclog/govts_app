package network

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var testNow = time.UnixMilli(1_798_000_000_000)

func at(offset time.Duration) int64 { return testNow.Add(offset).UnixMilli() }

func serverKey(n byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{n}, ed25519.SeedSize))
}

func chatKeys(t testing.TB, n byte) *ChatKeys {
	t.Helper()
	keys, err := DeriveChatKeys(bytes.Repeat([]byte{n}, ed25519.SeedSize))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func must[T any](t testing.TB) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func goodServer() Server {
	return Server{
		Addrs:   []netip.AddrPort{netip.MustParseAddrPort("203.0.113.5:4002"), netip.MustParseAddrPort("[2001:db8::5]:4002")},
		Roles:   []Role{RoleRelay, RoleDiscovery, RoleMailbox},
		Version: 1, Issued: at(0), Expires: at(ServerTTL),
	}
}

func goodUser() User {
	return User{
		Discovery: []ID{PublicID(serverKey(1)), PublicID(serverKey(2))},
		Mailbox:   []ID{PublicID(serverKey(1))},
		Version:   1, Since: at(-time.Hour), Issued: at(0), Expires: at(UserTTL),
	}
}

func recipient(t testing.TB, keys *ChatKeys) User {
	t.Helper()
	return must[User](t)(OpenUser(must[Signed](t)(SignUser(keys, goodUser(), testNow)), testNow))
}

func textTo(text string) Message {
	return Message{Type: MessageText, ID: NoteID{1}, Sent: at(0), Text: text}
}

func TestContactRoundTripAndTypos(t *testing.T) {
	id := chatKeys(t, 1).ID()
	contact := FormatContact(id)
	if len(contact) != len(contactPrefix)+56 {
		t.Fatalf("contact %q has %d characters", contact, len(contact))
	}
	for _, value := range []string{contact, strings.ToUpper(contact), "  " + contact + "\n"} {
		if got := must[ID](t)(ParseContact(value)); got != id {
			t.Fatalf("ParseContact(%q) returned another key", value)
		}
	}
	body := contact[len(contactPrefix):]
	for _, value := range []string{"", body, contactPrefix, contact[:len(contact)-1], contact + "a", contactPrefix + "1" + body[1:], FormatContact(ID{})} {
		if _, err := ParseContact(value); err == nil {
			t.Errorf("ParseContact accepted %q", value)
		}
	}
	// The checksum has 16 bits, so a single typo slips through once in 65536.
	missed := 0
	for i := range body {
		for _, letter := range "abcdefghijklmnopqrstuvwxyz234567" {
			if byte(letter) == body[i] {
				continue
			}
			if _, err := ParseContact(contactPrefix + body[:i] + string(letter) + body[i+1:]); err == nil {
				missed++
			}
		}
	}
	if missed > 1 {
		t.Errorf("%d one-letter typos were accepted", missed)
	}
}

func TestChatKeysDifferFromTheAccountKey(t *testing.T) {
	keys := chatKeys(t, 1)
	if keys.ID() == PublicID(serverKey(1)) {
		t.Error("the chat key is the account key")
	}
	if keys.ID() != chatKeys(t, 1).ID() || keys.EncKey() != chatKeys(t, 1).EncKey() {
		t.Error("the same seed gave different keys")
	}
	if keys.ID() == chatKeys(t, 2).ID() || keys.EncKey() == chatKeys(t, 2).EncKey() {
		t.Error("different seeds gave the same key")
	}
	if _, err := DeriveChatKeys(make([]byte, 31)); err == nil {
		t.Error("a short seed was accepted")
	}
}

// signedRecords has one good record of each type and the function to open it.
func signedRecords(t testing.TB) map[string]struct {
	signed Signed
	open   func(Signed, time.Time) error
} {
	t.Helper()
	ciphertext := must[[]byte](t)(Seal(chatKeys(t, 1), recipient(t, chatKeys(t, 2)), textTo("hi")))
	server, user, msg := serverKey(1), chatKeys(t, 2), MessageID(ciphertext)
	signed := must[Signed](t)
	return map[string]struct {
		signed Signed
		open   func(Signed, time.Time) error
	}{
		"server": {signed(SignServer(server, goodServer(), testNow)), func(s Signed, now time.Time) error { _, err := OpenServer(s, now); return err }},
		"user":   {signed(SignUser(user, goodUser(), testNow)), func(s Signed, now time.Time) error { _, err := OpenUser(s, now); return err }},
		"ticket": {signed(SignTicket(server, Ticket{User: user.ID(), Issued: at(0), Expires: at(TicketTTL)}, testNow)), func(s Signed, now time.Time) error { _, err := OpenTicket(s, now); return err }},
		"put":    {signed(SignPut(server, Put{Mailbox: PublicID(serverKey(2)), To: user.ID(), Expires: at(MessageTTL)}, ciphertext, testNow)), func(s Signed, now time.Time) error { _, err := OpenPut(s, ciphertext, now); return err }},
		"tree":   {signed(SignRoot(server, Root{Number: 7, Issued: at(0)}, testNow)), func(s Signed, now time.Time) error { _, err := OpenRoot(s, now); return err }},
		"reply":  {signed(SignReply(server, Reply{Msg: msg, Code: ReplyStored, Time: at(0)}, testNow)), func(s Signed, now time.Time) error { _, err := OpenReply(s, PublicID(server), msg, now); return err }},
	}
}

func TestRecordsRejectForgery(t *testing.T) {
	records := signedRecords(t)
	for name, record := range records {
		if err := record.open(record.signed, testNow); err != nil {
			t.Errorf("%s: a good record was rejected: %v", name, err)
		}
		// Replacing the signature by another key's keeps the body readable.
		forged := record.signed
		forged.Sig = ed25519.Sign(serverKey(9), signedBytes("sono-"+name+"-v1", forged.Body))
		if err := record.open(forged, testNow); !errors.Is(err, ErrSignature) {
			t.Errorf("%s signed by another key: %v", name, err)
		}
		changed := Signed{Body: append(bytes.Clone(record.signed.Body), ' '), Sig: record.signed.Sig}
		if err := record.open(changed, testNow); !errors.Is(err, ErrSignature) {
			t.Errorf("%s with a changed body: %v", name, err)
		}
		for _, broken := range []Signed{{}, {Body: record.signed.Body}, {Body: []byte("{}"), Sig: record.signed.Sig}, {Body: []byte("null"), Sig: record.signed.Sig}, {Body: make([]byte, MaxRecordBody+1), Sig: record.signed.Sig}} {
			if err := record.open(broken, testNow); !errors.Is(err, ErrInvalid) {
				t.Errorf("%s: malformed record: %v", name, err)
			}
		}
		for other, target := range records {
			if other != name && target.open(record.signed, testNow) == nil {
				t.Errorf("a %s was accepted as a %s", name, other)
			}
		}
	}
}

// The same body and key with the label of another type must not pass: the
// field names alone do not separate the types.
func TestLabelSeparatesRecordTypes(t *testing.T) {
	key, record := serverKey(1), goodServer()
	record.ID = PublicID(key)
	signed := must[Signed](t)(sign(labelUser, key, record))
	if _, err := OpenServer(signed, testNow); !errors.Is(err, ErrSignature) {
		t.Fatalf("a server record signed with the user label: %v", err)
	}
}

func TestRecordsExpire(t *testing.T) {
	for name, ttl := range map[string]time.Duration{"server": ServerTTL, "user": UserTTL, "ticket": TicketTTL, "put": MessageTTL} {
		record := signedRecords(t)[name]
		if err := record.open(record.signed, testNow.Add(ttl-time.Millisecond)); err != nil {
			t.Errorf("%s just before its end: %v", name, err)
		}
		if err := record.open(record.signed, testNow.Add(ttl)); !errors.Is(err, ErrExpired) {
			t.Errorf("%s after its end: %v", name, err)
		}
	}
	for _, name := range []string{"server", "user", "ticket", "reply"} {
		record := signedRecords(t)[name]
		if err := record.open(record.signed, testNow.Add(-ClockSkew)); err != nil {
			t.Errorf("%s within the clock difference: %v", name, err)
		}
		if err := record.open(record.signed, testNow.Add(-ClockSkew-time.Millisecond)); !errors.Is(err, ErrFuture) {
			t.Errorf("%s from the future: %v", name, err)
		}
	}
}

func TestServerRecordLimits(t *testing.T) {
	addr := netip.MustParseAddrPort
	grey := goodServer()
	grey.Addrs = nil
	if opened, err := OpenServer(must[Signed](t)(SignServer(serverKey(1), grey, testNow)), testNow); err != nil || opened.Reachable() {
		t.Errorf("a server without an address: %v", err)
	}
	unknown := goodServer()
	unknown.Roles = []Role{RoleRelay, "archive"}
	if opened, err := OpenServer(must[Signed](t)(SignServer(serverKey(1), unknown, testNow)), testNow); err != nil || !opened.Has("archive") {
		t.Errorf("a server with a role from a newer version: %v", err)
	}
	for name, change := range map[string]func(*Server){
		"no version":             func(s *Server) { s.Version = 0 },
		"three addresses":        func(s *Server) { s.Addrs = append(s.Addrs, addr("203.0.113.6:1")) },
		"two IPv4":               func(s *Server) { s.Addrs[1] = addr("203.0.113.6:1") },
		"no port":                func(s *Server) { s.Addrs[0] = addr("203.0.113.5:0") },
		"unspecified address":    func(s *Server) { s.Addrs[0] = addr("0.0.0.0:1") },
		"multicast address":      func(s *Server) { s.Addrs[0] = addr("224.0.0.1:1") },
		"IPv4 written as IPv6":   func(s *Server) { s.Addrs = []netip.AddrPort{addr("[::ffff:203.0.113.5]:1")} },
		"address with a zone":    func(s *Server) { s.Addrs = []netip.AddrPort{addr("[fe80::1%eth0]:1")} },
		"empty address":          func(s *Server) { s.Addrs[0] = netip.AddrPort{} },
		"no roles":               func(s *Server) { s.Roles = nil },
		"repeated role":          func(s *Server) { s.Roles = []Role{RoleRelay, RoleRelay} },
		"long role":              func(s *Server) { s.Roles = []Role{Role(strings.Repeat("a", maxTypeName+1))} },
		"bootstrap, no address":  func(s *Server) { s.Addrs, s.Roles = nil, []Role{RoleBootstrap} },
		"longer than allowed":    func(s *Server) { s.Expires++ },
		"expires before issuing": func(s *Server) { s.Expires = s.Issued },
	} {
		record := goodServer()
		change(&record)
		rejects(t, name, labelServer, serverKey(1), record, func(s Signed) error { _, err := OpenServer(s, testNow); return err },
			func(r *Server) { r.ID = PublicID(serverKey(1)) })
	}
}

func TestUserRecordLimits(t *testing.T) {
	keys := chatKeys(t, 1)
	id := func(n byte) ID { return PublicID(serverKey(n)) }
	for name, change := range map[string]func(*User){
		"no version":            func(u *User) { u.Version = 0 },
		"no encryption key":     func(u *User) { u.Enc = EncKey{} },
		"no discovery":          func(u *User) { u.Discovery = nil },
		"repeated discovery":    func(u *User) { u.Discovery = []ID{id(1), id(1)} },
		"no mailbox":            func(u *User) { u.Mailbox = nil },
		"repeated mailbox":      func(u *User) { u.Mailbox = []ID{id(1), id(1)} },
		"empty mailbox":         func(u *User) { u.Mailbox = []ID{{}} },
		"no time of the change": func(u *User) { u.Since = 0 },
		"change after issuing":  func(u *User) { u.Since = u.Issued + 1 },
		"longer than allowed":   func(u *User) { u.Expires++ },
	} {
		record := goodUser()
		record.Enc = keys.EncKey()
		change(&record)
		rejects(t, name, labelUser, keys.sign, record, func(s Signed) error { _, err := OpenUser(s, testNow); return err },
			func(r *User) { r.Key = keys.ID() })
	}
}

func TestUserRecordHoldsManyServers(t *testing.T) {
	record := goodUser()
	record.Discovery = nil
	for n := range byte(40) {
		record.Discovery = append(record.Discovery, PublicID(serverKey(n+1)))
	}
	record.Mailbox = record.Discovery
	signed := must[Signed](t)(SignUser(chatKeys(t, 1), record, testNow))
	if opened, err := OpenUser(signed, testNow); err != nil || len(opened.Mailbox) != 40 {
		t.Fatalf("opened %d servers: %v", len(opened.Mailbox), err)
	}
}

// rejects signs a bad record the way a dishonest owner would, past the checks
// of the Sign functions, and expects it not to open.
func rejects[T checker](t *testing.T, name, label string, key ed25519.PrivateKey, record T, open func(Signed) error, own func(*T)) {
	t.Helper()
	own(&record)
	if err := open(must[Signed](t)(sign(label, key, record))); !errors.Is(err, ErrInvalid) {
		t.Errorf("%s: %v", name, err)
	}
	if err := record.check(testNow); !errors.Is(err, ErrInvalid) {
		t.Errorf("%s would be signed: %v", name, err)
	}
}

func TestPutBelongsToItsCiphertext(t *testing.T) {
	to := recipient(t, chatKeys(t, 2))
	first := must[[]byte](t)(Seal(chatKeys(t, 1), to, textTo("one")))
	second := must[[]byte](t)(Seal(chatKeys(t, 1), to, textTo("two")))
	put := Put{Mailbox: PublicID(serverKey(2)), To: to.Key, Expires: at(time.Hour)}
	signed := must[Signed](t)(SignPut(serverKey(1), put, first, testNow))
	opened := must[Put](t)(OpenPut(signed, first, testNow))
	if opened.Origin != PublicID(serverKey(1)) || opened.Msg != MessageID(first) || opened.To != to.Key {
		t.Errorf("opened %+v", opened)
	}
	if _, err := OpenPut(signed, second, testNow); !errors.Is(err, ErrInvalid) {
		t.Errorf("another ciphertext: %v", err)
	}
	put.Expires = at(MessageTTL + ClockSkew + time.Millisecond)
	if _, err := SignPut(serverKey(1), put, first, testNow); !errors.Is(err, ErrInvalid) {
		t.Errorf("a request to keep for too long: %v", err)
	}
}

func TestRootRecordPeriod(t *testing.T) {
	signed := must[Signed](t)(SignRoot(serverKey(1), Root{Number: 7, Issued: at(0)}, testNow))
	if _, err := OpenRoot(signed, testNow.Add(RootTTL)); !errors.Is(err, ErrExpired) {
		t.Errorf("an old record: %v", err)
	}
	if _, err := OpenRoot(signed, testNow.Add(-ClockSkew-time.Second)); !errors.Is(err, ErrFuture) {
		t.Errorf("a record from the future: %v", err)
	}
	if _, err := SignRoot(serverKey(1), Root{Issued: at(0)}, testNow); err == nil {
		t.Error("signed a record without a number")
	}
}

func TestReplyBelongsToItsRequest(t *testing.T) {
	mailbox, msg := PublicID(serverKey(1)), MsgID{1}
	signed := must[Signed](t)(SignReply(serverKey(1), Reply{Msg: msg, Code: ReplyNotHere, Time: at(0)}, testNow))
	if reply := must[Reply](t)(OpenReply(signed, mailbox, msg, testNow)); reply.Code != ReplyNotHere {
		t.Errorf("code %q", reply.Code)
	}
	if _, err := OpenReply(signed, mailbox, MsgID{2}, testNow); err == nil {
		t.Error("an answer about another message was accepted")
	}
	// A relay on the way signs a reply with its own key.
	if _, err := OpenReply(signed, PublicID(serverKey(2)), msg, testNow); err == nil {
		t.Error("an answer of another server was accepted")
	}
	if _, err := SignReply(serverKey(1), Reply{Msg: msg, Code: "no_route", Time: at(0)}, testNow); err == nil {
		t.Error("an unknown code was signed")
	}
}

func TestMessageRoundTrip(t *testing.T) {
	alice, bob := chatKeys(t, 1), chatKeys(t, 2)
	to := recipient(t, bob)
	receipt := Message{Type: MessageReceipt, ID: NoteID{2}, Sent: at(0), IDs: make([]NoteID, MaxReceiptIDs)}
	for i := range receipt.IDs {
		receipt.IDs[i] = NewNoteID()
	}
	named := textTo("Привет, <b>Игорь</b> & Co\n👋")
	named.Name = "Иван"
	for name, message := range map[string]Message{
		"text": named, "receipt": receipt,
		"type of a newer version": {Type: "call-invite", ID: NoteID{3}, Sent: at(0)},
	} {
		ciphertext := must[[]byte](t)(Seal(alice, to, message))
		got := must[Message](t)(Open(bob, ciphertext))
		if got.From != alice.ID() || got.To != bob.ID() || got.ID != message.ID || got.Text != message.Text || got.Name != message.Name || len(got.IDs) != len(message.IDs) {
			t.Errorf("%s: got %+v", name, got)
		}
		if got.Known() != (message.Type != "call-invite") {
			t.Errorf("%s: Known() = %v", name, got.Known())
		}
	}
}

func TestLongestMessagesFit(t *testing.T) {
	to := recipient(t, chatKeys(t, 2))
	for _, unit := range []string{"a", "\n", `"`, `\`, "<", "\u2028", "Ж", "👋"} {
		message := textTo("." + strings.Repeat(unit, (MaxText-1)/len(unit)))
		message.Name = strings.Repeat(`"`, MaxSenderName)
		ciphertext, err := Seal(chatKeys(t, 1), to, message)
		if err != nil {
			t.Errorf("%q: %v", unit, err)
			continue
		}
		if got, err := Open(chatKeys(t, 2), ciphertext); err != nil || got.Text != message.Text {
			t.Errorf("%q did not survive: %v", unit, err)
		}
	}
}

func TestCiphertextHidesTheLength(t *testing.T) {
	to := recipient(t, chatKeys(t, 2))
	short := must[[]byte](t)(Seal(chatKeys(t, 1), to, textTo("да")))
	longer := must[[]byte](t)(Seal(chatKeys(t, 1), to, textTo("нет, позже")))
	if len(short) != len(longer) {
		t.Errorf("lengths %d and %d", len(short), len(longer))
	}
	if again := must[[]byte](t)(Seal(chatKeys(t, 1), to, textTo("да"))); bytes.Equal(short, again) {
		t.Error("the same message gave the same ciphertext")
	}
}

func TestOpenRejectsForeignMessages(t *testing.T) {
	alice, bob, carol := chatKeys(t, 1), chatKeys(t, 2), chatKeys(t, 3)
	ciphertext := must[[]byte](t)(Seal(alice, recipient(t, bob), textTo("секрет")))
	if _, err := Open(carol, ciphertext); !errors.Is(err, ErrDecrypt) {
		t.Errorf("another user's message: %v", err)
	}
	for _, i := range []int{0, 31, 32, len(ciphertext) - 1} {
		damaged := bytes.Clone(ciphertext)
		damaged[i] ^= 1
		if _, err := Open(bob, damaged); !errors.Is(err, ErrDecrypt) {
			t.Errorf("byte %d damaged: %v", i, err)
		}
	}
	for _, size := range []int{0, sealOverhead, len(ciphertext) - 1, MaxCiphertext + 1} {
		if _, err := Open(bob, make([]byte, size)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%d bytes: %v", size, err)
		}
	}

	// Bob seals Alice's signed message again, now for Carol.
	reseal := func(message Message, signer *ChatKeys) []byte {
		signed := must[Signed](t)(sign(labelMessage, signer.sign, message))
		return must[[]byte](t)(seal(carol.ID(), carol.EncKey(), must[[]byte](t)(encodeJSON(signed))))
	}
	message := textTo("секрет")
	message.From, message.To = alice.ID(), bob.ID()
	if _, err := Open(carol, reseal(message, alice)); !errors.Is(err, ErrRecipient) {
		t.Errorf("a passed-on message: %v", err)
	}
	message.To = carol.ID()
	if _, err := Open(carol, reseal(message, bob)); !errors.Is(err, ErrSignature) {
		t.Errorf("a message in Alice's name signed by Bob: %v", err)
	}
	message.Text = "\x1b[31m"
	if _, err := Open(carol, reseal(message, alice)); !errors.Is(err, ErrInvalid) {
		t.Errorf("control characters: %v", err)
	}
}

func TestSealRejectsBadMessages(t *testing.T) {
	to := recipient(t, chatKeys(t, 2))
	change := func(f func(*Message)) Message { m := textTo("hi"); f(&m); return m }
	for name, message := range map[string]Message{
		"no type":            change(func(m *Message) { m.Type = "" }),
		"no number":          change(func(m *Message) { m.ID = NoteID{} }),
		"no time":            change(func(m *Message) { m.Sent = 0 }),
		"blank text":         change(func(m *Message) { m.Text = " \n" }),
		"long text":          change(func(m *Message) { m.Text = strings.Repeat("a", MaxText+1) }),
		"broken UTF-8":       change(func(m *Message) { m.Text = "\xff" }),
		"long name":          change(func(m *Message) { m.Name = strings.Repeat("a", MaxSenderName+1) }),
		"name of two lines":  change(func(m *Message) { m.Name = "a\nb" }),
		"text with receipts": change(func(m *Message) { m.IDs = []NoteID{{1}} }),
		"empty receipt":      change(func(m *Message) { m.Type, m.Text = MessageReceipt, "" }),
		"receipt with text":  change(func(m *Message) { m.Type, m.IDs = MessageReceipt, []NoteID{{1}} }),
		"too many receipts":  change(func(m *Message) { m.Type, m.Text, m.IDs = MessageReceipt, "", make([]NoteID, MaxReceiptIDs+1) }),
	} {
		if _, err := Seal(chatKeys(t, 1), to, message); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
