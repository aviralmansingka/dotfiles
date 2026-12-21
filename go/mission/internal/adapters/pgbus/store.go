package pgbus

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"mission.local/prototype/internal/ports/blob"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/clock"
)

// writeLock serializes writers the way SQLite's immediate transactions do, so
// ids and change seqs commit in order and a reader past id N never misses a
// lower id. It is transaction-scoped, so it holds behind a transaction pooler.
const writeLock = 0x6d697373

const defaultPool = 4

type Store struct {
	db     *sql.DB
	cache  blob.Store
	bucket blob.Bucket
	now    func() time.Time
	poll   time.Duration
}

var _ bus.Store = (*Store)(nil)

func IsURL(s string) bool {
	return strings.HasPrefix(s, "postgres://") || strings.HasPrefix(s, "postgresql://")
}

// Open connects to a postgres:// URL and migrates it. Statements run without
// named prepared statements, so a PgBouncer-style transaction pooler works.
func Open(ctx context.Context, dsn string, cache blob.Store, bucket blob.Bucket) (*Store, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("%w: postgres url: %v", bus.ErrInvalid, err)
	}
	if u, err := url.Parse(dsn); err == nil && !u.Query().Has("default_query_exec_mode") {
		cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	}
	db := stdlib.OpenDB(*cfg)
	pool := defaultPool
	if n, err := strconv.Atoi(os.Getenv("MISSION_PG_POOL")); err == nil && n > 0 {
		pool = n
	}
	db.SetMaxOpenConns(pool)
	db.SetMaxIdleConns(pool)
	db.SetConnMaxIdleTime(time.Minute)
	s := &Store{db: db, cache: cache, bucket: bucket, now: func() time.Time { return clock.Now().UTC() },
		poll: 100 * time.Millisecond}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := s.q().QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_version`).Scan(&v)
	return v, err
}

func (s *Store) migrate(ctx context.Context) error {
	return s.tx(ctx, func(tx q) error {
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

func (s *Store) stamp() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// q binds ? placeholders to $n, so the SQL reads like sqlitebus's.
type q struct {
	db interface {
		ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
		QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
		QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	}
}

func (s *Store) q() q { return q{s.db} }

func rebind(query string) string {
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (c q) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return c.db.ExecContext(ctx, rebind(query), args...)
}

func (c q) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return c.db.QueryContext(ctx, rebind(query), args...)
}

func (c q) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return c.db.QueryRowContext(ctx, rebind(query), args...)
}

func (s *Store) tx(ctx context.Context, fn func(q) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, writeLock); err != nil {
		tx.Rollback()
		return err
	}
	if err := fn(q{tx}); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func optionalTime(v sql.NullTime) *time.Time {
	if !v.Valid {
		return nil
	}
	t := v.Time.UTC()
	return &t
}

func (s *Store) touchActor(ctx context.Context, tx q, id, name string, at time.Time) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO actors(id, name, first_seen, last_seen) VALUES (?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
	last_seen = excluded.last_seen,
	name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE actors.name END`,
		id, name, at, at)
	return err
}

func ensureChannel(ctx context.Context, tx q, path string, private bool, by string, at time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO channels(path, private, created_by, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT(path) DO NOTHING`, path, private, by, at)
	return err
}

func (s *Store) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	if s.bucket != nil {
		files, err := bus.PrepareAttachments(in.Attachments)
		if err != nil {
			return bus.PostResult{}, err
		}
		for i, f := range files {
			if err := s.bucket.Put(ctx, f.SHA256, in.Attachments[i].Data); err != nil {
				return bus.PostResult{}, err
			}
		}
	}
	return s.postTx(ctx, in, nil)
}

// PostStored posts attachments whose bytes a client already put in the bucket.
func (s *Store) PostStored(ctx context.Context, in bus.PostInput, files []bus.Attachment) (bus.PostResult, error) {
	if s.bucket == nil {
		return bus.PostResult{}, fmt.Errorf("%w: no bucket is configured", bus.ErrInvalid)
	}
	if len(files) > bus.MaxAttachments {
		return bus.PostResult{}, fmt.Errorf("%w: %d attachments; a message carries at most %d", bus.ErrInvalid, len(files), bus.MaxAttachments)
	}
	stored := make([]bus.Attachment, 0, len(files))
	for _, f := range files {
		named, err := bus.PrepareAttachments([]bus.AttachmentInput{{Name: f.Name, ContentType: f.ContentType}})
		if err != nil {
			return bus.PostResult{}, err
		}
		size, err := s.bucket.Size(ctx, f.SHA256)
		if err != nil {
			return bus.PostResult{}, fmt.Errorf("%w: upload %s before posting it: %v", bus.ErrInvalid, f.Name, err)
		}
		if size > bus.MaxAttachmentSize {
			return bus.PostResult{}, fmt.Errorf("%w: %s is %d bytes; the limit is %d", bus.ErrTooLarge, f.Name, size, bus.MaxAttachmentSize)
		}
		stored = append(stored, bus.Attachment{Name: f.Name, ContentType: named[0].ContentType, Size: size, SHA256: f.SHA256})
	}
	return s.postTx(ctx, in, stored)
}

func (s *Store) postTx(ctx context.Context, in bus.PostInput, stored []bus.Attachment) (bus.PostResult, error) {
	var res bus.PostResult
	err := s.tx(ctx, func(tx q) error {
		var err error
		res, err = s.post(ctx, tx, in, stored)
		return err
	})
	return res, err
}

func (s *Store) post(ctx context.Context, tx q, in bus.PostInput, stored []bus.Attachment) (bus.PostResult, error) {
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
	files := stored
	if files == nil {
		var err error
		if files, err = bus.PrepareAttachments(in.Attachments); err != nil {
			return bus.PostResult{}, err
		}
	}
	reason := in.Labels["mission.reason"]
	mentions := make(map[string]bool, len(in.Mentions))
	for _, actor := range in.Mentions {
		if err := bus.ValidActor(actor); err != nil {
			return bus.PostResult{}, err
		}
		mentions[actor] = true
	}

	channel, root := in.Channel, in.Re
	if root != 0 {
		var ch string
		var re sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT channel, re FROM messages WHERE id = ?`, root).Scan(&ch, &re)
		if errors.Is(err, sql.ErrNoRows) {
			return bus.PostResult{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, root)
		}
		if err != nil {
			return bus.PostResult{}, err
		}
		if re.Valid {
			return bus.PostResult{}, fmt.Errorf("%w: message %d is not a thread root", bus.ErrInvalid, root)
		}
		if channel != "" && channel != ch {
			return bus.PostResult{}, fmt.Errorf("%w: thread %d is in channel %q, not %q", bus.ErrInvalid, root, ch, channel)
		}
		channel = ch
	}
	if channel == "" {
		return bus.PostResult{}, fmt.Errorf("%w: a root message needs a channel", bus.ErrInvalid)
	}

	var payloadHash []byte
	if in.IdempotencyKey != "" {
		hash := sha256.Sum256([]byte(bus.PayloadKey(channel, root, in.Text, files)))
		payloadHash = hash[:]
		var id int64
		var storedHash []byte
		err := tx.QueryRowContext(ctx, `SELECT id, payload_hash FROM messages WHERE author = ? AND idempotency_key = ?`,
			in.Author, in.IdempotencyKey).Scan(&id, &storedHash)
		if err == nil {
			if !bytes.Equal(payloadHash, storedHash) {
				return bus.PostResult{}, &bus.IdempotencyConflict{OriginalID: id}
			}
			m, err := loadMessage(ctx, tx, id)
			return bus.PostResult{Message: m, Duplicate: true}, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return bus.PostResult{}, err
		}
	}
	if in.ReplyTo != 0 {
		if _, err := threadRoot(ctx, tx, in.ReplyTo); err != nil {
			return bus.PostResult{}, err
		}
	}
	for i, f := range files {
		var data []byte
		if stored == nil && s.bucket == nil {
			data = in.Attachments[i].Data
		}
		if err := putBlob(ctx, tx, f.SHA256, data); err != nil {
			return bus.PostResult{}, err
		}
	}
	at := s.stamp()
	if err := s.touchActor(ctx, tx, in.Author, in.AuthorName, at); err != nil {
		return bus.PostResult{}, err
	}
	if err := ensureChannel(ctx, tx, channel, in.Private, in.Author, at); err != nil {
		return bus.PostResult{}, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO messages(channel, re, reply_to, author, text, idempotency_key, payload_hash, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, channel, nullID(root), nullID(in.ReplyTo), in.Author, in.Text, nullStr(in.IdempotencyKey),
		payloadHash, at).Scan(&id); err != nil {
		return bus.PostResult{}, err
	}
	for k, v := range in.Labels {
		if _, err := tx.ExecContext(ctx, `INSERT INTO labels(message, key, value) VALUES (?, ?, ?)`, id, k, v); err != nil {
			return bus.PostResult{}, err
		}
	}
	for i, f := range files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO attachments(message, position, name, content_type, size, sha256)
VALUES (?, ?, ?, ?, ?, ?)`, id, i, f.Name, f.ContentType, f.Size, f.SHA256); err != nil {
			return bus.PostResult{}, err
		}
	}
	for a := range mentions {
		n, err := affected(tx.ExecContext(ctx, `INSERT INTO mentions(message, actor) SELECT ?::bigint, id FROM actors WHERE id = ?`, id, a))
		if err != nil {
			return bus.PostResult{}, err
		}
		if n == 0 {
			return bus.PostResult{}, fmt.Errorf("%w: %s", bus.ErrUnknownMention, a)
		}
	}
	thread := root
	if thread == 0 {
		thread = id
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO follows(actor, thread, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`,
		in.Author, thread, at); err != nil {
		return bus.PostResult{}, err
	}
	if err := deliverMentions(ctx, tx, id, thread, in.Author, reason, at, slices.Collect(maps.Keys(mentions))); err != nil {
		return bus.PostResult{}, err
	}
	if root != 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason)
SELECT actor, ?::bigint, 'thread' FROM follows WHERE thread = ? AND actor <> ? AND (NOT ?::boolean OR strpos(actor, '/') = 0)
ON CONFLICT DO NOTHING`, id, root, in.Author, bus.IsAgent(in.Author)); err != nil {
			return bus.PostResult{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason)
SELECT actor, ?::bigint, 'channel' FROM follows WHERE channel = ? AND actor <> ? AND (NOT ?::boolean OR strpos(actor, '/') = 0)
ON CONFLICT DO NOTHING`, id, channel, in.Author, bus.IsAgent(in.Author)); err != nil {
		return bus.PostResult{}, err
	}
	if commander, ok := bus.ConversationWith(channel, root, in.Author); ok {
		if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason)
SELECT id, ?::bigint, 'channel' FROM actors WHERE id = ?
ON CONFLICT DO NOTHING`, id, commander); err != nil {
			return bus.PostResult{}, err
		}
	}
	if err := stopTyping(ctx, tx, in.Author, channel, root); err != nil {
		return bus.PostResult{}, err
	}
	if err := recordChange(ctx, tx, id, "post", in.Author, at); err != nil {
		return bus.PostResult{}, err
	}
	m, err := loadMessage(ctx, tx, id)
	return bus.PostResult{Message: m}, err
}

func deliverMentions(ctx context.Context, tx q, id, thread int64, author, reason string, at time.Time, actors []string) error {
	if reason == "" {
		reason = bus.ReasonMention
	}
	for _, a := range actors {
		if _, err := tx.ExecContext(ctx, `INSERT INTO follows(actor, thread, created_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, a, thread, at); err != nil {
			return err
		}
		if a == author {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason) VALUES (?, ?, ?)
ON CONFLICT(actor, message) DO UPDATE SET reason = excluded.reason, read_at = NULL
WHERE inbox.reason IN ('thread', 'channel')`, a, id, reason); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Edit(ctx context.Context, actor string, id int64, text string, ifRevision int64) (bus.Message, error) {
	if strings.TrimSpace(text) == "" {
		return bus.Message{}, fmt.Errorf("%w: empty text", bus.ErrInvalid)
	}
	var out bus.Message
	err := s.tx(ctx, func(tx q) error {
		m, err := ownMessage(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		if ifRevision != bus.AnyRevision && ifRevision != m.Revision {
			return fmt.Errorf("%w: message %d is at revision %d, not %d", bus.ErrConflict, id, m.Revision, ifRevision)
		}
		known, err := actors(ctx, tx, s.stamp())
		if err != nil {
			return err
		}
		mentions, err := bus.ResolveMentions(m.Channel, actor, text, known)
		if err != nil {
			return err
		}
		at := s.stamp()
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET text = ?, revision = revision + 1, edited_at = ? WHERE id = ?`, text, at, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM mentions WHERE message = ?`, id); err != nil {
			return err
		}
		var added []string
		for _, a := range mentions {
			if _, err := tx.ExecContext(ctx, `INSERT INTO mentions(message, actor) VALUES (?, ?)`, id, a); err != nil {
				return err
			}
			if !slices.Contains(m.Mentions, a) {
				added = append(added, a)
			}
		}
		thread := m.Re
		if thread == 0 {
			thread = id
		}
		if err := deliverMentions(ctx, tx, id, thread, actor, m.Labels["mission.reason"], at, added); err != nil {
			return err
		}
		if err := recordChange(ctx, tx, id, "edit", actor, at); err != nil {
			return err
		}
		out, err = loadMessage(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) Delete(ctx context.Context, actor string, id int64) (bus.Message, error) {
	var out bus.Message
	err := s.tx(ctx, func(tx q) error {
		m, err := ownMessage(ctx, tx, actor, id)
		if err != nil {
			return err
		}
		at := s.stamp()
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET text = '', deleted_at = ? WHERE id = ?`, at, m.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM mentions WHERE message = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE message = ?`, id); err != nil {
			return err
		}
		if err := recordChange(ctx, tx, id, "delete", actor, at); err != nil {
			return err
		}
		out, err = loadMessage(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) React(ctx context.Context, actor string, id int64, emoji string, remove bool) (bus.Message, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Message{}, err
	}
	name, err := bus.NormalizeEmoji(emoji)
	if err != nil {
		return bus.Message{}, err
	}
	var out bus.Message
	err = s.tx(ctx, func(tx q) error {
		m, err := loadMessage(ctx, tx, id)
		if err != nil {
			return err
		}
		if m.DeletedAt != nil {
			return fmt.Errorf("%w: message %d is deleted", bus.ErrInvalid, id)
		}
		at := s.stamp()
		var n int
		if remove {
			n, err = affected(tx.ExecContext(ctx, `DELETE FROM reactions WHERE message = ? AND emoji = ? AND actor = ?`, id, name, actor))
		} else {
			if err := s.touchActor(ctx, tx, actor, "", at); err != nil {
				return err
			}
			n, err = affected(tx.ExecContext(ctx, `INSERT INTO reactions(message, emoji, actor, created_at) VALUES (?, ?, ?, ?)
ON CONFLICT DO NOTHING`, id, name, actor, at))
		}
		if err != nil {
			return err
		}
		if n > 0 {
			if err := recordChange(ctx, tx, id, "react", actor, at); err != nil {
				return err
			}
		}
		out, err = loadMessage(ctx, tx, id)
		return err
	})
	return out, err
}

func ownMessage(ctx context.Context, tx q, actor string, id int64) (bus.Message, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Message{}, err
	}
	m, err := loadMessage(ctx, tx, id)
	if err != nil {
		return m, err
	}
	if m.Author != actor {
		return m, fmt.Errorf("%w: message %d is by %s, not %s", bus.ErrForbidden, id, m.Author, actor)
	}
	if m.DeletedAt != nil {
		return m, fmt.Errorf("%w: message %d is deleted", bus.ErrInvalid, id)
	}
	return m, nil
}

func loadMessage(ctx context.Context, tx q, id int64) (bus.Message, error) {
	ms, err := loadMessages(ctx, tx, `WHERE m.id = ?`, []any{id}, "m.id")
	if err != nil {
		return bus.Message{}, err
	}
	if len(ms) == 0 {
		return bus.Message{}, fmt.Errorf("%w: message %d", bus.ErrNotFound, id)
	}
	return ms[0], nil
}

func recordChange(ctx context.Context, tx q, id int64, kind, actor string, at time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO changes(message, kind, actor, at) VALUES (?, ?, ?, ?)`, nullID(id), kind, actor, at)
	return err
}

func (s *Store) Label(ctx context.Context, actor string, id int64, label string, on bool) (bus.Message, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Message{}, err
	}
	key, value, err := bus.ParseLabel(label)
	if err != nil {
		return bus.Message{}, err
	}
	var out bus.Message
	err = s.tx(ctx, func(tx q) error {
		m, err := loadMessage(ctx, tx, id)
		if err != nil {
			return err
		}
		if m.DeletedAt != nil {
			return fmt.Errorf("%w: message %d is deleted", bus.ErrInvalid, id)
		}
		at := s.stamp()
		var n int
		if on {
			n, err = affected(tx.ExecContext(ctx, `INSERT INTO labels(message, key, value) VALUES (?, ?, ?)
ON CONFLICT(message, key) DO UPDATE SET value = excluded.value WHERE labels.value <> excluded.value`, id, key, value))
		} else {
			n, err = affected(tx.ExecContext(ctx, `DELETE FROM labels WHERE message = ? AND key = ?`, id, key))
		}
		if err != nil {
			return err
		}
		if n > 0 {
			if err := s.touchActor(ctx, tx, actor, "", at); err != nil {
				return err
			}
			if err := recordChange(ctx, tx, id, "label", actor, at); err != nil {
				return err
			}
		}
		out, err = loadMessage(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) Changes(ctx context.Context, after int64, limit int) ([]bus.Change, error) {
	query := `SELECT seq, COALESCE(message, 0), kind, COALESCE(actor, ''), at FROM changes WHERE seq > ? ORDER BY seq`
	args := []any{after}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.q().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Change
	for rows.Next() {
		var c bus.Change
		if err := rows.Scan(&c.Seq, &c.Message, &c.Kind, &c.Actor, &c.At); err != nil {
			return nil, err
		}
		c.At = c.At.UTC()
		out = append(out, c)
	}
	return out, rows.Err()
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

func placeholders(n int) string { return "(" + strings.TrimSuffix(strings.Repeat("?,", n), ",") + ")" }

func loadMessages(ctx context.Context, tx q, where string, args []any, order string) ([]bus.Message, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.id, m.channel, COALESCE(m.re, 0), COALESCE(m.reply_to, 0), m.author, m.text,
	COALESCE(m.idempotency_key, ''), m.created_at, m.revision, m.edited_at, m.deleted_at FROM messages m `+where+` ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	var out []bus.Message
	index := map[int64]int{}
	for rows.Next() {
		var m bus.Message
		var edited, deleted sql.NullTime
		if err := rows.Scan(&m.ID, &m.Channel, &m.Re, &m.ReplyTo, &m.Author, &m.Text, &m.IdempotencyKey, &m.CreatedAt,
			&m.Revision, &edited, &deleted); err != nil {
			rows.Close()
			return nil, err
		}
		m.CreatedAt = m.CreatedAt.UTC()
		m.EditedAt, m.DeletedAt = optionalTime(edited), optionalTime(deleted)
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
	in := placeholders(len(ids))
	each := func(query string, scan func(*sql.Rows) error) error {
		rows, err := tx.QueryContext(ctx, query, ids...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err = each(`SELECT message, key, value FROM labels WHERE message IN `+in, func(r *sql.Rows) error {
		var id int64
		var k, v string
		if err := r.Scan(&id, &k, &v); err != nil {
			return err
		}
		m := &out[index[id]]
		if m.Labels == nil {
			m.Labels = map[string]string{}
		}
		m.Labels[k] = v
		return nil
	})
	if err == nil {
		err = each(`SELECT message, emoji, actor FROM reactions WHERE message IN `+in+` ORDER BY message, emoji, created_at, actor`, func(r *sql.Rows) error {
			var id int64
			var emoji, a string
			if err := r.Scan(&id, &emoji, &a); err != nil {
				return err
			}
			m := &out[index[id]]
			if m.Reactions == nil {
				m.Reactions = map[string][]string{}
			}
			m.Reactions[emoji] = append(m.Reactions[emoji], a)
			return nil
		})
	}
	if err == nil {
		err = each(`SELECT message, actor FROM mentions WHERE message IN `+in+` ORDER BY message, actor`, func(r *sql.Rows) error {
			var id int64
			var a string
			if err := r.Scan(&id, &a); err != nil {
				return err
			}
			m := &out[index[id]]
			m.Mentions = append(m.Mentions, a)
			return nil
		})
	}
	if err == nil {
		err = each(`SELECT message, id, name, content_type, size, sha256 FROM attachments WHERE message IN `+in+` ORDER BY message, position`, func(r *sql.Rows) error {
			var id int64
			var a bus.Attachment
			if err := r.Scan(&id, &a.ID, &a.Name, &a.ContentType, &a.Size, &a.SHA256); err != nil {
				return err
			}
			m := &out[index[id]]
			m.Attachments = append(m.Attachments, a)
			return nil
		})
	}
	return out, err
}

func (s *Store) Read(ctx context.Context, f bus.ReadFilter) ([]bus.Message, error) {
	var where []string
	var args []any
	if f.Channel != "" {
		where, args = append(where, "m.channel = ?"), append(args, f.Channel)
	}
	if f.Prefix != "" {
		p := strings.TrimSuffix(f.Prefix, "/")
		where = append(where, "(m.channel = ? OR left(m.channel, ?) = ?)")
		args = append(args, p, len(p)+1, p+"/")
	}
	if f.Thread != 0 {
		root, err := threadRoot(ctx, s.q(), f.Thread)
		if err != nil {
			return nil, err
		}
		where, args = append(where, "(m.id = ? OR m.re = ?)"), append(args, root, root)
	}
	if f.Author != "" {
		where, args = append(where, "m.author = ?"), append(args, f.Author)
	}
	if f.Text != "" {
		where, args = append(where, "strpos(m.text, ?) > 0"), append(args, f.Text)
	}
	for _, k := range f.LabelKeys {
		where = append(where, "EXISTS (SELECT 1 FROM labels l WHERE l.message = m.id AND l.key = ?)")
		args = append(args, k)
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
	out, err := loadMessages(ctx, s.q(), clause, args, order)
	if err != nil {
		return nil, err
	}
	if newest {
		slices.Reverse(out)
	}
	return out, nil
}

func (s *Store) CreateChannel(ctx context.Context, path string, private bool, actor string) error {
	if err := bus.ValidChannel(path); err != nil {
		return err
	}
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
		at := s.stamp()
		if err := s.touchActor(ctx, tx, actor, "", at); err != nil {
			return err
		}
		return ensureChannel(ctx, tx, path, private, actor, at)
	})
}

func (s *Store) ArchiveChannel(ctx context.Context, actor, path string, archived bool) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if err := bus.ValidChannel(path); err != nil {
		return err
	}
	now := s.stamp()
	at, by := sql.NullTime{Time: now, Valid: archived}, actor
	if !archived {
		by = ""
	}
	return s.tx(ctx, func(tx q) error {
		res, err := tx.ExecContext(ctx, `UPDATE channels SET archived_at = ?, archived_by = ? WHERE path = ?`, at, by, path)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: channel %s", bus.ErrNotFound, path)
		}
		return recordChange(ctx, tx, 0, "archive", actor, now)
	})
}

func (s *Store) Channels(ctx context.Context, f bus.ChannelFilter) ([]bus.Channel, error) {
	if f.Actor != "" {
		if err := bus.ValidActor(f.Actor); err != nil {
			return nil, err
		}
	}
	var where []string
	args := []any{f.Actor, f.Actor, f.Actor}
	if f.Prefix != "" {
		p := strings.TrimSuffix(f.Prefix, "/")
		where = append(where, "(c.path = ? OR left(c.path, ?) = ?)")
		args = append(args, p, len(p)+1, p+"/")
	}
	if !f.IncludePrivate {
		where = append(where, "NOT c.private")
	}
	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}
	rows, err := s.q().QueryContext(ctx, `SELECT c.path, c.private, c.created_by, c.created_at, c.archived_at, c.archived_by,
	COALESCE((SELECT MAX(id) FROM messages WHERE channel = c.path), 0),
	(SELECT COUNT(*) FROM messages WHERE channel = c.path),
	CASE WHEN ?::text = '' THEN 0 ELSE (
		SELECT COUNT(*) FROM messages WHERE channel = c.path AND author <> ?::text AND id > COALESCE(
			(SELECT last_read_id FROM read_positions WHERE actor = ?::text AND channel = c.path), 0)
	) END
FROM channels c `+clause+` ORDER BY c.path`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Channel
	for rows.Next() {
		var c bus.Channel
		var archived sql.NullTime
		if err := rows.Scan(&c.Path, &c.Private, &c.CreatedBy, &c.CreatedAt, &archived, &c.ArchivedBy, &c.LastID, &c.Count, &c.Unread); err != nil {
			return nil, err
		}
		c.CreatedAt = c.CreatedAt.UTC()
		if archived.Valid {
			at := archived.Time.UTC()
			c.ArchivedAt = &at
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) Actors(ctx context.Context) ([]bus.Actor, error) {
	return actors(ctx, s.q(), s.stamp())
}

func (s *Store) RegisterActor(ctx context.Context, id, name string) error {
	if err := bus.ValidActor(id); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error { return s.touchActor(ctx, tx, id, name, s.stamp()) })
}

func actors(ctx context.Context, tx q, now time.Time) ([]bus.Actor, error) {
	rows, err := tx.QueryContext(ctx, `SELECT a.id, a.name, a.first_seen, a.last_seen, p.until FROM actors a
LEFT JOIN presence p ON p.actor = a.id AND p.until > ? ORDER BY a.id`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Actor
	for rows.Next() {
		var a bus.Actor
		var live sql.NullTime
		if err := rows.Scan(&a.ID, &a.Name, &a.FirstSeen, &a.LastSeen, &live); err != nil {
			return nil, err
		}
		a.FirstSeen, a.LastSeen, a.LiveUntil = a.FirstSeen.UTC(), a.LastSeen.UTC(), optionalTime(live)
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) Inbox(ctx context.Context, iq bus.InboxQuery) ([]bus.InboxEntry, error) {
	if err := bus.ValidActor(iq.Actor); err != nil {
		return nil, err
	}
	query := `SELECT message, reason, read_at, snoozed_until, done_at FROM inbox WHERE actor = ?`
	args := []any{iq.Actor}
	switch {
	case iq.Done:
		query += ` AND done_at IS NOT NULL`
	case iq.Snoozed:
		query += ` AND done_at IS NULL AND snoozed_until > ?`
		args = append(args, s.stamp())
	default:
		query += ` AND done_at IS NULL AND (snoozed_until IS NULL OR snoozed_until <= ?)`
		args = append(args, s.stamp())
	}
	if iq.Tags {
		query += ` AND EXISTS (SELECT 1 FROM follows f JOIN messages m ON m.id = inbox.message
WHERE f.actor = inbox.actor AND f.thread = COALESCE(m.re, m.id))`
	} else if !bus.IsAgent(iq.Actor) && iq.Reason != bus.ReasonThread && !iq.Snoozed && !iq.Done {
		query += ` AND reason IN ('decision', 'failure', 'checkpoint')`
	}
	if iq.UnreadOnly {
		query += ` AND read_at IS NULL`
	}
	if iq.Reason != "" {
		if err := bus.ValidReason(iq.Reason); err != nil {
			return nil, err
		}
		query += ` AND reason = ?`
		args = append(args, iq.Reason)
	}
	if iq.After > 0 {
		query += ` AND message > ?`
		args = append(args, iq.After)
	}
	query += ` ORDER BY message`
	if iq.Limit > 0 {
		query += ` LIMIT ?`
		args = append(args, iq.Limit)
	}
	rows, err := s.q().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var entries []bus.InboxEntry
	var ids []any
	for rows.Next() {
		var e bus.InboxEntry
		var id int64
		var readAt, snoozed, done sql.NullTime
		if err := rows.Scan(&id, &e.Reason, &readAt, &snoozed, &done); err != nil {
			rows.Close()
			return nil, err
		}
		e.Actor, e.Message.ID = iq.Actor, id
		e.ReadAt, e.Snoozed, e.DoneAt = optionalTime(readAt), optionalTime(snoozed), optionalTime(done)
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
	msgs, err := loadMessages(ctx, s.q(), `WHERE m.id IN `+placeholders(len(ids)), ids, "m.id")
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

func (s *Store) Follow(ctx context.Context, actor string, t bus.FollowTarget) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if err := bus.ValidTarget(t); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
		at := s.stamp()
		if err := s.touchActor(ctx, tx, actor, "", at); err != nil {
			return err
		}
		if t.Channel != "" {
			if err := ensureChannel(ctx, tx, t.Channel, false, actor, at); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO follows(actor, channel, created_at, watched) VALUES (?, ?, ?, true)
ON CONFLICT (channel, actor) WHERE channel IS NOT NULL DO UPDATE SET watched = true`, actor, t.Channel, at)
			return err
		}
		root, err := threadRoot(ctx, tx, t.Thread)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO follows(actor, thread, created_at, watched) VALUES (?, ?, ?, true)
ON CONFLICT (thread, actor) WHERE thread IS NOT NULL DO UPDATE SET watched = true`, actor, root, at)
		return err
	})
}

func threadRoot(ctx context.Context, tx q, id int64) (int64, error) {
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

func (s *Store) Unfollow(ctx context.Context, actor string, t bus.FollowTarget) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if err := bus.ValidTarget(t); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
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

func (s *Store) Follows(ctx context.Context, actor string) ([]bus.FollowTarget, error) {
	return s.follows(ctx, actor, "")
}

func (s *Store) Watches(ctx context.Context, actor string) ([]bus.FollowTarget, error) {
	return s.follows(ctx, actor, " AND watched")
}

func (s *Store) follows(ctx context.Context, actor, where string) ([]bus.FollowTarget, error) {
	if err := bus.ValidActor(actor); err != nil {
		return nil, err
	}
	rows, err := s.q().QueryContext(ctx, `SELECT COALESCE(channel, ''), COALESCE(thread, 0)
FROM follows WHERE actor = ?`+where+` ORDER BY channel IS NULL, channel, thread`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.FollowTarget
	for rows.Next() {
		var t bus.FollowTarget
		if err := rows.Scan(&t.Channel, &t.Thread); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) MarkRead(ctx context.Context, actor string, ids []int64) (int, error) {
	return s.markEntries(ctx, actor, ids, s.stamp(), "read_at IS NULL")
}

func (s *Store) MarkUnread(ctx context.Context, actor string, ids []int64) (int, error) {
	return s.markEntries(ctx, actor, ids, nil, "read_at IS NOT NULL")
}

func (s *Store) Snooze(ctx context.Context, actor string, ids []int64, until time.Time) (int, error) {
	if until.IsZero() {
		return s.updateEntries(ctx, actor, ids, `snoozed_until = NULL`, nil, "snoozed_until IS NOT NULL")
	}
	return s.updateEntries(ctx, actor, ids, `snoozed_until = ?::timestamptz, read_at = NULL, done_at = NULL`, []any{until.UTC()}, "true")
}

func (s *Store) Done(ctx context.Context, actor string, ids []int64, done bool) (int, error) {
	if !done {
		return s.updateEntries(ctx, actor, ids, `done_at = NULL`, nil, "done_at IS NOT NULL")
	}
	at := s.stamp()
	return s.updateEntries(ctx, actor, ids, `done_at = ?::timestamptz, read_at = COALESCE(read_at, ?::timestamptz), snoozed_until = NULL`,
		[]any{at, at}, "done_at IS NULL")
}

func (s *Store) markEntries(ctx context.Context, actor string, ids []int64, readAt any, condition string) (int, error) {
	return s.updateEntries(ctx, actor, ids, `read_at = ?::timestamptz`, []any{readAt}, condition)
}

func (s *Store) updateEntries(ctx context.Context, actor string, ids []int64, set string, values []any, condition string) (int, error) {
	if err := bus.ValidActor(actor); err != nil || len(ids) == 0 {
		return 0, err
	}
	args := append(values, actor)
	for _, id := range ids {
		if id <= 0 {
			return 0, fmt.Errorf("%w: message id %d", bus.ErrInvalid, id)
		}
		args = append(args, id)
	}
	return affected(s.q().ExecContext(ctx, `UPDATE inbox SET `+set+` WHERE actor = ? AND `+condition+` AND message IN `+placeholders(len(ids)), args...))
}

func (s *Store) MarkReadThrough(ctx context.Context, actor string, through int64) (int, error) {
	if err := bus.ValidActor(actor); err != nil {
		return 0, err
	}
	if through < 0 {
		return 0, fmt.Errorf("%w: message id %d", bus.ErrInvalid, through)
	}
	query := `UPDATE inbox SET read_at = ? WHERE actor = ? AND read_at IS NULL`
	args := []any{s.stamp(), actor}
	if through > 0 {
		query += ` AND message <= ?`
		args = append(args, through)
	}
	return affected(s.q().ExecContext(ctx, query, args...))
}

func affected(r sql.Result, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	return int(n), err
}

func (s *Store) SetReadPosition(ctx context.Context, actor, channel string, lastReadID int64) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if err := bus.ValidChannel(channel); err != nil {
		return err
	}
	if lastReadID < 0 {
		return fmt.Errorf("%w: message id %d", bus.ErrInvalid, lastReadID)
	}
	return s.tx(ctx, func(tx q) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels WHERE path = ?)`, channel).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: channel %q", bus.ErrNotFound, channel)
		}
		at := s.stamp()
		if err := s.touchActor(ctx, tx, actor, "", at); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO read_positions(actor, channel, last_read_id, updated_at)
VALUES (?, ?, ?, ?) ON CONFLICT(actor, channel) DO UPDATE SET
	last_read_id = excluded.last_read_id, updated_at = excluded.updated_at
WHERE excluded.last_read_id > read_positions.last_read_id`, actor, channel, lastReadID, at)
		return err
	})
}

func (s *Store) ReadPositions(ctx context.Context, actor string) ([]bus.ReadPosition, error) {
	if err := bus.ValidActor(actor); err != nil {
		return nil, err
	}
	rows, err := s.q().QueryContext(ctx, `SELECT channel, last_read_id, updated_at FROM read_positions WHERE actor = ? ORDER BY channel`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.ReadPosition
	for rows.Next() {
		p := bus.ReadPosition{Actor: actor}
		if err := rows.Scan(&p.Channel, &p.LastReadID, &p.UpdatedAt); err != nil {
			return nil, err
		}
		p.UpdatedAt = p.UpdatedAt.UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) Head(ctx context.Context) (int64, error) {
	return s.cursor(ctx, `SELECT COALESCE(MAX(id), 0) FROM messages`)
}

func (s *Store) Rev(ctx context.Context) (int64, error) {
	return s.cursor(ctx, `SELECT COALESCE(MAX(seq), 0) FROM changes`)
}

func (s *Store) cursor(ctx context.Context, query string) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, query).Scan(&n)
	return n, err
}

func (s *Store) Wait(ctx context.Context, after int64) (int64, error) {
	return s.waitFor(ctx, after, s.Head)
}

func (s *Store) WaitRev(ctx context.Context, after int64) (int64, error) {
	return s.waitFor(ctx, after, s.Rev)
}

// waitFor re-polls the cursor: a pooled connection keeps no LISTEN session.
func (s *Store) waitFor(ctx context.Context, after int64, cursor func(context.Context) (int64, error)) (int64, error) {
	t := time.NewTicker(s.poll)
	defer t.Stop()
	for {
		id, err := cursor(ctx)
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if err != nil {
			return 0, err
		}
		if id > after {
			return id, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-t.C:
		}
	}
}
