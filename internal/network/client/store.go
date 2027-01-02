package client

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"

	"uniclog.io/sonoryx/internal/domain"
	"uniclog.io/sonoryx/internal/fileops"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// store is friends.db: contacts, history, what waits to be sent and the
// user's servers. A message is confirmed to a server only after it is here,
// so every write is synced.
type store struct{ db *sql.DB }

const storeVersion = 4

const (
	maxRequests        = 50
	maxRequestMessages = 3
)

var (
	// ErrOtherUser means the database belongs to another key.
	ErrOtherUser        = errors.New("the contacts belong to another key")
	ErrNoContact        = errors.New("there is no such contact")
	ErrBlocked          = errors.New("the contact is blocked")
	ErrNoMessage        = errors.New("there is no such message")
	ErrClientIDConflict = errors.New("client message ID already used for a different message")
)

func openStore(path string, owner network.ID) (*store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &store{db}
	if err := s.initialize(owner); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("contacts database: %w", err)
	}
	return s, nil
}

func (s *store) initialize(owner network.ID) error {
	for _, statement := range []string{
		// Two programs with one key would take the connection from each other.
		`PRAGMA busy_timeout = 3000`, `PRAGMA locking_mode = EXCLUSIVE`, `PRAGMA journal_mode = WAL`, `PRAGMA synchronous = FULL`,
	} {
		if _, err := s.db.Exec(statement); err != nil {
			return err
		}
	}
	return s.tx(func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
			return err
		}
		if version < 0 || version > storeVersion {
			return fmt.Errorf("unsupported schema version %d", version)
		}
		if version > 0 {
			known, err := getMeta(tx, metaOwner)
			if err != nil {
				return err
			}
			if !slices.Equal(known, owner[:]) {
				return ErrOtherUser
			}
		}
		if version == storeVersion {
			return nil
		}
		var statements []string
		if version == 0 {
			statements = append(statements,
				`CREATE TABLE meta (key TEXT PRIMARY KEY, value BLOB NOT NULL) WITHOUT ROWID`,
				// A person who is neither a friend nor blocked has sent a request.
				// heard is when they last wrote anything, body and sig their record.
				`CREATE TABLE people (key BLOB PRIMARY KEY, name TEXT NOT NULL DEFAULT '', self_name TEXT NOT NULL DEFAULT '', friend INTEGER NOT NULL DEFAULT 0,
				blocked INTEGER NOT NULL DEFAULT 0, added INTEGER NOT NULL, heard INTEGER NOT NULL DEFAULT 0, body BLOB, sig BLOB) WITHOUT ROWID`,
				// A deleted message leaves its number: a late copy must not bring
				// it back.
				`CREATE TABLE messages (number INTEGER PRIMARY KEY AUTOINCREMENT, peer BLOB NOT NULL, mine INTEGER NOT NULL, id BLOB NOT NULL, type TEXT NOT NULL, text TEXT NOT NULL,
				time INTEGER NOT NULL, status TEXT NOT NULL DEFAULT '', read INTEGER NOT NULL DEFAULT 0, deleted INTEGER NOT NULL DEFAULT 0, UNIQUE(peer, mine, id))`,
				// id is the number of the text, ids are what a receipt confirms. ct
				// is made once: servers know a message by its hash.
				`CREATE TABLE outbox (seq INTEGER PRIMARY KEY AUTOINCREMENT, peer BLOB NOT NULL, receipt INTEGER NOT NULL, id BLOB NOT NULL, ids TEXT NOT NULL DEFAULT '[]', sent INTEGER NOT NULL,
				expires INTEGER NOT NULL, msg BLOB UNIQUE, ct BLOB, stored INTEGER NOT NULL DEFAULT 0, next INTEGER NOT NULL DEFAULT 0, UNIQUE(peer, receipt, id))`,
				// home is the place among the user's Discovery servers, or 0. A
				// former server is checked until the time in until.
				`CREATE TABLE servers (id BLOB PRIMARY KEY, addr TEXT NOT NULL, home INTEGER NOT NULL DEFAULT 0, mailbox INTEGER NOT NULL DEFAULT 0, until INTEGER NOT NULL DEFAULT 0,
				seen INTEGER NOT NULL DEFAULT 0, ticket_until INTEGER NOT NULL DEFAULT 0, body BLOB, sig BLOB) WITHOUT ROWID`,
			)
		}
		if version < 2 {
			statements = append(statements,
				`ALTER TABLE messages ADD COLUMN files TEXT NOT NULL DEFAULT '[]'`,
				`DROP INDEX IF EXISTS messages_time`,
				`CREATE INDEX messages_time ON messages(peer, time, number) WHERE deleted=0 AND type<>'reaction'`,
				`CREATE TABLE reactions (peer BLOB NOT NULL, mine INTEGER NOT NULL, id BLOB NOT NULL, by_me INTEGER NOT NULL, emoji TEXT NOT NULL, active INTEGER NOT NULL, time INTEGER NOT NULL,
					PRIMARY KEY(peer, mine, id, by_me, emoji)) WITHOUT ROWID`)
		}
		if version < 3 {
			statements = append(statements,
				`ALTER TABLE messages ADD COLUMN client_id TEXT NOT NULL DEFAULT ''`,
				`CREATE UNIQUE INDEX messages_client ON messages(peer, client_id) WHERE client_id<>''`,
				`CREATE INDEX messages_read ON messages(peer, mine, read, deleted)`,
				`CREATE INDEX messages_number ON messages(peer, number) WHERE deleted=0 AND type<>'reaction'`)
		}
		// Retire legacy automatic mailboxes and former servers after the last unlink.
		statements = append(statements,
			`ALTER TABLE servers ADD COLUMN retiring INTEGER NOT NULL DEFAULT 0`,
			`UPDATE servers SET mailbox=0, retiring=1 WHERE home=0 AND (mailbox=1 OR NOT EXISTS (SELECT 1 FROM servers WHERE home>0))`,
			fmt.Sprintf("PRAGMA user_version = %d", storeVersion))
		for _, statement := range statements {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}
		return setMeta(tx, metaOwner, owner[:])
	})
}

func (s *store) close() error { return s.db.Close() }

func (s *store) tx(f func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// querier is a database or a transaction.
type querier interface {
	Exec(string, ...any) (sql.Result, error)
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

const (
	metaOwner    = "owner"
	metaName     = "name"
	metaRecord   = "record"
	metaDevice   = "device"
	metaReplaced = "replaced"
)

func getMeta(q querier, key string) ([]byte, error) {
	var value []byte
	err := q.QueryRow(`SELECT value FROM meta WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return value, err
}

func setMeta(q querier, key string, value []byte) error {
	if len(value) == 0 {
		_, err := q.Exec(`DELETE FROM meta WHERE key=?`, key)
		return err
	}
	_, err := q.Exec(`INSERT OR REPLACE INTO meta(key, value) VALUES(?,?)`, key, value)
	return err
}

func toID(raw []byte) (id network.ID) {
	copy(id[:], raw)
	return id
}

// scanAll reads all rows, closing them before the next query needs the only
// connection.
func scanAll[T any](rows *sql.Rows, err error, scan func(*sql.Rows) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []T
	for rows.Next() {
		one, err := scan(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return all, rows.Err()
}

// ---- People ----

// Contact is a person who can write to the user or has tried to.
type Contact struct {
	Key network.ID
	// Name is given by the user. SelfName is what the person calls
	// themselves: nobody has checked it.
	Name, SelfName string
	Friend         bool
	Blocked        bool
	Added          int64
	Unread         int
	Last           *Note
	LatestNumber   int64 // largest local number, independent of the sender's clock
}

// Request reports whether a stranger waits for an answer.
func (c Contact) Request() bool { return !c.Friend && !c.Blocked }

func (s *store) contacts() (all []Contact, err error) {
	// Unread counts and previews must belong to the same snapshot.
	err = s.tx(func(tx *sql.Tx) error {
		all, err = loadContacts(tx, nil)
		return err
	})
	return all, err
}

// loadContacts reads all previews in one query, or just the current conversation.
func loadContacts(q querier, peer *network.ID) ([]Contact, error) {
	filter := ""
	var args []any
	if peer != nil {
		filter = "key=? AND "
		args = append(args, peer[:])
	}
	rows, err := q.Query(`SELECT key, name, self_name, friend, blocked, added,
		(SELECT count(*) FROM messages WHERE peer=key AND mine=0 AND read=0 AND deleted=0),
		coalesce((SELECT max(number) FROM messages WHERE peer=key AND deleted=0 AND type<>'reaction' AND type<>'call-state'),0)
		FROM people WHERE `+filter+`(friend OR blocked OR EXISTS (SELECT 1 FROM messages WHERE peer=key AND deleted=0 AND type<>'reaction' AND type<>'call-state'))`, args...)
	all, err := scanAll(rows, err, func(rows *sql.Rows) (c Contact, err error) {
		var key []byte
		err = rows.Scan(&key, &c.Name, &c.SelfName, &c.Friend, &c.Blocked, &c.Added, &c.Unread, &c.LatestNumber)
		c.Key = toID(key)
		return c, err
	})
	if err != nil || len(all) == 0 || peer != nil {
		return all, err
	}
	rows, err = q.Query(`SELECT ` + noteColumns + ` FROM messages WHERE number IN
		(SELECT (SELECT number FROM messages WHERE peer=key AND deleted=0 AND type<>'reaction' AND type<>'call-state' ORDER BY time DESC, number DESC LIMIT 1) FROM people)`)
	last, err := scanAll(rows, err, scanNote)
	if err != nil {
		return nil, err
	}
	byPeer := make(map[network.ID]*Note, len(last))
	for i := range last {
		byPeer[last[i].Peer] = &last[i]
	}
	for i := range all {
		all[i].Last = byPeer[all[i].Key]
	}
	return all, nil
}

type person struct {
	friend, blocked bool
	heard           int64
	signed          network.Signed
}

func findPerson(q querier, key network.ID) (p person, known bool, err error) {
	err = q.QueryRow(`SELECT friend, blocked, heard, body, sig FROM people WHERE key=?`, key[:]).Scan(&p.friend, &p.blocked, &p.heard, &p.signed.Body, &p.signed.Sig)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// Only after acceptance does a stranger learn that the messages arrived.
func (s *store) acceptFriend(key network.ID, name string, now time.Time, allowUnblock bool) error {
	return s.tx(func(tx *sql.Tx) error {
		p, _, err := findPerson(tx, key)
		if err != nil {
			return err
		}
		if p.blocked && !allowUnblock {
			return ErrBlocked
		}
		if err := putFriend(tx, key, name, now); err != nil {
			return err
		}
		if p.friend {
			return nil
		}
		rows, err := tx.Query(`SELECT id FROM messages WHERE peer=? AND mine=0 AND deleted=0`, key[:])
		ids, err := scanAll(rows, err, scanNoteID)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := queueReceipt(tx, key, id, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func putFriend(q querier, key network.ID, name string, now time.Time) error {
	_, err := q.Exec(`INSERT INTO people(key, name, friend, added) VALUES(?,?,1,?)
		ON CONFLICT(key) DO UPDATE SET friend=1, blocked=0, name=CASE WHEN excluded.name='' THEN name ELSE excluded.name END`, key[:], name, now.UnixMilli())
	return err
}

func scanNoteID(rows *sql.Rows) (id network.NoteID, err error) {
	var raw []byte
	err = rows.Scan(&raw)
	copy(id[:], raw)
	return id, err
}

func (s *store) rename(key network.ID, name string) error {
	return changed(ErrNoContact)(s.db.Exec(`UPDATE people SET name=? WHERE key=?`, name, key[:]))
}

// changed turns a change of nothing into an error.
func changed(missing error) func(sql.Result, error) error {
	return func(result sql.Result, err error) error {
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n > 0 {
			return err
		}
		return missing
	}
}

// block stops everything between the user and a person.
func (s *store) block(key network.ID, now time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO people(key, blocked, added) VALUES(?,1,?) ON CONFLICT(key) DO UPDATE SET blocked=1`, key[:], now.UnixMilli()); err != nil {
			return err
		}
		return stopSending(tx, key)
	})
}

func stopSending(q querier, key network.ID) error {
	if _, err := q.Exec(`UPDATE messages SET status=? WHERE peer=? AND status=?`, Failed, key[:], Waiting); err != nil {
		return err
	}
	_, err := q.Exec(`DELETE FROM outbox WHERE peer=?`, key[:])
	return err
}

func (s *store) unblock(key network.ID) error {
	return changed(ErrNoContact)(s.db.Exec(`UPDATE people SET blocked=0 WHERE key=?`, key[:]))
}

// removePerson forgets a person and the history. If they write again, it is a
// new request.
func (s *store) removePerson(key network.ID) error {
	return s.tx(func(tx *sql.Tx) error {
		if err := clearHistory(tx, key); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM people WHERE key=?`, key[:])
		return err
	})
}

func (s *store) deleteHistory(key network.ID) error {
	return s.tx(func(tx *sql.Tx) error { return clearHistory(tx, key) })
}

func clearHistory(tx *sql.Tx, key network.ID) error {
	if err := stopSending(tx, key); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM reactions WHERE peer=?`, key[:]); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE messages SET deleted=1, text='', files='[]' WHERE peer=?`, key[:])
	return err
}

// record returns the person's last known record, if it still holds.
func (s *store) record(key network.ID, now time.Time) (network.User, bool) {
	p, _, err := findPerson(s.db, key)
	if err != nil || len(p.signed.Body) == 0 {
		return network.User{}, false
	}
	user, err := network.OpenUser(p.signed, now)
	return user, err == nil && user.Key == key
}

func (s *store) saveRecord(key network.ID, signed network.Signed) error {
	_, err := s.db.Exec(`UPDATE people SET body=?, sig=? WHERE key=?`, signed.Body, signed.Sig, key[:])
	return err
}

// ---- History ----

// Note is a message in the history.
type Note struct {
	// Number grows with every message on this device.
	Number   int64
	ClientID string
	ID       network.NoteID
	Peer     network.ID
	Mine     bool
	Type     network.MessageType
	Text     string
	Files    []network.File
	// Reactions are in the order of the table of emoji.
	Reactions []Reaction
	Time      int64
	Status    Status // of the user's own message
	Read      bool
}

// Reaction is an emoji on a message and who has put it.
type Reaction struct {
	Emoji  string
	Mine   bool
	Theirs bool
}

const noteColumns = `number, id, peer, mine, type, text, files, time, status, read, client_id,
	(SELECT json_group_array(json_array(emoji, by_me)) FROM reactions r WHERE r.peer=messages.peer AND r.mine=messages.mine AND r.id=messages.id AND active)`

func scanNote(rows *sql.Rows) (n Note, err error) {
	var id, peer, files, reactions []byte
	if err = rows.Scan(&n.Number, &id, &peer, &n.Mine, &n.Type, &n.Text, &files, &n.Time, &n.Status, &n.Read, &n.ClientID, &reactions); err != nil {
		return n, err
	}
	copy(n.ID[:], id)
	n.Peer = toID(peer)
	if err = json.Unmarshal(files, &n.Files); err != nil {
		return n, err
	}
	n.Reactions, err = readReactions(reactions)
	return n, err
}

func readReactions(data []byte) (all []Reaction, err error) {
	var rows [][2]any
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		emoji, _ := row[0].(string)
		i := slices.IndexFunc(all, func(r Reaction) bool { return r.Emoji == emoji })
		if i < 0 {
			i, all = len(all), append(all, Reaction{Emoji: emoji})
		}
		if row[1] == float64(1) {
			all[i].Mine = true
		} else {
			all[i].Theirs = true
		}
	}
	place := func(r Reaction) int { code, _ := domain.ChatReactionCode(r.Emoji); return int(code) }
	slices.SortFunc(all, func(a, b Reaction) int { return place(a) - place(b) })
	return all, nil
}

// history returns the messages before the one with this number, or the last
// ones, the newest first.
func (s *store) history(peer network.ID, before int64, limit int) ([]Note, error) {
	rows, err := s.db.Query(`SELECT `+noteColumns+` FROM messages WHERE peer=? AND deleted=0 AND type<>'reaction' AND type<>'call-state'
		AND (?=0 OR (time, number) < (SELECT time, number FROM messages WHERE number=?)) ORDER BY time DESC, number DESC LIMIT ?`, peer[:], before, before, limit)
	return scanAll(rows, err, scanNote)
}

func (s *store) note(q querier, where string, args ...any) (Note, error) {
	rows, err := q.Query(`SELECT `+noteColumns+` FROM messages WHERE deleted=0 AND `+where, args...)
	all, err := scanAll(rows, err, scanNote)
	if err == nil && len(all) == 0 {
		err = ErrNoMessage
	}
	if err != nil {
		return Note{}, err
	}
	return all[0], nil
}

// byNumber pages both ways in arrival order, including late deliveries.
func (s *store) byNumber(peer network.ID, cursor int64, forward bool, limit int) ([]Note, error) {
	query := `SELECT ` + noteColumns + ` FROM messages WHERE peer=? AND deleted=0 AND type<>'reaction' AND type<>'call-state'`
	if forward {
		query += " AND number>? ORDER BY number LIMIT ?"
	} else {
		if cursor == 0 {
			cursor = math.MaxInt64
		}
		query += " AND number<? ORDER BY number DESC LIMIT ?"
	}
	rows, err := s.db.Query(query, peer[:], cursor, limit)
	return scanAll(rows, err, scanNote)
}

func (s *store) markRead(peer network.ID, through int64) (bool, error) {
	result, err := s.db.Exec(`UPDATE messages SET read=1 WHERE peer=? AND mine=0 AND read=0 AND deleted=0 AND number<=?`, peer[:], through)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *store) deleteNote(number int64) (note Note, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if note, err = s.note(tx, `number=?`, number); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE messages SET deleted=1, text='', files='[]' WHERE number=?`, number); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM reactions WHERE peer=? AND mine=? AND id=?`, note.Peer[:], note.Mine, note.ID[:]); err != nil {
			return err
		}
		if note.Mine {
			_, err = tx.Exec(`DELETE FROM outbox WHERE peer=? AND receipt=0 AND id=?`, note.Peer[:], note.ID[:])
		}
		return err
	})
	return note, err
}

// ---- Sending ----

// SendRequest identifies a local send even after the upload queue has been cleared.
type SendRequest struct {
	ClientID    string
	Text        string
	TransferIDs []string
}

// Only the local database stores transfer IDs. fillText decodes network.File
// so the recipient never sees the sender's queue identifiers.
type savedFile struct {
	network.File
	TransferID string `json:"transferId,omitempty"`
}

func (s *store) sentByClient(q querier, peer network.ID, req SendRequest) (Note, error) {
	var number int64
	var deleted bool
	var text string
	var files []byte
	err := q.QueryRow(`SELECT number, deleted, text, files FROM messages WHERE peer=? AND client_id<>'' AND client_id=?`, peer[:], req.ClientID).Scan(&number, &deleted, &text, &files)
	if errors.Is(err, sql.ErrNoRows) {
		return Note{}, ErrNoMessage
	}
	if err != nil {
		return Note{}, err
	}
	if deleted || text != req.Text {
		return Note{}, ErrClientIDConflict
	}
	var saved []savedFile
	if err := json.Unmarshal(files, &saved); err != nil {
		return Note{}, err
	}
	if !slices.EqualFunc(saved, req.TransferIDs, func(f savedFile, id string) bool { return f.TransferID == id }) {
		return Note{}, ErrClientIDConflict
	}
	return s.note(q, `number=?`, number)
}

func (s *store) addTextOnce(peer network.ID, req SendRequest, files []network.File, now time.Time) (note Note, created bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if req.ClientID != "" {
			if len(req.TransferIDs) != len(files) {
				return errors.New("missing upload identifiers")
			}
			note, err = s.sentByClient(tx, peer, req)
			if !errors.Is(err, ErrNoMessage) {
				return err
			}
		}
		note, err = s.addMessage(tx, peer, network.MessageText, req, files, now)
		created = err == nil
		return err
	})
	return note, created && err == nil, err
}

// react saves a reaction to a message and puts it in the queue. It travels
// like a text, so it is not lost, but the history does not show it.
func (s *store) react(number int64, emoji string, on bool, now time.Time) (note Note, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if note, err = s.note(tx, `number=? AND type<>'reaction' AND type<>'call-state'`, number); err != nil {
			return err
		}
		reaction := network.Reaction{To: note.ID, Own: note.Mine, Emoji: emoji, On: on}
		text, err := json.Marshal(reaction)
		if err != nil {
			return err
		}
		if _, err := s.addMessage(tx, note.Peer, network.MessageReaction, SendRequest{Text: string(text)}, nil, now); err != nil {
			return err
		}
		if err := putReaction(tx, note.Peer, true, reaction, now.UnixMilli()); err != nil {
			return err
		}
		note, err = s.note(tx, `number=?`, number)
		return err
	})
	return note, err
}

func putReaction(tx *sql.Tx, peer network.ID, byMe bool, r network.Reaction, at int64) error {
	_, err := tx.Exec(`INSERT INTO reactions(peer, mine, id, by_me, emoji, active, time) VALUES(?,?,?,?,?,?,?)
		ON CONFLICT DO UPDATE SET active=excluded.active, time=excluded.time WHERE excluded.time>=time`, peer[:], r.Own == byMe, r.To[:], byMe, r.Emoji, r.On, at)
	return err
}

func (s *store) addMessage(tx *sql.Tx, peer network.ID, kind network.MessageType, req SendRequest, files []network.File, now time.Time) (Note, error) {
	p, _, err := findPerson(tx, peer)
	switch {
	case err != nil:
		return Note{}, err
	case p.blocked:
		return Note{}, ErrBlocked
	case !p.friend:
		return Note{}, ErrNoContact
	}
	saved := make([]savedFile, len(files))
	for i, file := range files {
		saved[i].File = file
		if req.ClientID != "" {
			saved[i].TransferID = req.TransferIDs[i]
		}
	}
	list, err := json.Marshal(saved)
	if err != nil {
		return Note{}, err
	}
	id := network.NewNoteID()
	expires := now.Add(network.MessageTTL).UnixMilli()
	if kind == network.MessageCall {
		call, err := network.ParseCall(req.Text)
		if err != nil {
			return Note{}, err
		}
		id = call.ID
		expires = call.Expires
		if expires <= now.UnixMilli() || expires > now.Add(network.CallLifetime).UnixMilli() {
			return Note{}, errors.New("invalid call deadline")
		}
	}
	if _, err := tx.Exec(`INSERT INTO messages(peer, mine, id, type, text, files, time, status, read, client_id) VALUES(?,1,?,?,?,?,?,?,1,?)`,
		peer[:], id[:], kind, req.Text, string(list), now.UnixMilli(), Waiting, req.ClientID); err != nil {
		return Note{}, err
	}
	if err := queueText(tx, peer, id, now.UnixMilli(), expires); err != nil {
		return Note{}, err
	}
	return s.note(tx, `peer=? AND mine=1 AND id=?`, peer[:], id[:])
}

func queueText(tx *sql.Tx, peer network.ID, id network.NoteID, sent, expires int64) error {
	_, err := tx.Exec(`INSERT INTO outbox(peer, receipt, id, sent, expires) VALUES(?,0,?,?,?)`, peer[:], id[:], sent, expires)
	return err
}

// again puts a failed message back in the queue. It keeps its number, so the
// person does not see it twice.
func (s *store) again(number int64, now time.Time) (note Note, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if note, err = s.note(tx, `number=? AND mine=1 AND status=? AND type NOT IN ('call','call-state')`, number, Failed); err != nil {
			return err
		}
		if p, _, err := findPerson(tx, note.Peer); err != nil || p.blocked || !p.friend {
			return errors.Join(err, ErrNoContact)
		}
		note.Status = Waiting
		if _, err := tx.Exec(`UPDATE messages SET status=? WHERE number=?`, Waiting, number); err != nil {
			return err
		}
		return queueText(tx, note.Peer, note.ID, note.Time, now.Add(network.MessageTTL).UnixMilli())
	})
	return note, err
}

// queueReceipt confirms a message, together with others whose receipt has not
// left yet.
func queueReceipt(tx *sql.Tx, peer network.ID, id network.NoteID, now time.Time) error {
	rows, err := tx.Query(`SELECT seq, ids FROM outbox WHERE peer=? AND receipt=1 AND ct IS NULL`, peer[:])
	type waiting struct {
		seq int64
		ids []network.NoteID
	}
	all, err := scanAll(rows, err, func(rows *sql.Rows) (w waiting, err error) {
		var text []byte
		if err = rows.Scan(&w.seq, &text); err == nil {
			err = json.Unmarshal(text, &w.ids)
		}
		return w, err
	})
	if err != nil {
		return err
	}
	for _, w := range all {
		if slices.Contains(w.ids, id) {
			return nil
		}
		if len(w.ids) < network.MaxReceiptIDs {
			text, _ := json.Marshal(append(w.ids, id))
			_, err := tx.Exec(`UPDATE outbox SET ids=? WHERE seq=?`, string(text), w.seq)
			return err
		}
	}
	number := network.NewNoteID()
	text, _ := json.Marshal([]network.NoteID{id})
	_, err = tx.Exec(`INSERT INTO outbox(peer, receipt, id, ids, sent, expires) VALUES(?,1,?,?,?,?)`,
		peer[:], number[:], string(text), now.UnixMilli(), now.Add(network.MessageTTL).UnixMilli())
	return err
}

// outgoing is a message or a receipt on its way.
type outgoing struct {
	seq     int64
	peer    network.ID
	receipt bool
	stored  bool  // a mailbox has it, but there is no receipt yet
	next    int64 // when to send a stored one again
}

// unsent returns what may have to be sent now, the oldest first, and when the
// next repetition is due.
func (s *store) unsent(now time.Time) ([]outgoing, time.Time, error) {
	rows, err := s.db.Query(`SELECT seq, peer, receipt, stored, next FROM outbox WHERE stored=0 OR next<=? ORDER BY seq`, now.UnixMilli())
	all, err := scanAll(rows, err, func(rows *sql.Rows) (o outgoing, err error) {
		var peer []byte
		err = rows.Scan(&o.seq, &peer, &o.receipt, &o.stored, &o.next)
		o.peer = toID(peer)
		return o, err
	})
	if err != nil {
		return nil, time.Time{}, err
	}
	var next sql.NullInt64
	// A message also wakes the queue when it expires.
	err = s.db.QueryRow(`SELECT min(t) FROM (SELECT min(next) AS t FROM outbox WHERE stored=1 AND next>? UNION ALL SELECT min(expires) FROM outbox)`, now.UnixMilli()).Scan(&next)
	if !next.Valid {
		return all, now.Add(time.Hour), err
	}
	return all, time.UnixMilli(next.Int64), err
}

// seal returns the ciphertext of a message, making it on the first call. It
// reports false when the message is not in the queue any more.
func (s *store) seal(o outgoing, keys *network.ChatKeys, to network.User) (send wire.Send, ok bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var id, ids []byte
		m := network.Message{Type: network.MessageText}
		err := tx.QueryRow(`SELECT id, ids, sent, expires, ct FROM outbox WHERE seq=?`, o.seq).Scan(&id, &ids, &m.Sent, &send.Expires, &send.Ciphertext)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		ok, send.To, send.Receipt = true, o.peer, o.receipt
		if len(send.Ciphertext) > 0 {
			return nil
		}
		copy(m.ID[:], id)
		if o.receipt {
			m.Type = network.MessageReceipt
			err = json.Unmarshal(ids, &m.IDs)
		} else {
			var name []byte
			if name, err = getMeta(tx, metaName); err == nil {
				m.Name = string(name)
				err = fillText(tx, o.peer, id, &m)
			}
		}
		if err != nil {
			return err
		}
		if send.Ciphertext, err = network.Seal(keys, to, m); err != nil {
			return err
		}
		msg := network.MessageID(send.Ciphertext)
		_, err = tx.Exec(`UPDATE outbox SET ct=?, msg=? WHERE seq=?`, send.Ciphertext, msg[:], o.seq)
		return err
	})
	return send, ok && err == nil, err
}

func fillText(tx *sql.Tx, peer network.ID, id []byte, m *network.Message) error {
	var files []byte
	if err := tx.QueryRow(`SELECT type, text, files FROM messages WHERE peer=? AND mine=1 AND id=?`, peer[:], id).Scan(&m.Type, &m.Text, &files); err != nil {
		return err
	}
	if m.Type == network.MessageReaction {
		text := m.Text
		m.Text = ""
		return json.Unmarshal([]byte(text), &m.Reaction)
	}
	return json.Unmarshal(files, &m.Files)
}

// unseal makes the next attempt a new message for the servers. The person was
// online after the last one and still did not confirm it, so the receipt is
// probably lost, and mailboxes do not give out the same ciphertext twice.
func (s *store) unseal(o outgoing, repeat time.Duration) error {
	_, err := s.db.Exec(`UPDATE outbox SET ct=NULL, msg=NULL WHERE seq=? AND stored=1 AND receipt=0
		AND (SELECT heard FROM people WHERE key=outbox.peer) > next-?`, o.seq, repeat.Milliseconds())
	return err
}

// storedAt saves that a mailbox has the message. It returns the message if its
// status has changed. A receipt needs nothing more.
func (s *store) storedAt(msg network.MsgID, next time.Time) (note *Note, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM outbox WHERE msg=? AND receipt=1`, msg[:]); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE outbox SET stored=1, next=? WHERE msg=?`, next.UnixMilli(), msg[:]); err != nil {
			return err
		}
		note, err = s.setStatus(tx, msg, Sent)
		return err
	})
	return note, err
}

// failed gives up on a message.
func (s *store) failed(msg network.MsgID) (note *Note, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if note, err = s.setStatus(tx, msg, Failed); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM outbox WHERE msg=?`, msg[:])
		return err
	})
	return note, err
}

func (s *store) setStatus(tx *sql.Tx, msg network.MsgID, status Status) (*Note, error) {
	note, err := s.note(tx, `mine=1 AND (peer, id) IN (SELECT peer, id FROM outbox WHERE msg=? AND receipt=0)`, msg[:])
	if errors.Is(err, ErrNoMessage) || err == nil && (note.Status == status || note.Status == Delivered) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	note.Status = status
	_, err = tx.Exec(`UPDATE messages SET status=? WHERE number=?`, status, note.Number)
	return &note, err
}

// failExpired gives up on messages that were not confirmed in time.
func (s *store) failExpired(now time.Time) (notes []Note, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT `+noteColumns+` FROM messages WHERE mine=1 AND deleted=0 AND status<>? AND (peer, id) IN (SELECT peer, id FROM outbox WHERE receipt=0 AND expires<=?)`, Delivered, now.UnixMilli())
		if notes, err = scanAll(rows, err, scanNote); err != nil {
			return err
		}
		expired := notes[:0]
		for _, note := range notes {
			if note.Type == network.MessageCall {
				call, err := network.ParseCall(note.Text)
				if err != nil {
					return err
				}
				// Repair pending invitations from older clients on expiry.
				if call.State == "accepted" || call.State == "ended" {
					if err := markDelivered(tx, &note); err != nil {
						return err
					}
					continue
				}
				if call.State != "ringing" {
					continue
				}
				updated, err := s.applyCallUpdate(tx, note.Peer, network.CallUpdate{ID: note.ID, Caller: true, State: "missed"}, true)
				if err != nil {
					return err
				}
				if updated != nil {
					note = *updated
				}
			}
			note.Status = Failed
			if _, err := tx.Exec(`UPDATE messages SET status=? WHERE number=?`, Failed, note.Number); err != nil {
				return err
			}
			expired = append(expired, note)
		}
		notes = expired
		_, err = tx.Exec(`DELETE FROM outbox WHERE expires<=?`, now.UnixMilli())
		return err
	})
	return notes, err
}

// ---- Receiving ----

// received is what a message has changed.
type received struct {
	note      *Note  // a new message
	reacted   *Note  // a message with another reaction
	delivered []Note // the user's messages that it confirms
	answer    bool   // a receipt waits to be sent
	dropped   string // why it was not kept
}

// receive saves a message. After it the server may delete its copy.
func (s *store) receive(m network.Message, now time.Time) (r received, err error) {
	return s.receiveWithDecision(m, now, nil)
}

func (s *store) receiveWithDecision(m network.Message, now time.Time, decision *network.CallUpdate) (r received, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		p, known, err := findPerson(tx, m.From)
		if err != nil {
			return err
		}
		if p.blocked {
			r.dropped = "it is from a blocked person"
			return nil
		}
		if known {
			if _, err := tx.Exec(`UPDATE people SET heard=max(heard, ?), self_name=CASE WHEN ?='' THEN self_name ELSE ? END WHERE key=?`,
				min(m.Sent, now.UnixMilli()), m.Name, m.Name, m.From[:]); err != nil {
				return err
			}
		}
		if m.Type == network.MessageReceipt {
			return s.confirmed(tx, m, &r)
		}
		var one int
		err = tx.QueryRow(`SELECT 1 FROM messages WHERE peer=? AND mine=0 AND id=?`, m.From[:], m.ID[:]).Scan(&one)
		repeated := err == nil
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !repeated {
			if !p.friend {
				if m.Type == network.MessageReaction || m.Type == network.MessageCall || m.Type == network.MessageCallState {
					r.dropped = "a stranger has reacted to a message"
					return nil
				}
				if r.dropped, err = roomForRequest(tx, m.From); err != nil || r.dropped != "" {
					return err
				}
				if _, err := tx.Exec(`INSERT INTO people(key, self_name, added) VALUES(?,?,?) ON CONFLICT DO NOTHING`, m.From[:], m.Name, now.UnixMilli()); err != nil {
					return err
				}
			}
			for i := range m.Files {
				m.Files[i].Name = fileops.SafeName(m.Files[i].Name) // it may imitate another type
			}
			files, err := json.Marshal(append([]network.File{}, m.Files...))
			if err != nil {
				return err
			}
			sent := min(m.Sent, now.UnixMilli())
			// A reaction leaves its number, so that a copy does not count.
			if _, err := tx.Exec(`INSERT INTO messages(peer, mine, id, type, text, files, time, read) VALUES(?,0,?,?,?,?,?,?)`,
				m.From[:], m.ID[:], m.Type, m.Text, string(files), sent, m.Type == network.MessageReaction || m.Type == network.MessageCallState); err != nil {
				return err
			}
			if m.Type == network.MessageCallState {
				update, err := network.ParseCallUpdate(m.Text)
				if err != nil {
					return err
				}
				r.reacted, err = s.applyCallUpdate(tx, m.From, update, !update.Caller)
				if err != nil {
					return err
				}
			} else if m.Type == network.MessageReaction {
				if err := putReaction(tx, m.From, false, *m.Reaction, sent); err != nil {
					return err
				}
				note, err := s.note(tx, `peer=? AND mine=? AND id=?`, m.From[:], !m.Reaction.Own, m.Reaction.To[:])
				if err == nil {
					r.reacted = &note
				} else if !errors.Is(err, ErrNoMessage) {
					return err
				}
			} else {
				note, err := s.note(tx, `peer=? AND mine=0 AND id=?`, m.From[:], m.ID[:])
				if err != nil {
					return err
				}
				r.note = &note
				if m.Type == network.MessageCall {
					if err := s.applyEarlierUpdates(tx, &note); err != nil {
						return err
					}
					if decision != nil {
						if err := s.applyDeviceDecision(tx, &note, *decision); err != nil {
							return err
						}
					}
				}
			}
		}
		if !p.friend {
			return nil // a stranger does not learn that the message has arrived
		}
		r.answer = true
		return queueReceipt(tx, m.From, m.ID, now)
	})
	if err != nil {
		return received{}, err
	}
	return r, nil
}

func roomForRequest(tx *sql.Tx, from network.ID) (full string, err error) {
	var messages, strangers int
	err = tx.QueryRow(`SELECT (SELECT count(*) FROM messages WHERE peer=? AND deleted=0),
		(SELECT count(*) FROM people WHERE friend=0 AND blocked=0 AND key<>? AND EXISTS (SELECT 1 FROM messages WHERE peer=key AND deleted=0))`, from[:], from[:]).Scan(&messages, &strangers)
	switch {
	case messages >= maxRequestMessages:
		return "a stranger wrote too much", err
	case strangers >= maxRequests:
		return "too many strangers wait for an answer", err
	}
	return "", err
}

func markDelivered(tx *sql.Tx, note *Note) error {
	if _, err := tx.Exec(`DELETE FROM outbox WHERE peer=? AND receipt=0 AND id=?`, note.Peer[:], note.ID[:]); err != nil {
		return err
	}
	note.Status = Delivered
	_, err := tx.Exec(`UPDATE messages SET status=? WHERE number=?`, Delivered, note.Number)
	return err
}

func (s *store) confirmed(tx *sql.Tx, receipt network.Message, r *received) error {
	for _, id := range receipt.IDs {
		note, err := s.note(tx, `peer=? AND mine=1 AND id=? AND status<>?`, receipt.From[:], id[:], Delivered)
		if errors.Is(err, ErrNoMessage) {
			continue
		}
		if err != nil {
			return err
		}
		if err := markDelivered(tx, &note); err != nil {
			return err
		}
		r.delivered = append(r.delivered, note)
	}
	return nil
}

// ---- Servers and the user's own record ----

// server is one that the user is attached to or has mail on.
type server struct {
	network.Relay
	home        int   // the place among Discovery servers, from 1; 0 is none
	mailbox     bool  // the user's record names this mailbox
	retiring    bool  // withdraw the address without accepting any more mail
	until       int64 // how long to look after the server when it is former
	ticket      network.Signed
	ticketUntil int64
}

func (s server) attached() bool { return s.home > 0 && len(s.ticket.Body) > 0 }

// wanted reports whether there is any reason to be connected to the server.
func (s server) wanted(now time.Time) bool {
	return s.home > 0 || s.until > now.UnixMilli()
}

func (s *store) servers() ([]server, error) {
	rows, err := s.db.Query(`SELECT id, addr, home, mailbox, until, ticket_until, body, sig, retiring FROM servers ORDER BY home`)
	return scanAll(rows, err, func(rows *sql.Rows) (v server, err error) {
		var id []byte
		err = rows.Scan(&id, &v.Addr, &v.home, &v.mailbox, &v.until, &v.ticketUntil, &v.ticket.Body, &v.ticket.Sig, &v.retiring)
		v.ID = toID(id)
		return v, err
	})
}

func saveServer(q querier, v server) error {
	_, err := q.Exec(`INSERT OR REPLACE INTO servers(id, addr, home, mailbox, until, ticket_until, body, sig, retiring) VALUES(?,?,?,?,?,?,?,?,?)`,
		v.ID[:], v.Addr, v.home, v.mailbox, v.until, v.ticketUntil, v.ticket.Body, v.ticket.Sig, v.retiring)
	return err
}

func (s *store) deleteServer(id network.ID) error {
	_, err := s.db.Exec(`DELETE FROM servers WHERE id=?`, id[:])
	return err
}

func (s *store) ownRecord() (signed network.Signed, err error) {
	value, err := getMeta(s.db, metaRecord)
	if err != nil || value == nil {
		return signed, err
	}
	return signed, json.Unmarshal(value, &signed)
}

func (s *store) saveOwnRecord(signed network.Signed) error {
	value, err := json.Marshal(signed)
	if err != nil {
		return err
	}
	return setMeta(s.db, metaRecord, value)
}

func (s *store) postpone(seq int64, next time.Time) error {
	_, err := s.db.Exec(`UPDATE outbox SET next=? WHERE seq=?`, next.UnixMilli(), seq)
	return err
}
