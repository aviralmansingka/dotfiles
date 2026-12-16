package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) PutLink(ctx context.Context, l bus.Link) error {
	if err := bus.ValidLink(l); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := loadMessage(ctx, tx, l.Message); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_links(system, key, message, origin) VALUES (?, ?, ?, ?)
ON CONFLICT DO NOTHING`, l.System, l.Key, l.Message, l.Origin); err != nil {
			return err
		}
		stored, err := scanLink(tx.QueryRowContext(ctx, `SELECT system, key, message, origin FROM sync_links
WHERE system = ? AND (key = ? OR message = ?)`, l.System, l.Key, l.Message))
		if err != nil {
			return err
		}
		if stored != l {
			return fmt.Errorf("%w: link %+v conflicts with %+v", bus.ErrInvalid, l, stored)
		}
		return nil
	})
}

func (s *Store) LinkByKey(ctx context.Context, system, key string) (bus.Link, error) {
	return scanLink(s.db.QueryRowContext(ctx, `SELECT system, key, message, origin FROM sync_links WHERE system = ? AND key = ?`, system, key))
}

func (s *Store) LinkByMessage(ctx context.Context, system string, message int64) (bus.Link, error) {
	return scanLink(s.db.QueryRowContext(ctx, `SELECT system, key, message, origin FROM sync_links WHERE system = ? AND message = ?`, system, message))
}

func scanLink(row *sql.Row) (bus.Link, error) {
	var l bus.Link
	err := row.Scan(&l.System, &l.Key, &l.Message, &l.Origin)
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("%w: link", bus.ErrNotFound)
	}
	return l, err
}

func (s *Store) SyncCursor(ctx context.Context, system, name string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM sync_cursors WHERE system = ? AND name = ?`, system, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s cursor %s", bus.ErrNotFound, system, name)
	}
	return v, err
}

func (s *Store) SetSyncCursor(ctx context.Context, system, name, value string) error {
	if system == "" || name == "" {
		return fmt.Errorf("%w: cursor %q/%q", bus.ErrInvalid, system, name)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sync_cursors(system, name, value) VALUES (?, ?, ?)
ON CONFLICT(system, name) DO UPDATE SET value = excluded.value`, system, name, value)
	return err
}
