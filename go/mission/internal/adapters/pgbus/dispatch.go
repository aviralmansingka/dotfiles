package pgbus

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) SetPresence(ctx context.Context, actor string, ttl time.Duration) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	if ttl <= 0 {
		_, err := s.q().ExecContext(ctx, `DELETE FROM presence WHERE actor = ?`, actor)
		return err
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO presence(actor, until) VALUES (?, ?)
ON CONFLICT(actor) DO UPDATE SET until = excluded.until`, actor, s.stamp().Add(ttl))
	return err
}

func (s *Store) Live(ctx context.Context, actor string) (bool, error) {
	var live bool
	err := s.q().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM presence WHERE actor = ? AND until > ?)`, actor, s.stamp()).Scan(&live)
	return live, err
}

func (s *Store) DispatchFloor(ctx context.Context) (int64, error) {
	var floor int64
	err := s.tx(ctx, func(tx q) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO dispatch_floor(id, message) SELECT 1, COALESCE(MAX(id), 0) FROM messages
ON CONFLICT(id) DO NOTHING`); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT message FROM dispatch_floor WHERE id = 1`).Scan(&floor)
	})
	return floor, err
}

func (s *Store) QueueDispatch(ctx context.Context, floor int64) (int, error) {
	var n int
	err := s.tx(ctx, func(tx q) error {
		now := s.stamp()
		var err error
		n, err = affected(tx.ExecContext(ctx, `INSERT INTO dispatch_jobs(actor, thread, message, not_before, created_at)
SELECT i.actor, CASE WHEN m.re IS NULL AND m.channel = 'commander' AND i.actor LIKE '%/commander' THEN 0 ELSE COALESCE(m.re, m.id) END, m.id, ?::timestamptz, ?::timestamptz FROM inbox i JOIN messages m ON m.id = i.message
WHERE i.read_at IS NULL AND i.done_at IS NULL AND (i.snoozed_until IS NULL OR i.snoozed_until <= ?) AND i.message > ?
	AND strpos(i.actor, '/') > 0 AND strpos(m.author, '/') = 0 AND m.deleted_at IS NULL
	AND (EXISTS (SELECT 1 FROM follows f WHERE f.actor = i.actor AND (f.thread = COALESCE(m.re, m.id) OR m.re IS NULL AND f.channel = m.channel))
		OR m.re IS NULL AND m.channel = 'commander' AND i.actor = m.author || '/commander')
	AND NOT EXISTS (SELECT 1 FROM presence p WHERE p.actor = i.actor AND p.until > ?)
ORDER BY m.id
ON CONFLICT(actor, message) DO NOTHING`, now, now, now, floor, now))
		return err
	})
	return n, err
}

func (s *Store) ClaimDispatch(ctx context.Context, limit int, lease time.Duration, scope bus.DispatchScope) ([]bus.DispatchJob, error) {
	if limit <= 0 {
		return nil, nil
	}
	var jobs []bus.DispatchJob
	err := s.tx(ctx, func(tx q) error {
		now := s.stamp()
		rows, err := tx.QueryContext(ctx, `SELECT id, actor, thread, message, tries FROM dispatch_jobs j
WHERE ((state = 'queued' AND not_before <= ?) OR (state = 'running' AND lease_until <= ?))
	AND NOT EXISTS (SELECT 1 FROM dispatch_jobs o WHERE o.actor = j.actor AND o.thread = j.thread AND o.id < j.id AND o.state IN ('queued', 'running'))
ORDER BY id`, now, now)
		if err != nil {
			return err
		}
		for rows.Next() {
			var j bus.DispatchJob
			if err := rows.Scan(&j.ID, &j.Actor, &j.Thread, &j.Message, &j.Tries); err != nil {
				rows.Close()
				return err
			}
			if !scope.Claims(j.Actor) || len(jobs) == limit {
				continue
			}
			j.Tries++
			j.State = "running"
			jobs = append(jobs, j)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, j := range jobs {
			if _, err := tx.ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'running', tries = ?, lease_until = ? WHERE id = ?`, j.Tries, now.Add(lease), j.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return jobs, err
}

func (s *Store) RenewDispatch(ctx context.Context, id int64, lease time.Duration) error {
	_, err := s.q().ExecContext(ctx, `UPDATE dispatch_jobs SET lease_until = ? WHERE id = ? AND state = 'running'`, s.stamp().Add(lease), id)
	return err
}

func (s *Store) EndDispatch(ctx context.Context, id int64, state, reason string) error {
	_, err := s.q().ExecContext(ctx, `UPDATE dispatch_jobs SET state = ?, error = ?, lease_until = NULL WHERE id = ?`, state, reason, id)
	return err
}

func (s *Store) RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error {
	_, err := s.q().ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'queued', not_before = ?, error = ?, lease_until = NULL WHERE id = ?`, at.UTC(), reason, id)
	return err
}

func (s *Store) DispatchJobs(ctx context.Context) ([]bus.DispatchJob, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT id, actor, thread, message, state, tries, error FROM dispatch_jobs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.DispatchJob
	for rows.Next() {
		var j bus.DispatchJob
		if err := rows.Scan(&j.ID, &j.Actor, &j.Thread, &j.Message, &j.State, &j.Tries, &j.Error); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) DispatchOpen(ctx context.Context, scope bus.DispatchScope) (int, error) {
	return s.countDispatch(ctx, scope, "queued", "running")
}

func (s *Store) DispatchQueued(ctx context.Context, scope bus.DispatchScope) (int, error) {
	return s.countDispatch(ctx, scope, "queued")
}

func (s *Store) countDispatch(ctx context.Context, scope bus.DispatchScope, states ...string) (int, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT actor, state FROM dispatch_jobs WHERE state IN ('queued', 'running')`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var actor, state string
		if err := rows.Scan(&actor, &state); err != nil {
			return 0, err
		}
		if slices.Contains(states, state) && scope.Claims(actor) {
			n++
		}
	}
	return n, rows.Err()
}

func (s *Store) DispatchSession(ctx context.Context, actor string, thread int64) (bus.DispatchSession, error) {
	d := bus.DispatchSession{Actor: actor, Thread: thread}
	err := s.q().QueryRowContext(ctx, `SELECT harness, session, last_message, state FROM dispatch_sessions WHERE actor = ? AND thread = ?`, actor, thread).
		Scan(&d.Harness, &d.Session, &d.LastMessage, &d.State)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	return d, err
}

func (s *Store) SetDispatchSession(ctx context.Context, d bus.DispatchSession) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO dispatch_sessions(actor, thread, harness, session, last_message, state, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(actor, thread) DO UPDATE SET harness = excluded.harness, session = excluded.session, last_message = excluded.last_message,
	state = excluded.state, updated_at = excluded.updated_at`,
		d.Actor, d.Thread, d.Harness, d.Session, d.LastMessage, d.State, s.stamp())
	return err
}
