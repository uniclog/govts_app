package client

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"uniclog.io/sonoryx/internal/network"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testKeys(t *testing.T, n byte) *network.ChatKeys {
	t.Helper()
	keys, err := network.DeriveChatKeys(bytes.Repeat([]byte{n}, ed25519.SeedSize))
	must(t, err)
	return keys
}

func testStore(t *testing.T) *store {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), "friends.db"), testKeys(t, 1).ID())
	must(t, err)
	t.Cleanup(func() { _ = s.close() })
	return s
}

func (s *store) addFriend(key network.ID, name string, now time.Time) error {
	return s.acceptFriend(key, name, now, true)
}

func (s *store) addText(peer network.ID, text string, files []network.File, now time.Time) (Note, error) {
	note, _, err := s.addTextOnce(peer, SendRequest{Text: text}, files, now)
	return note, err
}

func userRecord(t *testing.T, keys *network.ChatKeys, now time.Time) network.User {
	t.Helper()
	servers := []network.ID{testKeys(t, 99).ID()}
	signed, err := network.SignUser(keys, network.User{Discovery: servers, Mailbox: servers, Version: 1,
		Since: now.UnixMilli(), Issued: now.UnixMilli(), Expires: now.Add(time.Hour).UnixMilli()}, now)
	must(t, err)
	user, err := network.OpenUser(signed, now)
	must(t, err)
	return user
}

func incoming(from network.ID, sent time.Time, text string) network.Message {
	return network.Message{Type: network.MessageText, ID: network.NewNoteID(), From: from, Sent: sent.UnixMilli(), Text: text}
}

func receiptFor(from network.ID, sent time.Time, ids ...network.NoteID) network.Message {
	return network.Message{Type: network.MessageReceipt, ID: network.NewNoteID(), From: from, Sent: sent.UnixMilli(), IDs: ids}
}

func TestOversizedRecordKeepsPublishedMailboxes(t *testing.T) {
	c := &Client{store: testStore(t), keys: testKeys(t, 1), servers: map[network.ID]server{}}
	for i := 1; i <= 60; i++ {
		id := testKeys(t, byte(i+1)).ID()
		c.servers[id] = server{Relay: network.Relay{ID: id}, ticket: network.Signed{Body: []byte{1}}, home: i, mailbox: true, until: time.Now().Add(time.Hour).UnixMilli()}
		before := c.signed
		err := c.updateRecord()
		if errors.Is(err, errRecordTooLarge) {
			state := c.State()
			if !bytes.Equal(c.signed.Body, before.Body) || state.Mailboxes != i-1 || state.Servers[i-1].Mailbox {
				t.Fatalf("incorrect published record after overflow: %d mailboxes", state.Mailboxes)
			}
			// A local unlink leaves a former server in the database while
			// it drains old mail. An absent server belongs to another device.
			removed := testKeys(t, 2).ID()
			c.servers[removed] = server{Relay: network.Relay{ID: removed}}
			must(t, c.updateRecord())
			if !slices.Contains(c.record.Mailbox, id) {
				t.Fatal("new mailbox did not fit after unlinking an old one")
			}
			return
		}
		must(t, err)
	}
	t.Fatal("test never reached the signed record limit")
}

func TestCiphertextStaysUntilTheReceiptIsLost(t *testing.T) {
	s, me, bob, now := testStore(t), testKeys(t, 1), testKeys(t, 2), time.Now()
	const repeat = 24 * time.Hour
	must(t, s.addFriend(bob.ID(), "Bob", now))
	note, err := s.addText(bob.ID(), "hello", nil, now)
	must(t, err)
	to := userRecord(t, bob, now)
	seal := func(at time.Time) (outgoing, network.MsgID) {
		t.Helper()
		queue, _, err := s.unsent(at)
		must(t, err)
		if len(queue) != 1 {
			t.Fatalf("%d messages in the queue", len(queue))
		}
		if queue[0].stored {
			must(t, s.unseal(queue[0], repeat))
		}
		send, ok, err := s.seal(queue[0], me, to)
		if err != nil || !ok {
			t.Fatalf("seal: %t, %v", ok, err)
		}
		opened, err := network.Open(bob, send.Ciphertext)
		if err != nil || opened.ID != note.ID || opened.Text != "hello" {
			t.Fatalf("opened %+v, %v", opened, err)
		}
		return queue[0], network.MessageID(send.Ciphertext)
	}
	_, first := seal(now)
	if _, again := seal(now); again != first {
		t.Error("the ciphertext changed before it was stored")
	}
	changed, err := s.storedAt(first, now.Add(repeat))
	if err != nil || changed == nil || changed.Status != Sent {
		t.Fatalf("stored: %+v, %v", changed, err)
	}
	if queue, next, _ := s.unsent(now); len(queue) != 0 || next.UnixMilli() != now.Add(repeat).UnixMilli() {
		t.Errorf("%d messages, next %v", len(queue), next)
	}
	// Bob is offline: mailboxes must not collect copies.
	later := now.Add(repeat + time.Second)
	o, same := seal(later)
	if same != first {
		t.Error("a new ciphertext for a person who is offline")
	}
	must(t, s.postpone(o.seq, later.Add(repeat)))
	// Bob writes something but does not confirm.
	if _, err := s.receive(incoming(bob.ID(), later.Add(time.Hour), "I am here"), later.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM outbox WHERE receipt=1`); err != nil {
		t.Fatal(err)
	}
	if _, other := seal(later.Add(repeat + time.Second)); other == first {
		t.Error("the same ciphertext although the receipt was lost")
	}
	got, err := s.receive(receiptFor(bob.ID(), now, note.ID, network.NewNoteID()), now)
	if err != nil || len(got.delivered) != 1 || got.delivered[0].Status != Delivered {
		t.Fatalf("receipt: %+v, %v", got, err)
	}
	if queue, _, _ := s.unsent(now.Add(1000 * time.Hour)); len(queue) != 0 {
		t.Error("a delivered message is still sent")
	}
}

func TestReceiptOfAnotherPersonChangesNothing(t *testing.T) {
	s, bob, eve, now := testStore(t), testKeys(t, 2).ID(), testKeys(t, 3).ID(), time.Now()
	must(t, s.addFriend(bob, "", now))
	must(t, s.addFriend(eve, "", now))
	note, err := s.addText(bob, "hello", nil, now)
	must(t, err)
	if got, err := s.receive(receiptFor(eve, now, note.ID), now); err != nil || len(got.delivered) != 0 {
		t.Errorf("%+v, %v", got, err)
	}
	if queue, _, _ := s.unsent(now); len(queue) != 1 {
		t.Error("the message left the queue")
	}
}

func TestMessageFailsAndIsSentAgain(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "", now))
	note, err := s.addText(bob, "hello", nil, now)
	must(t, err)
	if notes, err := s.failExpired(now.Add(network.MessageTTL - time.Minute)); err != nil || len(notes) != 0 {
		t.Fatalf("too early: %v, %v", notes, err)
	}
	late := now.Add(network.MessageTTL + time.Minute)
	notes, err := s.failExpired(late)
	if err != nil || len(notes) != 1 || notes[0].Status != Failed {
		t.Fatalf("%+v, %v", notes, err)
	}
	again, err := s.again(note.Number, late)
	if err != nil || again.ID != note.ID || again.Status != Waiting {
		t.Fatalf("%+v, %v", again, err)
	}
	if _, err := s.again(note.Number, late); !errors.Is(err, ErrNoMessage) {
		t.Errorf("sent twice: %v", err)
	}
	if queue, _, _ := s.unsent(late); len(queue) != 1 {
		t.Errorf("%d messages in the queue", len(queue))
	}
}

func TestRepeatedMessageIsShownOnce(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "", now))
	m := incoming(bob, now, "hello")
	first, err := s.receive(m, now)
	if err != nil || first.note == nil || !first.answer {
		t.Fatalf("%+v, %v", first, err)
	}
	must(t, s.deleteHistory(bob))
	second, err := s.receive(m, now)
	if err != nil || second.note != nil || !second.answer {
		t.Fatalf("a deleted message came back or was not confirmed: %+v, %v", second, err)
	}
	if queue, _, _ := s.unsent(now); len(queue) != 1 || !queue[0].receipt {
		t.Errorf("the queue has %+v", queue)
	}
}

func TestReceiptsGoTogether(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "", now))
	for i := range network.MaxReceiptIDs + 1 {
		if _, err := s.receive(incoming(bob, now, fmt.Sprint(i)), now); err != nil {
			t.Fatal(err)
		}
	}
	if queue, _, _ := s.unsent(now); len(queue) != 2 {
		t.Errorf("%d receipts for %d messages", len(queue), network.MaxReceiptIDs+1)
	}
}

func TestHistoryIsInOrderOfTime(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "", now))
	for _, m := range []struct {
		ago  time.Duration
		text string
	}{{time.Minute, "c"}, {3 * time.Minute, "a"}, {2 * time.Minute, "b"}, {-time.Hour, "from the future"}} {
		if _, err := s.receive(incoming(bob, now.Add(-m.ago), m.text), now); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	for before := int64(0); ; {
		page, err := s.history(bob, before, 2)
		must(t, err)
		if len(page) == 0 {
			break
		}
		for _, note := range page {
			got = append(got, note.Text)
			if note.Time > now.UnixMilli() {
				t.Errorf("%q is later than it was received", note.Text)
			}
		}
		before = page[len(page)-1].Number
	}
	if fmt.Sprint(got) != "[from the future c b a]" {
		t.Errorf("got %q", got)
	}
}

func TestRequestsAreLimited(t *testing.T) {
	s, now := testStore(t), time.Now()
	for i := range maxRequests + 5 {
		if _, err := s.receive(incoming(testKeys(t, byte(i+2)).ID(), now, "hi"), now); err != nil {
			t.Fatal(err)
		}
	}
	people, err := s.contacts()
	if err != nil || len(people) != maxRequests {
		t.Errorf("%d requests, %v", len(people), err)
	}
}

func TestDatabaseHasOneOwnerAndOneProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), "friends.db")
	first, err := openStore(path, testKeys(t, 1).ID())
	must(t, err)
	if second, err := openStore(path, testKeys(t, 1).ID()); err == nil {
		_ = second.close()
		t.Error("two programs opened one database")
	}
	must(t, first.close())
	if other, err := openStore(path, testKeys(t, 2).ID()); !errors.Is(err, ErrOtherUser) {
		if err == nil {
			_ = other.close()
		}
		t.Errorf("another key: %v", err)
	}
}

func TestBackup(t *testing.T) {
	bob, eve := testKeys(t, 2).ID(), testKeys(t, 3).ID()
	seed := bytes.Repeat([]byte{1}, ed25519.SeedSize)
	backup := Backup{Seed: seed, Name: "Ann", Created: 1,
		People:  []BackupPerson{{bob, "Bob", false}, {eve, "", true}},
		Servers: []BackupServer{{testKeys(t, 4).ID(), "192.0.2.1:9002"}}}
	if _, err := SealBackup(backup, "short"); !errors.Is(err, ErrShortPassword) {
		t.Errorf("a short password: %v", err)
	}
	data, err := SealBackup(backup, "пароль для копии")
	must(t, err)
	if bytes.Contains(data, []byte("Bob")) || bytes.Contains(data, seed) {
		t.Error("the copy can be read without the password")
	}
	opened, err := OpenBackup(data, "пароль для копии")
	if err != nil || fmt.Sprint(opened) != fmt.Sprint(backup) {
		t.Fatalf("%+v, %v", opened, err)
	}
	if _, err := OpenBackup(data, "пароль для копий"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("a wrong password: %v", err)
	}
	for _, i := range []int{0, len(backupMagic), headerSize - 1, headerSize + 3, len(data) - 1} {
		damaged := bytes.Clone(data)
		damaged[i] ^= 1
		if _, err := OpenBackup(damaged, "пароль для копии"); !errors.Is(err, ErrDamagedBackup) {
			t.Errorf("byte %d is damaged: %v", i, err)
		}
	}
	for _, size := range []int{0, 10, headerSize, len(data) - 1} {
		if _, err := OpenBackup(data[:size], "пароль для копии"); !errors.Is(err, ErrDamagedBackup) {
			t.Errorf("%d bytes: %v", size, err)
		}
	}
	// A made-up file asks for terabytes of memory.
	greedy := bytes.Clone(data[:len(data)-sha256.Size])
	binary.BigEndian.PutUint32(greedy[len(backupMagic)+4:], 1<<31)
	sum := sha256.Sum256(greedy)
	if _, err := OpenBackup(append(greedy, sum[:]...), "пароль для копии"); !errors.Is(err, ErrDamagedBackup) {
		t.Errorf("a greedy file: %v", err)
	}

	path := filepath.Join(t.TempDir(), "friends.db")
	must(t, opened.Import(path))
	must(t, opened.Import(path)) // twice is the same as once
	s, err := openStore(path, testKeys(t, 1).ID())
	must(t, err)
	defer s.close()
	people, err := s.contacts()
	must(t, err)
	servers, err := s.servers()
	must(t, err)
	if len(people) != 2 || len(servers) != 1 || servers[0].home != 1 {
		t.Errorf("people %+v, servers %+v", people, servers)
	}
	for _, p := range people {
		if p.Friend != (p.Key == bob) || p.Blocked != (p.Key == eve) {
			t.Errorf("%+v", p)
		}
	}
}

func TestUpgradeRetiresOnlyAutomaticMailboxes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "friends.db")
	owner := testKeys(t, 1).ID()
	db, err := openStore(path, owner)
	must(t, err)
	home, auto, former := testKeys(t, 2).ID(), testKeys(t, 3).ID(), testKeys(t, 4).ID()
	until := time.Now().Add(time.Hour).UnixMilli()
	for _, entry := range []server{
		{Relay: network.Relay{ID: home}, home: 1, mailbox: true, until: until},
		{Relay: network.Relay{ID: auto}, mailbox: true, until: until},
		{Relay: network.Relay{ID: former}, until: until},
	} {
		must(t, saveServer(db.db, entry))
	}
	_, err = db.db.Exec("ALTER TABLE servers DROP COLUMN retiring")
	must(t, err)
	_, err = db.db.Exec("PRAGMA user_version=3")
	must(t, err)
	must(t, db.close())

	db, err = openStore(path, owner)
	must(t, err)
	defer db.close()
	entries, err := db.servers()
	must(t, err)
	list := map[network.ID]server{}
	for _, entry := range entries {
		list[entry.ID] = entry
	}
	if !list[home].mailbox || list[home].retiring || list[auto].mailbox || !list[auto].retiring ||
		list[former].retiring || list[former].until != until {
		t.Fatalf("unexpected migration: %+v", entries)
	}
}

func TestUpgradePreservesMessagesAndPendingSends(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			owner, bob := testKeys(t, 1).ID(), testKeys(t, 2).ID()
			path := filepath.Join(t.TempDir(), "friends.db")
			db, err := openStore(path, owner)
			must(t, err)
			now := time.Now()
			must(t, db.addFriend(bob, "Bob", now))
			original, err := db.addText(bob, "preserve", nil, now)
			must(t, err)
			// Recreate the previous schema around a real queued message.
			ddl := []string{"ALTER TABLE servers DROP COLUMN retiring", "DROP INDEX messages_client", "DROP INDEX messages_read", "DROP INDEX messages_number", "ALTER TABLE messages DROP COLUMN client_id"}
			if version == 1 {
				ddl = append(ddl, "DROP TABLE reactions", "DROP INDEX messages_time", "CREATE INDEX messages_time ON messages(peer,time,number) WHERE deleted=0", "ALTER TABLE messages DROP COLUMN files")
			}
			for _, statement := range append(ddl, fmt.Sprintf("PRAGMA user_version=%d", version)) {
				_, err = db.db.Exec(statement)
				must(t, err)
			}
			must(t, db.close())
			if _, err := openStore(path, bob); !errors.Is(err, ErrOtherUser) {
				t.Fatalf("wrong owner: %v", err)
			}
			upgraded, err := openStore(path, owner)
			must(t, err)
			defer upgraded.close()
			people, err := upgraded.contacts()
			must(t, err)
			if len(people) != 1 || people[0].Last == nil || people[0].Last.ID != original.ID || people[0].Last.Text != "preserve" {
				t.Fatalf("history changed: %+v", people)
			}
			queue, _, err := upgraded.unsent(now)
			must(t, err)
			if len(queue) != 1 {
				t.Fatalf("pending: %d", len(queue))
			}
			_, err = upgraded.react(original.Number, "🔥", true, now)
			must(t, err)
		})
	}
}

func TestDelayedDeliveryAndReadCursor(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "Bob", now))
	first, err := s.receive(incoming(bob, now, "first"), now)
	must(t, err)
	late, err := s.receive(incoming(bob, now.Add(-time.Hour), "late"), now)
	must(t, err)
	changed, err := s.markRead(bob, first.note.Number)
	must(t, err)
	newer, err := s.byNumber(bob, first.note.Number, true, 50)
	must(t, err)
	if !changed || len(newer) != 1 || newer[0].Text != "late" || newer[0].Read {
		t.Fatalf("late delivery: %+v", newer)
	}
	older, err := s.byNumber(bob, late.note.Number, false, 50)
	must(t, err)
	if len(older) != 1 || !older[0].Read || older[0].Text != "first" {
		t.Fatalf("previous page: %+v", older)
	}
	contacts, err := s.contacts()
	must(t, err)
	p := contacts[0]
	if p.Unread != 1 || p.LatestNumber != late.note.Number || p.Last.Text != "first" {
		t.Fatalf("preview: %+v", p)
	}
}

func TestConcurrentRetriesAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "friends.db")
	owner, bob, now := testKeys(t, 1).ID(), testKeys(t, 2).ID(), time.Now()
	s, err := openStore(path, owner)
	must(t, err)
	must(t, s.addFriend(bob, "Bob", now))
	req := SendRequest{ClientID: "retry", Text: "hello", TransferIDs: []string{"upload-1"}}
	files := []network.File{{ID: 1, Server: owner, Name: "sun.png"}}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			n, _, err := s.addTextOnce(bob, req, files, now)
			if err != nil || n.Number != 1 {
				t.Errorf("send: %+v %v", n, err)
			}
		})
	}
	wg.Wait()
	must(t, s.close())
	again, err := openStore(path, owner)
	must(t, err)
	defer again.close()
	n, created, err := again.addTextOnce(bob, req, files, now)
	must(t, err)
	queue, _, err := again.unsent(now)
	must(t, err)
	if created || n.Number != 1 || n.ClientID != "retry" || len(queue) != 1 {
		t.Fatalf("duplicate: %+v queue=%d", n, len(queue))
	}
	if len(n.Files) != 1 || n.Files[0].Name != files[0].Name {
		t.Fatalf("lost attachment: %+v", n.Files)
	}
	different := req
	different.TransferIDs = []string{"upload-2"}
	if _, err := again.sentByClient(again.db, bob, different); !errors.Is(err, ErrClientIDConflict) {
		t.Fatalf("different upload: %v", err)
	}
	_, err = again.deleteNote(n.Number)
	must(t, err)
	if _, _, err := again.addTextOnce(bob, req, files, now); !errors.Is(err, ErrClientIDConflict) {
		t.Fatalf("retry after deletion: %v", err)
	}
}

func TestRestoreBlockStopsPendingAndRejectsInvite(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "Bob", now))
	_, err := s.addText(bob, "queued", nil, now)
	must(t, err)
	backup := Backup{People: []BackupPerson{{Key: bob, Blocked: true}}}
	must(t, s.add(backup, testKeys(t, 1).ID(), now))
	if err := s.acceptFriend(bob, "Bob", now, false); !errors.Is(err, ErrBlocked) {
		t.Fatalf("blocked invitation: %v", err)
	}
	queue, _, err := s.unsent(now)
	must(t, err)
	if len(queue) != 0 {
		t.Fatal("blocked send still queued")
	}
}

func TestAcceptedMarkersFollowOutbox(t *testing.T) {
	s, bob, now := testStore(t), testKeys(t, 2).ID(), time.Now()
	must(t, s.addFriend(bob, "Bob", now))
	msg, err := s.addText(bob, "hello", nil, now)
	must(t, err)
	queue, _, err := s.unsent(now)
	must(t, err)
	conn := &Conn{}
	id := network.ID{3}
	c := Client{
		store:    s,
		servers:  map[network.ID]server{id: {Relay: network.Relay{ID: id}, home: 1}},
		links:    map[network.ID]*link{id: {conn: conn}},
		accepted: map[int64]*Conn{queue[0].seq: conn, 77: conn},
	}
	var sending sync.WaitGroup
	_, err = c.sendDue(&sending)
	must(t, err)
	if len(c.accepted) != 1 || c.accepted[queue[0].seq] != conn {
		t.Fatal("incorrect markers")
	}
	_, err = s.receive(receiptFor(bob, now, msg.ID), now)
	must(t, err)
	_, err = c.sendDue(&sending)
	must(t, err)
	if len(c.accepted) != 0 {
		t.Fatal("marker survived delivery")
	}
}
