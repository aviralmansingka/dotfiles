package sqlitebus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

const scheduleColumns = `id, author, channel, COALESCE(re, 0), text, labels, next_at, COALESCE(every_s, 0), until_at,
	COALESCE(times_left, 0), n, canceled_at, created_at, weekdays`

func (s *Store) Schedule(ctx context.Context, in bus.ScheduleInput) (bus.Schedule, error) {
	if err := bus.ValidSchedule(in); err != nil {
		return bus.Schedule{}, err
	}
	labels, err := json.Marshal(in.Labels)
	if err != nil {
		return bus.Schedule{}, err
	}
	if in.Labels == nil {
		labels = []byte("{}")
	}
	var out bus.Schedule
	err = s.tx(ctx, func(tx *sql.Tx) error {
		channel := in.Channel
		if in.Re != 0 {
			var ch string
			var re sql.NullInt64
			err := tx.QueryRowContext(ctx, `SELECT channel, re FROM messages WHERE id = ?`, in.Re).Scan(&ch, &re)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: message %d", bus.ErrNotFound, in.Re)
			}
			if err != nil {
				return err
			}
			if re.Valid {
				return fmt.Errorf("%w: message %d is not a thread root", bus.ErrInvalid, in.Re)
			}
			if channel != "" && channel != ch {
				return fmt.Errorf("%w: thread %d is in channel %q, not %q", bus.ErrInvalid, in.Re, ch, channel)
			}
			channel = ch
		}
		at := s.stamp()
		if err := s.touchActor(ctx, tx, in.Author, "", at); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO schedules(author, channel, re, text, labels, next_at, every_s, until_at, times_left, created_at, weekdays)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, in.Author, channel, nullID(in.Re), in.Text, string(labels), stamp(in.At),
			nullID(int64(in.Every/time.Second)), nullTime(in.Until), nullID(int64(in.Times)), at, in.Weekdays)
		if err != nil {
			return err
		}
		id, err := r.LastInsertId()
		if err != nil {
			return err
		}
		out, err = loadSchedule(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) Schedules(ctx context.Context, f bus.ScheduleFilter) ([]bus.Schedule, error) {
	query := `SELECT ` + scheduleColumns + ` FROM schedules WHERE (? = '' OR author = ?)`
	if !f.IncludeDone {
		query += ` AND next_at IS NOT NULL`
	}
	return scanSchedules(s.db.QueryContext(ctx, query+` ORDER BY id`, f.Author, f.Author))
}

func (s *Store) CancelSchedule(ctx context.Context, actor string, id int64) (bus.Schedule, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Schedule{}, err
	}
	var out bus.Schedule
	err := s.tx(ctx, func(tx *sql.Tx) error {
		sch, err := loadSchedule(ctx, tx, id)
		if err != nil {
			return err
		}
		if sch.Author != actor {
			return fmt.Errorf("%w: schedule s%d belongs to %s", bus.ErrNotFound, id, sch.Author)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE schedules SET next_at = NULL, canceled_at = ?
WHERE id = ? AND canceled_at IS NULL`, s.stamp(), id); err != nil {
			return err
		}
		out, err = loadSchedule(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) SendDue(ctx context.Context, now time.Time) (int, error) {
	due, err := scanSchedules(s.db.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM schedules
WHERE next_at IS NOT NULL AND next_at <= ? ORDER BY next_at, id`, stamp(now)))
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, d := range due {
		err := s.tx(ctx, func(tx *sql.Tx) error {
			sch, err := loadSchedule(ctx, tx, d.ID)
			if err != nil || sch.N != d.N || sch.NextAt == nil || sch.NextAt.After(now) {
				return err
			}
			in := sch.PostInput()
			actors, err := actorsIn(ctx, tx)
			if err != nil {
				return err
			}
			if in.Mentions, err = bus.ResolveMentions(in.Channel, sch.Author, sch.Text, actors); err != nil {
				return err
			}
			res, err := s.post(ctx, tx, in, nil)
			if err != nil {
				return fmt.Errorf("schedule s%d: %w", sch.ID, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason) VALUES (?, ?, 'mention')
ON CONFLICT DO NOTHING`, sch.Author, res.Message.ID); err != nil {
				return err
			}
			next := sch.Advance(now)
			if _, err := tx.ExecContext(ctx, `UPDATE schedules SET n = ?, next_at = ?, times_left = ? WHERE id = ?`,
				next.N, nullTimePtr(next.NextAt), nullTimesLeft(sch, next), sch.ID); err != nil {
				return err
			}
			if !res.Duplicate {
				sent++
			}
			return nil
		})
		if err != nil {
			return sent, err
		}
	}
	return sent, nil
}

func nullTimesLeft(before, after bus.Schedule) any {
	if before.TimesLeft == 0 {
		return nil
	}
	return after.TimesLeft
}

func actorsIn(ctx context.Context, q queryer) ([]bus.Actor, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM actors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Actor
	for rows.Next() {
		var a bus.Actor
		if err := rows.Scan(&a.ID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func loadSchedule(ctx context.Context, q queryer, id int64) (bus.Schedule, error) {
	out, err := scanSchedules(q.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM schedules WHERE id = ?`, id))
	if err != nil {
		return bus.Schedule{}, err
	}
	if len(out) == 0 {
		return bus.Schedule{}, fmt.Errorf("%w: schedule s%s", bus.ErrNotFound, strconv.FormatInt(id, 10))
	}
	return out[0], nil
}

func scanSchedules(rows *sql.Rows, err error) ([]bus.Schedule, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Schedule
	for rows.Next() {
		var sch bus.Schedule
		var labels, created string
		var next, until, canceled sql.NullString
		if err := rows.Scan(&sch.ID, &sch.Author, &sch.Channel, &sch.Re, &sch.Text, &labels, &next, &sch.EverySecs,
			&until, &sch.TimesLeft, &sch.N, &canceled, &created, &sch.Weekdays); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(labels), &sch.Labels); err != nil {
			return nil, fmt.Errorf("schedule s%d labels: %w", sch.ID, err)
		}
		if len(sch.Labels) == 0 {
			sch.Labels = nil
		}
		sch.NextAt, sch.Until, sch.CanceledAt = timePtr(next), timePtr(until), timePtr(canceled)
		sch.CreatedAt = parseTime(created)
		out = append(out, sch)
	}
	return out, rows.Err()
}

func stamp(t time.Time) string { return t.UTC().Format(timeLayout) }

func timePtr(v sql.NullString) *time.Time {
	if !v.Valid {
		return nil
	}
	t := parseTime(v.String)
	return &t
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return stamp(t)
}

func nullTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return stamp(*t)
}
