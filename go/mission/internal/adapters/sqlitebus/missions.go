package sqlitebus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

var (
	_ missions.Missions = (*Store)(nil)
	_ missions.Outbox   = (*Store)(nil)
	_ missions.Repos    = (*Store)(nil)
)

const missionColumns = `handle, mission_id, repo, spec, body, definition_hash, state, status, revision, ticket, updated_at`

type scanner interface{ Scan(...any) error }

func scanMission(row scanner) (missions.Doc, error) {
	var d missions.Doc
	var ticket sql.NullString
	var at string
	if err := row.Scan(&d.Handle, &d.MissionID, &d.Repo, &d.Spec, &d.Body, &d.Definition, &d.State, &d.Status, &d.Revision, &ticket, &at); err != nil {
		return d, err
	}
	d.UpdatedAt = parseTime(at)
	if ticket.Valid {
		d.Ticket = &mission.Ticket{}
		if err := json.Unmarshal([]byte(ticket.String), d.Ticket); err != nil {
			return d, err
		}
	}
	return d, nil
}

func ticketJSON(t *mission.Ticket) (any, error) {
	if t == nil {
		return nil, nil
	}
	b, err := json.Marshal(t)
	return string(b), err
}

func (s *Store) CreateMission(ctx context.Context, d missions.Doc, out []missions.Outbound) error {
	if err := missions.CheckDoc(d); err != nil {
		return err
	}
	ticket, err := ticketJSON(d.Ticket)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var taken string
		err := tx.QueryRowContext(ctx, `SELECT handle FROM missions WHERE handle = ? OR mission_id = ?`, d.Handle, d.MissionID).Scan(&taken)
		if err == nil {
			return fmt.Errorf("%w: mission %s or id %s already exists as %s", bus.ErrConflict, d.Handle, d.MissionID, taken)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		at := s.stamp()
		if _, err := tx.ExecContext(ctx, `INSERT INTO missions(`+missionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			d.Handle, d.MissionID, d.Repo, d.Spec, d.Body, d.Definition, d.State, d.Status, d.Revision, ticket, at); err != nil {
			return err
		}
		if err := journal(ctx, tx, d.Handle, d.Revision, 0, "create", missions.Saved, at); err != nil {
			return err
		}
		return enqueue(ctx, tx, d.Handle, out, at)
	})
}

func journal(ctx context.Context, tx *sql.Tx, handle string, revision, base int, writer, result, at string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO mission_journal(handle, revision, base, writer, result, at) VALUES (?, ?, ?, ?, ?, ?)`,
		handle, revision, base, writer, result, at)
	return err
}

func enqueue(ctx context.Context, tx *sql.Tx, handle string, out []missions.Outbound, at string) error {
	for _, o := range out {
		event, err := json.Marshal(o.Event)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO mission_outbox(handle, id, event, base_spec, next_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (handle, id) DO NOTHING`, handle, o.Event.ID, string(event), o.BaseSpec, at); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) Mission(ctx context.Context, handle string) (missions.Doc, error) {
	d, err := scanMission(s.db.QueryRowContext(ctx, `SELECT `+missionColumns+` FROM missions WHERE handle = ?`, handle))
	if errors.Is(err, sql.ErrNoRows) {
		return d, fmt.Errorf("%w: mission %s", bus.ErrNotFound, handle)
	}
	return d, err
}

func (s *Store) Missions(ctx context.Context, f missions.Filter) ([]missions.Doc, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+missionColumns+` FROM missions WHERE (? = '' OR repo = ?) ORDER BY handle`, f.Repo, f.Repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []missions.Doc{}
	for rows.Next() {
		d, err := scanMission(rows)
		if err != nil {
			return nil, err
		}
		if f.Match(d) {
			out = append(out, d)
		}
	}
	return out, rows.Err()
}

func (s *Store) SaveMission(ctx context.Context, d missions.Doc, base int, writer string, out []missions.Outbound) (missions.Doc, error) {
	var saved missions.Doc
	var conflict error
	err := s.tx(ctx, func(tx *sql.Tx) error {
		stored, err := scanMission(tx.QueryRowContext(ctx, `SELECT `+missionColumns+` FROM missions WHERE handle = ?`, d.Handle))
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: mission %s", bus.ErrNotFound, d.Handle)
		}
		if err != nil {
			return err
		}
		if err := missions.CheckSave(stored, d, base); err != nil {
			return err
		}
		at := s.stamp()
		if stored.Revision != base {
			saved, conflict = stored, missions.Conflict(d.Handle, stored.Revision, base)
			return journal(ctx, tx, d.Handle, d.Revision, base, writer, missions.Refused, at)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE missions SET spec = ?, body = ?, definition_hash = ?, state = ?, status = ?, revision = ?, updated_at = ?
WHERE handle = ? AND revision = ?`, d.Spec, d.Body, d.Definition, d.State, d.Status, d.Revision, at, d.Handle, base); err != nil {
			return err
		}
		if err := journal(ctx, tx, d.Handle, d.Revision, base, writer, missions.Saved, at); err != nil {
			return err
		}
		if err := enqueue(ctx, tx, d.Handle, out, at); err != nil {
			return err
		}
		saved, err = scanMission(tx.QueryRowContext(ctx, `SELECT `+missionColumns+` FROM missions WHERE handle = ?`, d.Handle))
		return err
	})
	if err != nil {
		return d, err
	}
	return saved, conflict
}

func (s *Store) MissionJournal(ctx context.Context, handle string) ([]missions.JournalEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT revision, base, writer, result, at FROM mission_journal WHERE handle = ? ORDER BY id`, handle)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []missions.JournalEntry
	for rows.Next() {
		var e missions.JournalEntry
		var at string
		if err := rows.Scan(&e.Revision, &e.Base, &e.Writer, &e.Result, &at); err != nil {
			return nil, err
		}
		e.At = parseTime(at)
		out = append(out, e)
	}
	return out, rows.Err()
}

const outboxColumns = `handle, seq, event, base_spec, tries, next_at, error`

func scanOutbound(row scanner) (missions.Outbound, error) {
	var o missions.Outbound
	var event, next string
	if err := row.Scan(&o.Handle, &o.Seq, &event, &o.BaseSpec, &o.Tries, &next, &o.Error); err != nil {
		return o, err
	}
	o.NextAt = parseTime(next)
	return o, json.Unmarshal([]byte(event), &o.Event)
}

func (s *Store) ClaimOutbox(ctx context.Context, limit int, lease time.Duration) ([]missions.Outbound, error) {
	var out []missions.Outbound
	err := s.tx(ctx, func(tx *sql.Tx) error {
		now := s.stamp()
		rows, err := tx.QueryContext(ctx, `SELECT `+outboxColumns+` FROM mission_outbox o
WHERE seq = (SELECT MIN(seq) FROM mission_outbox h WHERE h.handle = o.handle)
	AND next_at <= ? AND (lease_until IS NULL OR lease_until <= ?)
ORDER BY seq LIMIT ?`, now, now, limit)
		if err != nil {
			return err
		}
		for rows.Next() {
			o, err := scanOutbound(rows)
			if err != nil {
				rows.Close()
				return err
			}
			o.Tries++
			out = append(out, o)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		until := stamp(s.now().Add(lease))
		for _, o := range out {
			if _, err := tx.ExecContext(ctx, `UPDATE mission_outbox SET tries = ?, lease_until = ? WHERE seq = ?`, o.Tries, until, o.Seq); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func (s *Store) AckOutbox(ctx context.Context, handle, id string, ticket *mission.Ticket) error {
	t, err := ticketJSON(ticket)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mission_outbox WHERE handle = ? AND id = ?`, handle, id); err != nil {
			return err
		}
		if ticket == nil {
			return nil
		}
		_, err := tx.ExecContext(ctx, `UPDATE missions SET ticket = ? WHERE handle = ?`, t, handle)
		return err
	})
}

func (s *Store) RetryOutbox(ctx context.Context, handle, id string, at time.Time, cause string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE mission_outbox SET next_at = ?, error = ?, lease_until = NULL WHERE handle = ? AND id = ?`,
		stamp(at), cause, handle, id)
	return err
}

func (s *Store) Outbox(ctx context.Context, handle string) ([]missions.Outbound, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+outboxColumns+` FROM mission_outbox WHERE (? = '' OR handle = ?) ORDER BY seq`, handle, handle)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []missions.Outbound{}
	for rows.Next() {
		o, err := scanOutbound(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) MissionRepo(ctx context.Context, slug string) (mission.Repo, error) {
	return loadRepo(ctx, s.db, slug)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func loadRepo(ctx context.Context, q querier, slug string) (mission.Repo, error) {
	var r mission.Repo
	var settings string
	err := q.QueryRowContext(ctx, `SELECT slug, id, settings, remote FROM mission_repos WHERE slug = ?`, slug).Scan(&r.Slug, &r.ID, &settings, &r.Remote)
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("%w: repo %s is not registered", bus.ErrNotFound, slug)
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(settings), &r.TrackerSettings); err != nil {
		return r, err
	}
	rows, err := q.QueryContext(ctx, `SELECT machine, path FROM mission_checkouts WHERE repo = ?`, slug)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	r.Bindings = map[string]string{}
	for rows.Next() {
		var machine, path string
		if err := rows.Scan(&machine, &path); err != nil {
			return r, err
		}
		r.Bindings[machine] = path
	}
	return r, rows.Err()
}

func (s *Store) MissionRepos(ctx context.Context) ([]mission.Repo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT slug FROM mission_repos ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	var slugs []string
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			rows.Close()
			return nil, err
		}
		slugs = append(slugs, slug)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []mission.Repo{}
	for _, slug := range slugs {
		r, err := loadRepo(ctx, s.db, slug)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) PutMissionRepo(ctx context.Context, next mission.Repo) (mission.Repo, error) {
	var out mission.Repo
	err := s.tx(ctx, func(tx *sql.Tx) error {
		old, err := loadRepo(ctx, tx, next.Slug)
		if err != nil && !errors.Is(err, bus.ErrNotFound) {
			return err
		}
		if out, err = missions.MergeRepo(old, next); err != nil {
			return err
		}
		settings, err := json.Marshal(out.TrackerSettings)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO mission_repos(slug, id, settings, remote) VALUES (?, ?, ?, ?)
ON CONFLICT (slug) DO UPDATE SET settings = excluded.settings, remote = excluded.remote`, out.Slug, out.ID, string(settings), out.Remote); err != nil {
			return err
		}
		for machine, path := range next.Bindings {
			if _, err := tx.ExecContext(ctx, `INSERT INTO mission_checkouts(repo, machine, path) VALUES (?, ?, ?)
ON CONFLICT (repo, machine) DO UPDATE SET path = excluded.path`, out.Slug, machine, path); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
