package sqlitebus

import (
	"context"
	"database/sql"

	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) Hold(ctx context.Context, actor string, thread int64, holder string) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if holder != "" {
		if err := bus.ValidActor(holder); err != nil {
			return err
		}
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		root, err := threadRoot(ctx, tx, thread)
		if err != nil {
			return err
		}
		if holder == "" {
			_, err := tx.ExecContext(ctx, `DELETE FROM thread_holders WHERE thread = ?`, root)
			return err
		}
		if err := s.touchActor(ctx, tx, holder, "", s.stamp()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO thread_holders(thread, actor) VALUES (?, ?)
ON CONFLICT(thread) DO UPDATE SET actor = excluded.actor`, root, holder)
		return err
	})
}

func (s *Store) Addressee(ctx context.Context, author, channel string, thread int64) (string, error) {
	return addressee(ctx, s.db, author, channel, thread)
}

func addressee(ctx context.Context, tx rowQueryer, author, channel string, root int64) (string, error) {
	var a bus.Audience
	err := tx.QueryRowContext(ctx, `SELECT
	COALESCE((SELECT t.actor FROM messages m JOIN mentions t ON t.message = m.id
		WHERE (m.id = ? OR m.re = ?) AND m.author = ? AND instr(t.actor, '/') > 0 ORDER BY m.id DESC, t.actor LIMIT 1), ''),
	COALESCE((SELECT actor FROM thread_holders WHERE thread = ?), ''),
	COALESCE((SELECT author FROM messages WHERE channel = ? AND author LIKE ? ORDER BY CASE WHEN author LIKE ? THEN 0 ELSE 1 END LIMIT 1), ''),
	EXISTS(SELECT 1 FROM actors WHERE id = ?)`,
		root, root, author, root, channel, bus.CaptainsOf(channel), author+"/%", bus.CommanderOf(author)).
		Scan(&a.Tagged, &a.Holder, &a.Captain, &a.Commanded)
	return a.Addressee(channel, author), err
}
