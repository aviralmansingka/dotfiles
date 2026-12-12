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

func (s *Store) Heartbeats(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT run, beat_at FROM heartbeats`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	beats := make(map[string]string)
	for rows.Next() {
		var run, at string
		if err := rows.Scan(&run, &at); err != nil {
			return nil, err
		}
		beats[run] = at
	}
	return beats, rows.Err()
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
