package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/transfer"
)

const movedTable = "moved_bus"

var parentsFirst = []string{
	"actors", "channels", "messages", "labels", "mentions", "inbox", "follows", "read_positions", "heartbeats",
	"attachments", "changes", "reactions", "schedules", "slack_links", "slack_cursor", "typing", "sync_links",
	"sync_cursors", "unfurls", "unfurl_hidden", "presence", "dispatch_floor", "dispatch_jobs", "dispatch_sessions", "delegations", "reports",
	"credentials", "missions", "mission_outbox", "mission_journal", "mission_repos", "mission_checkouts",
	"mission_projects", "usage_turns", "thread_holders", "memory_notes",
}

func (s *Store) moved(ctx context.Context) error {
	var there bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?)`, movedTable).Scan(&there); err != nil || !there {
		return err
	}
	var to, at string
	if err := s.db.QueryRowContext(ctx, `SELECT destination, at FROM `+movedTable).Scan(&to, &at); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s moved to %s at %s; point this machine at the lab with: just mission-remote", bus.ErrMoved, s.path, to, at)
}

var errRehearsal = errors.New("rehearsal")

func (s *Store) Relocate(ctx context.Context, to string, copy func([]transfer.Table) error) (string, error) {
	backup := ""
	err := s.tx(ctx, func(tx *sql.Tx) error {
		tables, err := snapshot(ctx, tx)
		if err != nil {
			return err
		}
		if to != "" {
			backup = s.path + ".before-move-" + s.now().UTC().Format("20060102T150405Z")
			if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, backup); err != nil {
				return fmt.Errorf("backup %s: %w", backup, err)
			}
		}
		if err := copy(tables); err != nil {
			return err
		}
		if to == "" {
			return errRehearsal
		}
		return s.seal(ctx, tx, to)
	})
	if errors.Is(err, errRehearsal) {
		err = nil
	}
	return backup, err
}

func (s *Store) seal(ctx context.Context, tx *sql.Tx, to string) error {
	if _, err := tx.ExecContext(ctx, `CREATE TABLE `+movedTable+` (destination TEXT NOT NULL, at TEXT NOT NULL)`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO `+movedTable+` VALUES (?, ?)`, to, s.stamp()); err != nil {
		return err
	}
	for _, t := range parentsFirst {
		for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(`CREATE TRIGGER moved_%s_%s BEFORE %s ON %s BEGIN
	SELECT RAISE(ABORT, 'this bus moved to Postgres; restart this program after: just mission-remote'); END`, t, strings.ToLower(op), op, t)); err != nil {
				return err
			}
		}
	}
	return nil
}

func snapshot(ctx context.Context, tx *sql.Tx) ([]transfer.Table, error) {
	names, err := column(ctx, tx, `SELECT name FROM sqlite_master WHERE type = 'table'
AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'messages_fts%' AND name <> 'schema_version'`)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if !slices.Contains(parentsFirst, n) {
			return nil, fmt.Errorf("%w: table %s has no place in the move", bus.ErrInvalid, n)
		}
	}
	out := make([]transfer.Table, 0, len(parentsFirst))
	for _, n := range parentsFirst {
		t, err := readTable(ctx, tx, n)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", n, err)
		}
		out = append(out, t)
	}
	return out, nil
}

func column(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func readTable(ctx context.Context, tx *sql.Tx, name string) (transfer.Table, error) {
	t := transfer.Table{Name: name}
	err := tx.QueryRowContext(ctx, `SELECT seq FROM sqlite_sequence WHERE name = ?`, name).Scan(&t.LastID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return t, err
	}
	order := ""
	if name == "messages" {
		order = " ORDER BY id"
	}
	rows, err := tx.QueryContext(ctx, `SELECT * FROM `+name+order)
	if err != nil {
		return t, err
	}
	defer rows.Close()
	if t.Columns, err = rows.Columns(); err != nil {
		return t, err
	}
	for rows.Next() {
		row := make([]any, len(t.Columns))
		into := make([]any, len(row))
		for i := range row {
			into[i] = &row[i]
		}
		if err := rows.Scan(into...); err != nil {
			return t, err
		}
		t.Rows = append(t.Rows, row)
	}
	return t, rows.Err()
}
