package sqlitebus

import (
	"context"
	"database/sql"

	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) Typing(ctx context.Context, actor, channel string, thread int64) error {
	if err := bus.ValidTyping(actor, channel, thread); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		now := s.now()
		at := now.UTC().Format(timeLayout)
		if _, err := tx.ExecContext(ctx, `DELETE FROM typing WHERE until <= ?`, at); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO typing(actor, channel, thread, until) VALUES (?, ?, ?, ?)
ON CONFLICT DO UPDATE SET until = excluded.until`, actor, channel, thread, now.Add(bus.TypingTTL).UTC().Format(timeLayout)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO changes(message, kind, actor, at) VALUES (NULL, 'typing', ?, ?)`, actor, at)
		return err
	})
}

func (s *Store) Typers(ctx context.Context) ([]bus.Typer, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT actor, channel, thread, until FROM typing WHERE until > ? ORDER BY channel, thread, actor`, s.stamp())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Typer
	for rows.Next() {
		var t bus.Typer
		var until string
		if err := rows.Scan(&t.Actor, &t.Channel, &t.Thread, &until); err != nil {
			return nil, err
		}
		t.Until = parseTime(until)
		out = append(out, t)
	}
	return out, rows.Err()
}

func stopTyping(ctx context.Context, tx *sql.Tx, actor, channel string, thread int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM typing WHERE actor = ? AND channel = ? AND thread = ?`, actor, channel, thread)
	return err
}
