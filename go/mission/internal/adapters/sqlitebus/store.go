// Package sqlitebus implements the bus port on one local SQLite file through
// the pure-Go modernc.org/sqlite driver, so the CLI still builds with
// CGO_ENABLED=0. All SQL lives in this package.
package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
	_ "modernc.org/sqlite"
)

// BusyTimeout is how long a connection waits on another writer's lock.
const BusyTimeout = 10 * time.Second

// pollInterval is how often Wait re-reads the head. Posts from other
// processes leave no in-process signal, so Wait polls one indexed read.
const pollInterval = 50 * time.Millisecond

// timeLayout is fixed width, so stored times also sort as text.
const timeLayout = "2006-01-02T15:04:05.000000000Z"

// DefaultPath resolves the store: $MISSION_BUS, else
// ~/.local/state/mission/bus.db. It never points into the vault.
func DefaultPath() (string, error) {
	if p := os.Getenv("MISSION_BUS"); p != "" {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("bus path: %w", err)
	}
	return filepath.Join(home, ".local", "state", "mission", "bus.db"), nil
}

// Store is the SQLite bus adapter.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

var _ bus.Store = (*Store)(nil)

// OpenDefault opens the store at DefaultPath.
func OpenDefault(ctx context.Context) (*Store, error) {
	p, err := DefaultPath()
	if err != nil {
		return nil, err
	}
	return Open(ctx, p)
}

// Open creates the parent directory, opens path in WAL mode with a busy
// timeout, and applies pending migrations. Every Open is an independent
// handle; several handles and processes may share one file.
func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: empty bus path", bus.ErrInvalid)
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return nil, fmt.Errorf("bus dir: %w", err)
	}
	q := url.Values{}
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", BusyTimeout.Milliseconds()))
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	// Writers take the lock at BEGIN, so a busy writer waits on busy_timeout
	// instead of failing a lock upgrade with SQLITE_BUSY mid-transaction.
	q.Set("_txlock", "immediate")
	db, err := sql.Open("sqlite", "file:"+abs+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, now: func() time.Time { return time.Now().UTC() }}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close releases the handle.
func (s *Store) Close() error { return s.db.Close() }

// SchemaVersion is the newest applied migration.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v)
	return v, err
}

func (s *Store) migrate(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, schemaVersionTable); err != nil {
			return fmt.Errorf("schema_version: %w", err)
		}
		var v int
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v); err != nil {
			return err
		}
		if v > len(migrations) {
			return fmt.Errorf("%w: store is at %d, this build knows %d", bus.ErrSchemaTooNew, v, len(migrations))
		}
		for i := v; i < len(migrations); i++ {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return fmt.Errorf("migration %d: %w", i+1, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO schema_version(version, applied_at) VALUES (?, ?)`, i+1, s.stamp()); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) stamp() string { return s.now().UTC().Format(timeLayout) }

func parseTime(v string) time.Time {
	t, _ := time.Parse(timeLayout, v)
	return t
}

// tx runs fn in one BEGIN IMMEDIATE transaction.
func (s *Store) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) touchActor(ctx context.Context, tx *sql.Tx, id, name, at string) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO actors(id, name, first_seen, last_seen) VALUES (?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	last_seen = excluded.last_seen,
	name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE actors.name END`,
		id, name, at, at)
	return err
}

func ensureChannel(ctx context.Context, tx *sql.Tx, path string, private bool, by, at string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO channels(path, private, created_by, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT(path) DO NOTHING`, path, private, by, at)
	return err
}

// Post implements bus.Store.
func (s *Store) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	if err := bus.ValidActor(in.Author); err != nil {
		return bus.PostResult{}, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return bus.PostResult{}, fmt.Errorf("%w: empty text", bus.ErrInvalid)
	}
	if in.Channel != "" {
		if err := bus.ValidChannel(in.Channel); err != nil {
			return bus.PostResult{}, err
		}
	}
	if in.Re < 0 || in.ReplyTo < 0 {
		return bus.PostResult{}, fmt.Errorf("%w: negative message id", bus.ErrInvalid)
	}
	if err := bus.ValidLabels(in.Labels, in.Reserved); err != nil {
		return bus.PostResult{}, err
	}
	mentions, err := bus.MergeMentions(in.Author, in.Mentions, in.Text)
	if err != nil {
		return bus.PostResult{}, err
	}

	var res bus.PostResult
	err = s.tx(ctx, func(tx *sql.Tx) error {
		if in.IdempotencyKey != "" {
			var id int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM messages WHERE author = ? AND idempotency_key = ?`,
				in.Author, in.IdempotencyKey).Scan(&id)
			if err == nil {
				m, err := loadMessages(ctx, tx, `WHERE m.id = ?`, []any{id}, "m.id")
				if err != nil {
					return err
				}
				res = bus.PostResult{Message: m[0], Duplicate: true}
				return nil
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}

		channel, root, replyTo := in.Channel, in.Re, in.ReplyTo
		if replyTo != 0 || root != 0 {
			anchor := replyTo
			if anchor == 0 {
				anchor = root
			}
			var ch string
			var re sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT channel, re FROM messages WHERE id = ?`, anchor).Scan(&ch, &re)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: message %d", bus.ErrNotFound, anchor)
			}
			if err != nil {
				return err
			}
			resolved := anchor
			if re.Valid {
				resolved = re.Int64
			}
			if root != 0 && root != resolved {
				return fmt.Errorf("%w: re %d is not the thread root of %d (%d)", bus.ErrInvalid, root, anchor, resolved)
			}
			root = resolved
			if channel != "" && channel != ch {
				return fmt.Errorf("%w: thread %d is in channel %q, not %q", bus.ErrInvalid, root, ch, channel)
			}
			channel = ch
		}
		if channel == "" {
			return fmt.Errorf("%w: a root message needs a channel", bus.ErrInvalid)
		}

		at := s.stamp()
		if err := s.touchActor(ctx, tx, in.Author, in.AuthorName, at); err != nil {
			return err
		}
		if err := ensureChannel(ctx, tx, channel, in.Private, in.Author, at); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO messages(channel, re, reply_to, author, text, idempotency_key, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, channel, nullID(root), nullID(replyTo), in.Author, in.Text, nullStr(in.IdempotencyKey), at)
		if err != nil {
			return err
		}
		id, err := r.LastInsertId()
		if err != nil {
			return err
		}
		for k, v := range in.Labels {
			if _, err := tx.ExecContext(ctx, `INSERT INTO labels(message, key, value) VALUES (?, ?, ?)`, id, k, v); err != nil {
				return err
			}
		}
		for _, a := range mentions {
			if _, err := tx.ExecContext(ctx, `INSERT INTO mentions(message, actor) VALUES (?, ?)`, id, a); err != nil {
				return err
			}
		}
		// Posting in a thread follows it, so replies reach every participant.
		thread := root
		if thread == 0 {
			thread = id
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO follows(actor, thread, created_at) VALUES (?, ?, ?)
ON CONFLICT DO NOTHING`, in.Author, thread, at); err != nil {
			return err
		}
		// Fan out strongest reason first; a weaker one never replaces it.
		if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason)
SELECT actor, message, 'mention' FROM mentions WHERE message = ?
ON CONFLICT DO NOTHING`, id); err != nil {
			return err
		}
		if root != 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason)
SELECT actor, ?, 'thread' FROM follows WHERE thread = ? AND actor <> ?
ON CONFLICT DO NOTHING`, id, root, in.Author); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason)
SELECT actor, ?, 'channel' FROM follows WHERE channel = ? AND actor <> ?
ON CONFLICT DO NOTHING`, id, channel, in.Author); err != nil {
			return err
		}
		m, err := loadMessages(ctx, tx, `WHERE m.id = ?`, []any{id}, "m.id")
		if err != nil {
			return err
		}
		res = bus.PostResult{Message: m[0]}
		return nil
	})
	return res, err
}

func nullID(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// loadMessages selects messages with their labels and mentions.
func loadMessages(ctx context.Context, q queryer, where string, args []any, order string) ([]bus.Message, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.channel, COALESCE(m.re, 0), COALESCE(m.reply_to, 0), m.author, m.text,
	COALESCE(m.idempotency_key, ''), m.created_at FROM messages m `+where+` ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	var out []bus.Message
	index := map[int64]int{}
	for rows.Next() {
		var m bus.Message
		var at string
		if err := rows.Scan(&m.ID, &m.Channel, &m.Re, &m.ReplyTo, &m.Author, &m.Text, &m.IdempotencyKey, &at); err != nil {
			rows.Close()
			return nil, err
		}
		m.CreatedAt = parseTime(at)
		index[m.ID] = len(out)
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	ids := make([]any, 0, len(out))
	for _, m := range out {
		ids = append(ids, m.ID)
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	lr, err := q.QueryContext(ctx, `SELECT message, key, value FROM labels WHERE message IN `+in, ids...)
	if err != nil {
		return nil, err
	}
	for lr.Next() {
		var id int64
		var k, v string
		if err := lr.Scan(&id, &k, &v); err != nil {
			lr.Close()
			return nil, err
		}
		m := &out[index[id]]
		if m.Labels == nil {
			m.Labels = map[string]string{}
		}
		m.Labels[k] = v
	}
	lr.Close()
	if err := lr.Err(); err != nil {
		return nil, err
	}
	mr, err := q.QueryContext(ctx, `SELECT message, actor FROM mentions WHERE message IN `+in+` ORDER BY message, actor`, ids...)
	if err != nil {
		return nil, err
	}
	for mr.Next() {
		var id int64
		var a string
		if err := mr.Scan(&id, &a); err != nil {
			mr.Close()
			return nil, err
		}
		m := &out[index[id]]
		m.Mentions = append(m.Mentions, a)
	}
	mr.Close()
	return out, mr.Err()
}

// Read implements bus.Store.
func (s *Store) Read(ctx context.Context, f bus.ReadFilter) ([]bus.Message, error) {
	var where []string
	var args []any
	if f.Channel != "" {
		where, args = append(where, "m.channel = ?"), append(args, f.Channel)
	}
	if f.Thread != 0 {
		where, args = append(where, "(m.id = ? OR m.re = ?)"), append(args, f.Thread, f.Thread)
	}
	if f.Author != "" {
		where, args = append(where, "m.author = ?"), append(args, f.Author)
	}
	for k, v := range f.Labels {
		where = append(where, "EXISTS (SELECT 1 FROM labels l WHERE l.message = m.id AND l.key = ? AND l.value = ?)")
		args = append(args, k, v)
	}
	if f.After > 0 {
		where, args = append(where, "m.id > ?"), append(args, f.After)
	}
	if f.Before > 0 {
		where, args = append(where, "m.id < ?"), append(args, f.Before)
	}
	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}
	order := "m.id ASC"
	newest := f.Before > 0 && f.After <= 0
	if newest {
		order = "m.id DESC"
	}
	if f.Limit > 0 {
		order += " LIMIT ?"
		args = append(args, f.Limit)
	}
	out, err := loadMessages(ctx, s.db, clause, args, order)
	if err != nil {
		return nil, err
	}
	if newest {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, nil
}

// Channels implements bus.Store.
func (s *Store) Channels(ctx context.Context, f bus.ChannelFilter) ([]bus.Channel, error) {
	var where []string
	var args []any
	if f.Prefix != "" {
		p := strings.TrimSuffix(f.Prefix, "/")
		where = append(where, "(c.path = ? OR substr(c.path, 1, ?) = ?)")
		args = append(args, p, len(p)+1, p+"/")
	}
	if !f.IncludePrivate {
		where = append(where, "c.private = 0")
	}
	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.path, c.private, c.created_by, c.created_at,
	COALESCE((SELECT MAX(id) FROM messages WHERE channel = c.path), 0),
	(SELECT COUNT(*) FROM messages WHERE channel = c.path)
FROM channels c `+clause+` ORDER BY c.path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Channel
	for rows.Next() {
		var c bus.Channel
		var at string
		if err := rows.Scan(&c.Path, &c.Private, &c.CreatedBy, &at, &c.LastID, &c.Count); err != nil {
			return nil, err
		}
		c.CreatedAt = parseTime(at)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Actors implements bus.Store.
func (s *Store) Actors(ctx context.Context) ([]bus.Actor, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, first_seen, last_seen FROM actors ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Actor
	for rows.Next() {
		var a bus.Actor
		var first, last string
		if err := rows.Scan(&a.ID, &a.Name, &first, &last); err != nil {
			return nil, err
		}
		a.FirstSeen, a.LastSeen = parseTime(first), parseTime(last)
		out = append(out, a)
	}
	return out, rows.Err()
}

// Inbox implements bus.Store.
func (s *Store) Inbox(ctx context.Context, q bus.InboxQuery) ([]bus.InboxEntry, error) {
	if err := bus.ValidActor(q.Actor); err != nil {
		return nil, err
	}
	query := `SELECT message, reason, read_at FROM inbox WHERE actor = ?`
	args := []any{q.Actor}
	if q.UnreadOnly {
		query += ` AND read_at IS NULL`
	}
	if q.After > 0 {
		query += ` AND message > ?`
		args = append(args, q.After)
	}
	query += ` ORDER BY message`
	if q.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, q.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var entries []bus.InboxEntry
	var ids []any
	for rows.Next() {
		var e bus.InboxEntry
		var id int64
		var readAt sql.NullString
		if err := rows.Scan(&id, &e.Reason, &readAt); err != nil {
			rows.Close()
			return nil, err
		}
		e.Actor = q.Actor
		e.Message.ID = id
		if readAt.Valid {
			t := parseTime(readAt.String)
			e.ReadAt = &t
		}
		entries = append(entries, e)
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return entries, nil
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	msgs, err := loadMessages(ctx, s.db, `WHERE m.id IN `+in, ids, "m.id")
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]bus.Message, len(msgs))
	for _, m := range msgs {
		byID[m.ID] = m
	}
	for i := range entries {
		entries[i].Message = byID[entries[i].Message.ID]
	}
	return entries, nil
}

// Follow implements bus.Store.
func (s *Store) Follow(ctx context.Context, actor string, t bus.FollowTarget) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if err := bus.ValidTarget(t); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		at := s.stamp()
		if err := s.touchActor(ctx, tx, actor, "", at); err != nil {
			return err
		}
		if t.Channel != "" {
			if err := ensureChannel(ctx, tx, t.Channel, false, actor, at); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO follows(actor, channel, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
				actor, t.Channel, at)
			return err
		}
		root, err := threadRoot(ctx, tx, t.Thread)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO follows(actor, thread, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
			actor, root, at)
		return err
	})
}

func threadRoot(ctx context.Context, tx *sql.Tx, id int64) (int64, error) {
	var re sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT re FROM messages WHERE id = ?`, id).Scan(&re)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	if err != nil {
		return 0, err
	}
	if re.Valid {
		return re.Int64, nil
	}
	return id, nil
}

// Unfollow implements bus.Store.
func (s *Store) Unfollow(ctx context.Context, actor string, t bus.FollowTarget) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if err := bus.ValidTarget(t); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if t.Channel != "" {
			_, err := tx.ExecContext(ctx, `DELETE FROM follows WHERE actor = ? AND channel = ?`, actor, t.Channel)
			return err
		}
		root, err := threadRoot(ctx, tx, t.Thread)
		if errors.Is(err, bus.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM follows WHERE actor = ? AND thread = ?`, actor, root)
		return err
	})
}

// MarkRead implements bus.Store.
func (s *Store) MarkRead(ctx context.Context, actor string, through int64) (int, error) {
	if err := bus.ValidActor(actor); err != nil {
		return 0, err
	}
	query := `UPDATE inbox SET read_at = ? WHERE actor = ? AND read_at IS NULL`
	args := []any{s.stamp(), actor}
	if through > 0 {
		query += ` AND message <= ?`
		args = append(args, through)
	}
	var n int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		n, err = r.RowsAffected()
		return err
	})
	return int(n), err
}

// Head implements bus.Store.
func (s *Store) Head(ctx context.Context) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM messages`).Scan(&id)
	return id, err
}

// Wait implements bus.Store.
func (s *Store) Wait(ctx context.Context, after int64) (int64, error) {
	t := time.NewTicker(pollInterval)
	defer t.Stop()
	for {
		head, err := s.Head(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return 0, err
		}
		if head > after {
			return head, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-t.C:
		}
	}
}
