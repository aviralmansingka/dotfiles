package pgbus

import (
	"context"
	"database/sql"
	"errors"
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
SELECT i.actor, CASE WHEN m.re IS NULL AND (m.channel = 'commander' OR m.channel LIKE 'comms/%') AND i.actor LIKE '%/commander' THEN 0 ELSE COALESCE(m.re, m.id) END, m.id, ?::timestamptz, ?::timestamptz FROM inbox i JOIN messages m ON m.id = i.message
WHERE i.read_at IS NULL AND i.done_at IS NULL AND (i.snoozed_until IS NULL OR i.snoozed_until <= ?) AND i.message > ?
	AND strpos(i.actor, '/') > 0 AND (strpos(m.author, '/') = 0 OR EXISTS (SELECT 1 FROM delegations d WHERE d.delivery = m.id AND d.recipient = i.actor AND d.state = 'posted')) AND m.deleted_at IS NULL
	AND NOT (i.reason = 'thread' AND EXISTS (SELECT 1 FROM mentions t WHERE t.message = m.id))
	AND (EXISTS (SELECT 1 FROM follows f WHERE f.actor = i.actor AND (f.thread = COALESCE(m.re, m.id) OR m.re IS NULL AND f.channel = m.channel))
		OR m.re IS NULL AND (m.channel = 'commander' OR m.channel LIKE 'comms/%') AND i.actor = m.author || '/commander')
	AND NOT EXISTS (SELECT 1 FROM presence p WHERE p.actor = i.actor AND p.until > ?)
ORDER BY m.id
ON CONFLICT(actor, message) DO NOTHING`, now, now, now, floor, now))
		return err
	})
	return n, err
}

const dispatchReady = `((j.state = 'queued' AND j.not_before <= ?) OR (j.state = 'running' AND j.lease_until <= ?))
	AND NOT EXISTS (SELECT 1 FROM dispatch_jobs o WHERE o.actor = j.actor AND o.thread = j.thread AND o.id <> j.id
		AND (o.state = 'running' OR o.state = 'queued' AND o.id < j.id AND o.report = 0))`

func (s *Store) OpenDispatch(ctx context.Context) ([]bus.DispatchJob, error) {
	now := s.stamp()
	rows, err := s.q().QueryContext(ctx, `SELECT j.id, j.actor, j.thread, j.message, CASE WHEN r.id IS NULL THEN m.channel ELSE 'm/' || r.mission END, j.state, j.tries, j.note, j.report, `+dispatchReady+`
FROM dispatch_jobs j JOIN messages m ON m.id = j.message LEFT JOIN reports r ON r.id = j.report WHERE j.state IN ('queued', 'running') ORDER BY j.id`, now, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.DispatchJob
	for rows.Next() {
		var j bus.DispatchJob
		if err := rows.Scan(&j.ID, &j.Actor, &j.Thread, &j.Message, &j.Channel, &j.State, &j.Tries, &j.Note, &j.Report, &j.Ready); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) TakeDispatch(ctx context.Context, id int64, lease time.Duration) (bool, error) {
	now := s.stamp()
	var n int
	err := s.tx(ctx, func(tx q) error {
		var err error
		n, err = affected(tx.ExecContext(ctx, `UPDATE dispatch_jobs AS j SET state = 'running', tries = tries + 1, lease_until = ? WHERE j.id = ? AND `+dispatchReady, now.Add(lease), id, now, now))
		return err
	})
	return n == 1, err
}

func (s *Store) RenewDispatch(ctx context.Context, id int64, lease time.Duration) error {
	_, err := s.q().ExecContext(ctx, `UPDATE dispatch_jobs SET lease_until = ? WHERE id = ? AND state = 'running'`, s.stamp().Add(lease), id)
	return err
}

func (s *Store) EndDispatch(ctx context.Context, id int64, state, reason string) error {
	_, err := s.q().ExecContext(ctx, `UPDATE dispatch_jobs SET state = ?, note = ?, lease_until = NULL WHERE id = ?`, state, reason, id)
	return err
}

func (s *Store) RetryDispatch(ctx context.Context, id int64, at time.Time, reason string) error {
	_, err := s.q().ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'queued', not_before = ?, note = ?, lease_until = NULL WHERE id = ?`, at.UTC(), reason, id)
	return err
}

func (s *Store) DispatchJobs(ctx context.Context) ([]bus.DispatchJob, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT id, actor, thread, message, state, tries, note, report FROM dispatch_jobs ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.DispatchJob
	for rows.Next() {
		var j bus.DispatchJob
		if err := rows.Scan(&j.ID, &j.Actor, &j.Thread, &j.Message, &j.State, &j.Tries, &j.Note, &j.Report); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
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
