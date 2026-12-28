package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.Reporter = (*Store)(nil)

func (s *Store) QueueReport(ctx context.Context, in bus.ReportInput) (bool, error) {
	queued := false
	err := s.tx(ctx, func(tx *sql.Tx) error {
		m, err := loadMessage(ctx, tx, in.Message)
		if err != nil {
			return err
		}
		if err := bus.CheckReport(in, m); err != nil {
			return err
		}
		var recent bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_floor WHERE id = 1 AND message < ? AND reports < ?)`, m.ID, m.ID).Scan(&recent); err != nil || !recent {
			return err
		}
		at := s.stamp()
		n, err := affected(tx.ExecContext(ctx, `INSERT INTO reports(commander, sender, message, event, project, mission, title, goal, pull_request, detail, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(message) DO NOTHING`, in.Commander, in.Sender, in.Message, in.Event, in.Project, in.Mission, in.Title, in.Goal, in.PullRequest, in.Detail, at))
		if err != nil || n == 0 {
			return err
		}
		if err := s.touchActor(ctx, tx, in.Commander, "", at); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO dispatch_jobs(actor, thread, message, report, not_before, created_at)
SELECT commander, 0, message, id, ?, created_at FROM reports WHERE message = ?`, stamp(s.now().Add(bus.ReportHold)), in.Message)
		queued = err == nil
		return err
	})
	return queued, err
}

func loadReport(ctx context.Context, tx *sql.Tx, commander string, id int64) (bus.Report, bool, error) {
	r := bus.Report{Commander: commander}
	var batch int64
	err := tx.QueryRowContext(ctx, `SELECT batch, project, state, posted FROM reports WHERE id = ? AND commander = ?`, id, commander).Scan(&batch, &r.Project, &r.State, &r.Posted)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, fmt.Errorf("%w: report %d", bus.ErrNotFound, id)
	}
	if err != nil {
		return r, false, err
	}
	r.ID = batch
	if batch == 0 {
		r.ID = id
		return r, false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, commander, sender, message, event, project, mission, title, goal, pull_request, detail FROM reports WHERE batch = ? ORDER BY id`, batch)
	if err != nil {
		return r, true, err
	}
	defer rows.Close()
	for rows.Next() {
		var e bus.ReportEvent
		if err := rows.Scan(&e.ID, &e.Commander, &e.Sender, &e.Message, &e.Event, &e.Project, &e.Mission, &e.Title, &e.Goal, &e.PullRequest, &e.Detail); err != nil {
			return r, true, err
		}
		r.Events = append(r.Events, e)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return r, true, err
	}
	for i := range r.Events {
		if r.Events[i].Post, err = loadMessage(ctx, tx, r.Events[i].Message); err != nil {
			return r, true, err
		}
	}
	return r, true, nil
}

func (s *Store) OpenReport(ctx context.Context, commander string, id int64) (bus.Report, error) {
	var out bus.Report
	err := s.tx(ctx, func(tx *sql.Tx) error {
		r, _, err := loadReport(ctx, tx, commander, id)
		if err != nil {
			return err
		}
		if r.State == bus.ReportWaiting {
			if _, err := tx.ExecContext(ctx, `UPDATE reports SET batch = ? WHERE commander = ? AND project = ? AND batch = 0`, r.ID, commander, r.Project); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'done', note = ? WHERE state = 'queued' AND report <> ? AND report IN (SELECT id FROM reports WHERE batch = ?)`,
				"joined report "+strconv.FormatInt(r.ID, 10), r.ID, r.ID); err != nil {
				return err
			}
		}
		out, _, err = loadReport(ctx, tx, commander, id)
		return err
	})
	return out, err
}

func (s *Store) HandReport(ctx context.Context, commander string, id int64, until time.Time) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		n, err := affected(tx.ExecContext(ctx, `UPDATE reports SET state = ? WHERE commander = ? AND batch = ? AND state = ?`, bus.ReportHanded, commander, id, bus.ReportWaiting))
		if err != nil || n == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'queued', not_before = ?, lease_until = NULL, note = 'the commander is writing the report' WHERE report = ?`, stamp(until), id)
		return err
	})
}

func (s *Store) FileReport(ctx context.Context, commander string, id int64, text string) (bus.PostResult, error) {
	var out bus.PostResult
	err := s.tx(ctx, func(tx *sql.Tx) error {
		r, open, err := loadReport(ctx, tx, commander, id)
		if err != nil {
			return err
		}
		if !open {
			return fmt.Errorf("%w: report %d is still collecting events", bus.ErrInvalid, id)
		}
		if r.State == bus.ReportFiled {
			out.Duplicate = true
			out.Message, err = loadMessage(ctx, tx, r.Posted)
			return err
		}
		if out, err = s.post(ctx, tx, bus.ReportPost(r, text), nil); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE reports SET state = ?, posted = ? WHERE batch = ?`, bus.ReportFiled, out.Message.ID, r.ID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE dispatch_jobs SET state = 'done', lease_until = NULL, note = ? WHERE report = ?`, "reported as #"+strconv.FormatInt(out.Message.ID, 10), r.ID)
		return err
	})
	return out, err
}
