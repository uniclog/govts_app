package node

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// store keeps the users of this server, their mail and what they send. A
// message is confirmed only after it is here, so every write is synced.
type store struct{ db *sql.DB }

const storeVersion = 1

func openStore(path string) (*store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &store{db}
	if err := s.initialize(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("network database: %w", err)
	}
	return s, nil
}

func (s *store) initialize() error {
	for _, statement := range []string{
		`PRAGMA foreign_keys = ON`, `PRAGMA busy_timeout = 5000`, `PRAGMA journal_mode = WAL`, `PRAGMA synchronous = FULL`,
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
		const pendingMail = `CREATE INDEX IF NOT EXISTS pending_mail ON mail(owner,seq) WHERE ct IS NOT NULL`
		const pendingSends = `CREATE INDEX IF NOT EXISTS outgoing_pending ON outgoing(sender) WHERE done=0`
		if version == storeVersion {
			if _, err := tx.Exec(pendingMail); err != nil {
				return err
			}
			_, err := tx.Exec(pendingSends)
			return err
		}
		if version != 0 {
			return fmt.Errorf("unsupported schema version %d", version)
		}
		for _, statement := range []string{
			// account is set for a user attached here, mailbox_until for one
			// with a mailbox here.
			`CREATE TABLE users (key BLOB PRIMARY KEY, account BLOB, discovery BLOB, mailbox_until INTEGER NOT NULL, body BLOB, sig BLOB) WITHOUT ROWID`,
			// ct becomes NULL when the message is received. The row stays until
			// it expires: a late repetition must not bring the message back.
			`CREATE TABLE mail (seq INTEGER PRIMARY KEY AUTOINCREMENT, owner BLOB NOT NULL, msg BLOB NOT NULL, source BLOB NOT NULL, ct BLOB, expires INTEGER NOT NULL, UNIQUE(owner, msg))`,
			`CREATE TABLE outgoing (seq INTEGER PRIMARY KEY AUTOINCREMENT, sender BLOB NOT NULL, msg BLOB NOT NULL, recipient BLOB NOT NULL, ct BLOB, expires INTEGER NOT NULL,
				state TEXT NOT NULL, done INTEGER NOT NULL DEFAULT 0, attempts INTEGER NOT NULL DEFAULT 0, next INTEGER NOT NULL, updated INTEGER NOT NULL, UNIQUE(sender, msg))`,
			`CREATE INDEX outgoing_next ON outgoing(done, next)`,
			// copies are the mailboxes that have confirmed the message.
			`CREATE TABLE copies (message INTEGER NOT NULL REFERENCES outgoing(seq) ON DELETE CASCADE, mailbox BLOB NOT NULL, PRIMARY KEY(message, mailbox)) WITHOUT ROWID`,
			pendingMail, pendingSends,
			fmt.Sprintf(`PRAGMA user_version = %d`, storeVersion),
		} {
			if _, err := tx.Exec(statement); err != nil {
				return err
			}
		}
		return nil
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

// hosted is a user this server works for.
type hosted struct {
	account      network.ID // zero when the user is not attached
	discovery    network.ID // who let the user open a mailbox here
	mailboxUntil int64
	signed       network.Signed // empty until the user publishes a record
	record       network.User
}

func (h hosted) attached() bool                { return !h.account.IsZero() }
func (h hosted) hasMailbox(now time.Time) bool { return h.mailboxUntil > now.UnixMilli() }

func idBytes(id network.ID) []byte {
	if id.IsZero() {
		return nil
	}
	return id[:]
}

func (s *store) users() (map[network.ID]hosted, error) {
	rows, err := s.db.Query(`SELECT key, account, discovery, mailbox_until, body, sig FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := map[network.ID]hosted{}
	for rows.Next() {
		var h hosted
		var key, account, discovery []byte
		if err := rows.Scan(&key, &account, &discovery, &h.mailboxUntil, &h.signed.Body, &h.signed.Sig); err != nil {
			return nil, err
		}
		copy(h.account[:], account)
		copy(h.discovery[:], discovery)
		var id network.ID
		copy(id[:], key)
		if len(h.signed.Body) > 0 {
			// An expired record is only good for its version, but it is ours.
			if h.record, err = network.OpenUser(h.signed, time.Now()); err != nil && !errors.Is(err, network.ErrExpired) {
				return nil, fmt.Errorf("the record of user %s: %w", id, err)
			}
		}
		users[id] = h
	}
	return users, rows.Err()
}

func (s *store) saveUser(key network.ID, h hosted) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO users(key, account, discovery, mailbox_until, body, sig) VALUES(?,?,?,?,?,?)`,
		key[:], idBytes(h.account), idBytes(h.discovery), h.mailboxUntil, h.signed.Body, h.signed.Sig)
	return err
}

func (s *store) deleteUser(key network.ID) error {
	_, err := s.db.Exec(`DELETE FROM users WHERE key=?`, key[:])
	return err
}

func (s *store) deleteMail(owner network.ID) error {
	_, err := s.db.Exec(`DELETE FROM mail WHERE owner=?`, owner[:])
	return err
}

// hasMail reports whether the message is or was in the mailbox.
func (s *store) hasMail(owner network.ID, msg network.MsgID) (bool, error) {
	var one int
	err := s.db.QueryRow(`SELECT 1 FROM mail WHERE owner=? AND msg=?`, owner[:], msg[:]).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// saveMail keeps a message. It reports false when there is no room for it.
func (s *store) saveMail(put network.Put, ciphertext []byte, source network.ID) (saved bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var all, same int
		if err := tx.QueryRow(`SELECT count(*), count(CASE WHEN source=? THEN 1 END) FROM mail WHERE owner=? AND ct IS NOT NULL`, source[:], put.To[:]).Scan(&all, &same); err != nil {
			return err
		}
		if all >= maxMail || same >= maxMailPerSource {
			return nil
		}
		saved = true
		_, err := tx.Exec(`INSERT INTO mail(owner, msg, source, ct, expires) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, put.To[:], put.Msg[:], source[:], ciphertext, put.Expires)
		return err
	})
	return saved && err == nil, err
}

type mail struct {
	seq int64
	wire.Mail
}

func (s *store) mailAfter(owner network.ID, seq int64, limit int) ([]mail, error) {
	rows, err := s.db.Query(`SELECT seq, msg, ct FROM mail WHERE owner=? AND seq>? AND ct IS NOT NULL ORDER BY seq LIMIT ?`, owner[:], seq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []mail
	for rows.Next() {
		var m mail
		var msg []byte
		if err := rows.Scan(&m.seq, &msg, &m.Ciphertext); err != nil {
			return nil, err
		}
		copy(m.Msg[:], msg)
		result = append(result, m)
	}
	return result, rows.Err()
}

func (s *store) ackMail(owner network.ID, msg network.MsgID) error {
	_, err := s.db.Exec(`UPDATE mail SET ct=NULL WHERE owner=? AND msg=?`, owner[:], msg[:])
	return err
}

// outgoing is a message that a user of this server sends.
type outgoing struct {
	seq        int64
	sender, to network.ID
	msg        network.MsgID
	ciphertext []byte
	expires    int64
	state      wire.SendState
	attempts   int
	stored     []network.ID // mailboxes that have it
}

// queue adds a message, or returns the state of the same one sent before. A
// repetition long after the message was stored sends it again: the sender got
// no receipt, so the mailbox may have lost it.
func (s *store) queue(m outgoing, now time.Time) (state wire.SendState, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		var seq, updated int64
		var done bool
		err := tx.QueryRow(`SELECT seq, state, done, updated FROM outgoing WHERE sender=? AND msg=?`, m.sender[:], m.msg[:]).Scan(&seq, &state, &done, &updated)
		switch {
		case err == nil && done && state == wire.StateStored && now.Sub(time.UnixMilli(updated)) >= resendAfter:
			if _, err := tx.Exec(`DELETE FROM copies WHERE message=?`, seq); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE outgoing SET ct=?, done=0, attempts=0, next=?, updated=? WHERE seq=?`, m.ciphertext, now.UnixMilli(), now.UnixMilli(), seq)
			return err
		case err == nil:
			return nil
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		var waiting int
		if err := tx.QueryRow(`SELECT count(*) FROM outgoing WHERE sender=? AND done=0`, m.sender[:]).Scan(&waiting); err != nil {
			return err
		}
		if waiting >= maxQueued {
			return errQueueFull
		}
		state = wire.StateQueued
		_, err = tx.Exec(`INSERT INTO outgoing(sender, msg, recipient, ct, expires, state, next, updated) VALUES(?,?,?,?,?,?,?,?)`,
			m.sender[:], m.msg[:], m.to[:], m.ciphertext, m.expires, state, now.UnixMilli(), now.UnixMilli())
		return err
	})
	return state, err
}

var errQueueFull = errors.New("too many unsent messages")

// due returns messages whose time has come, and when the next one is due.
func (s *store) due(now time.Time, limit int) ([]outgoing, time.Time, error) {
	rows, err := s.db.Query(`SELECT seq, sender, msg, recipient, ct, expires, state, attempts FROM outgoing WHERE done=0 AND next<=? ORDER BY next, seq LIMIT ?`, now.UnixMilli(), limit)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer rows.Close()
	var result []outgoing
	for rows.Next() {
		var m outgoing
		var sender, msg, to []byte
		if err := rows.Scan(&m.seq, &sender, &msg, &to, &m.ciphertext, &m.expires, &m.state, &m.attempts); err != nil {
			return nil, time.Time{}, err
		}
		copy(m.sender[:], sender)
		copy(m.msg[:], msg)
		copy(m.to[:], to)
		result = append(result, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, time.Time{}, err
	}
	for i := range result {
		if result[i].stored, err = s.copies(result[i].seq); err != nil {
			return nil, time.Time{}, err
		}
	}
	var next sql.NullInt64
	if err := s.db.QueryRow(`SELECT min(next) FROM outgoing WHERE done=0 AND next>?`, now.UnixMilli()).Scan(&next); err != nil {
		return nil, time.Time{}, err
	}
	if !next.Valid {
		return result, now.Add(time.Hour), nil
	}
	return result, time.UnixMilli(next.Int64), nil
}

func (s *store) copies(message int64) ([]network.ID, error) {
	rows, err := s.db.Query(`SELECT mailbox FROM copies WHERE message=?`, message)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []network.ID
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var id network.ID
		copy(id[:], raw)
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// attempted saves the result of an attempt. A finished message leaves only its
// state, for the sender to ask about.
func (s *store) attempted(m outgoing, done bool, next, now time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		for _, mailbox := range m.stored {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO copies(message, mailbox) VALUES(?,?)`, m.seq, mailbox[:]); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE outgoing SET state=?, done=?, attempts=?, next=?, updated=?, ct=CASE WHEN ? THEN NULL ELSE ct END WHERE seq=?`,
			m.state, done, m.attempts, next.UnixMilli(), now.UnixMilli(), done, m.seq)
		return err
	})
}

func (s *store) deleteExpired(now time.Time) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM mail WHERE expires<=?`, now.UnixMilli()); err != nil {
			return err
		}
		// Unfinished ones are failed first, by the sender's queue.
		_, err := tx.Exec(`DELETE FROM outgoing WHERE expires<=? AND done=1`, now.Add(-24*time.Hour).UnixMilli())
		return err
	})
}

// dropUnsent fails what a user has not sent yet.
func (s *store) dropUnsent(sender network.ID, now time.Time) error {
	_, err := s.db.Exec(`UPDATE outgoing SET state=?, done=1, ct=NULL, updated=? WHERE sender=? AND done=0`, wire.StateFailed, now.UnixMilli(), sender[:])
	return err
}

// countsByUser returns the messages in mailboxes and the unsent ones.
func (s *store) countsByUser() (stored, waiting map[network.ID]int, err error) {
	count := func(query string) (map[network.ID]int, error) {
		rows, err := s.db.Query(query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		counts := map[network.ID]int{}
		for rows.Next() {
			var raw []byte
			var number int
			if err := rows.Scan(&raw, &number); err != nil {
				return nil, err
			}
			var id network.ID
			copy(id[:], raw)
			counts[id] = number
		}
		return counts, rows.Err()
	}
	if stored, err = count(`SELECT owner, count(*) FROM mail WHERE ct IS NOT NULL GROUP BY owner`); err != nil {
		return nil, nil, err
	}
	waiting, err = count(`SELECT sender, count(*) FROM outgoing WHERE done=0 GROUP BY sender`)
	return stored, waiting, err
}

// details returns how many messages have trouble on the way and the size of
// the database in bytes.
func (s *store) details() (late int, size int64, err error) {
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM outgoing WHERE done=0 AND attempts>2), (SELECT page_count FROM pragma_page_count) * (SELECT page_size FROM pragma_page_size)`).Scan(&late, &size)
	return late, size, err
}

func (s *store) counts() (mail, queued int, err error) {
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM mail WHERE ct IS NOT NULL), (SELECT count(*) FROM outgoing WHERE done=0)`).Scan(&mail, &queued)
	return mail, queued, err
}
