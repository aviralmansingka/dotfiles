package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) Beat(ctx context.Context, run string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO heartbeats(run, beat_at) VALUES (?, ?)
ON CONFLICT(run) DO UPDATE SET beat_at = excluded.beat_at`, run, at.UTC().Format(timeLayout))
	return err
}

func (s *Store) LastBeat(ctx context.Context, run string) (time.Time, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT beat_at FROM heartbeats WHERE run = ?`, run).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return parseTime(v), true, nil
}
