package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type DispatchJob struct {
	ID      int64  `json:"id"`
	Actor   string `json:"actor"`
	Thread  int64  `json:"thread"`
	Message int64  `json:"message"`
	State   string `json:"state"`
	Tries   int    `json:"tries"`
	Error   string `json:"error,omitempty"`
}

type DispatchSession struct {
	Actor       string `json:"actor"`
	Thread      int64  `json:"thread"`
	Harness     string `json:"harness"`
	Session     string `json:"session"`
	LastMessage int64  `json:"last_message"`
}

func (s *Store) SetPresence(ctx context.Context, actor string, ttl time.Duration) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if ttl <= 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM presence WHERE actor = ?`, actor)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO presence(actor, until) VALUES (?, ?)
ON CONFLICT(actor) DO UPDATE SET until = excluded.until`, actor, stamp(s.now().Add(ttl)))
	return err
}

func (s *Store) Live(ctx context.Context, actor string) (bool, error) {
	var live bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM presence WHERE actor = ? AND until > ?)`, actor, s.stamp()).Scan(&live)
	return live, err
}

func (s *Store) DispatchFloor(ctx context.Context) (int64, error) {
	var floor int64
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO dispatch_floor(id, message) SELECT 1, COALESCE(MAX(id), 0) FROM messages WHERE true
ON CONFLICT(id) DO NOTHING`); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT message FROM dispatch_floor WHERE id = 1`).Scan(&floor)
	})
	return floor, err
}

func (s *Store) QueueDispatch(ctx context.Context, floor int64) (int, error) {
	now := s.stamp()
	return affected(s.db.ExecContext(ctx, `INSERT INTO dispatch_jobs(actor, thread, message, not_before, created_at)
SELECT i.actor, COALESCE(m.re, m.id), m.id, ?, ? FROM inbox i JOIN messages m ON m.id = i.message
WHERE i.read_at IS NULL AND i.done_at IS NULL AND (i.snoozed_until IS NULL OR i.snoozed_until <= ?) AND i.message > ? AND instr(i.actor, '/') > 0 AND instr(m.author, '/') = 0 AND m.deleted_at IS NULL
	AND EXISTS (SELECT 1 FROM follows f WHERE f.actor = i.actor AND (f.thread = COALESCE(m.re, m.id) OR m.re IS NULL AND f.channel = m.channel))
	AND NOT EXISTS (SELECT 1 FROM presence p WHERE p.actor = i.actor AND p.until > ?)
ORDER BY m.id
ON CONFLICT(actor, message) DO NOTHING`, now, now, now, floor, now))
}

func (s *Store) ClaimDispatch(ctx context.Context, limit int, lease time.Duration) ([]DispatchJob, error) {
	if limit <= 0 {
		return nil, nil
	}
	var jobs []DispatchJob
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		rows, err := tx.QueryContext(ctx, `SELECT id, actor, thread, message, tries FROM dispatch_jobs j
WHERE ((state = 'queued' AND not_before <= ?) OR (state = 'running' AND lease_until <= ?))
	AND NOT EXISTS (SELECT 1 FROM dispatch_jobs o WHERE o.actor = j.actor AND o.thread = j.thread AND o.id < j.id AND o.state IN ('queued', 'running'))
ORDER BY id LIMIT ?`, now, now, limit)
		if err != nil {
			return err
		}
		for rows.Next() {
			var j DispatchJob
			if err := rows.Scan(&j.ID, &j.Actor, &j.Thread, &j.Message, &j.Tries); err != nil {
				rows.Close()
				return err
			}
			j.Tries++
			j.State = "running"
			jobs = append(jobs, j)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		until := stamp(s.now().Add(lease))
		for _, j := range jobs {
			if _, err := tx.ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'running', tries = ?, lease_until = ? WHERE id = ?`, j.Tries, until, j.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return jobs, err
}

func (s *Store) RenewDispatch(ctx context.Context, id int64, lease time.Duration) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dispatch_jobs SET lease_until = ? WHERE id = ? AND state = 'running'`, stamp(s.now().Add(lease)), id)
	return err
}

func (s *Store) EndDispatch(ctx context.Context, id int64, state, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dispatch_jobs SET state = ?, error = ?, lease_until = NULL WHERE id = ?`, state, reason, id)
	return err
}

func (s *Store) RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'queued', not_before = ?, error = ?, lease_until = NULL WHERE id = ?`, stamp(at), reason, id)
	return err
}

func (s *Store) DispatchJobs(ctx context.Context) ([]DispatchJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, actor, thread, message, state, tries, error FROM dispatch_jobs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DispatchJob
	for rows.Next() {
		var j DispatchJob
		if err := rows.Scan(&j.ID, &j.Actor, &j.Thread, &j.Message, &j.State, &j.Tries, &j.Error); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) DispatchOpen(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM dispatch_jobs WHERE state IN ('queued', 'running')`).Scan(&n)
	return n, err
}

func (s *Store) DispatchSession(ctx context.Context, actor string, thread int64) (DispatchSession, error) {
	d := DispatchSession{Actor: actor, Thread: thread}
	err := s.db.QueryRowContext(ctx, `SELECT harness, session, last_message FROM dispatch_sessions WHERE actor = ? AND thread = ?`, actor, thread).
		Scan(&d.Harness, &d.Session, &d.LastMessage)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	return d, err
}

func (s *Store) SetDispatchSession(ctx context.Context, d DispatchSession) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO dispatch_sessions(actor, thread, harness, session, last_message, updated_at) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(actor, thread) DO UPDATE SET harness = excluded.harness, session = excluded.session, last_message = excluded.last_message, updated_at = excluded.updated_at`,
		d.Actor, d.Thread, d.Harness, d.Session, d.LastMessage, s.stamp())
	return err
}
