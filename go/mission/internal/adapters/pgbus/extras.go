package pgbus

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

func (s *Store) Typing(ctx context.Context, actor, channel string, thread int64) error {
	if err := bus.ValidTyping(actor, channel, thread); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
		now := s.stamp()
		if _, err := tx.ExecContext(ctx, `DELETE FROM typing WHERE until <= ?`, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO typing(actor, channel, thread, until) VALUES (?, ?, ?, ?)
ON CONFLICT(actor, channel, thread) DO UPDATE SET until = excluded.until`, actor, channel, thread, now.Add(bus.TypingTTL)); err != nil {
			return err
		}
		return recordChange(ctx, tx, 0, "typing", actor, now)
	})
}

func (s *Store) Typers(ctx context.Context) ([]bus.Typer, error) {
	rows, err := s.q().QueryContext(ctx, `SELECT actor, channel, thread, until FROM typing WHERE until > ? ORDER BY channel, thread, actor`, s.stamp())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Typer
	for rows.Next() {
		var t bus.Typer
		if err := rows.Scan(&t.Actor, &t.Channel, &t.Thread, &t.Until); err != nil {
			return nil, err
		}
		t.Until = t.Until.UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

func stopTyping(ctx context.Context, tx q, actor, channel string, thread int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM typing WHERE actor = ? AND channel = ? AND thread = ?`, actor, channel, thread)
	return err
}

func (s *Store) Beat(ctx context.Context, run string, at time.Time) error {
	_, err := s.q().ExecContext(ctx, `INSERT INTO heartbeats(run, beat_at) VALUES (?, ?)
ON CONFLICT(run) DO UPDATE SET beat_at = excluded.beat_at`, run, at.UTC())
	return err
}

func (s *Store) LastBeat(ctx context.Context, run string) (time.Time, bool, error) {
	var v time.Time
	err := s.q().QueryRowContext(ctx, `SELECT beat_at FROM heartbeats WHERE run = ?`, run).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return v.UTC(), err == nil, err
}

func (s *Store) LinkSlack(ctx context.Context, l bus.SlackLink) error {
	if err := bus.ValidSlackLink(l); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
		if _, err := loadMessage(ctx, tx, l.Message); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO slack_links(message, channel, ts, origin) VALUES (?, ?, ?, ?)
ON CONFLICT DO NOTHING`, l.Message, l.Channel, l.TS, l.Origin); err != nil {
			return err
		}
		stored, err := scanSlackLink(tx.QueryRowContext(ctx, `SELECT message, channel, ts, origin FROM slack_links WHERE message = ? OR (channel = ? AND ts = ?)`,
			l.Message, l.Channel, l.TS))
		if err != nil {
			return err
		}
		if stored != l {
			return fmt.Errorf("%w: slack link %+v conflicts with %+v", bus.ErrInvalid, l, stored)
		}
		return nil
	})
}

func (s *Store) SlackLinkByTS(ctx context.Context, channel, ts string) (bus.SlackLink, error) {
	return scanSlackLink(s.q().QueryRowContext(ctx, `SELECT message, channel, ts, origin FROM slack_links WHERE channel = ? AND ts = ?`, channel, ts))
}

func (s *Store) SlackLinkByMessage(ctx context.Context, id int64) (bus.SlackLink, error) {
	return scanSlackLink(s.q().QueryRowContext(ctx, `SELECT message, channel, ts, origin FROM slack_links WHERE message = ?`, id))
}

func scanSlackLink(row *sql.Row) (bus.SlackLink, error) {
	var l bus.SlackLink
	err := row.Scan(&l.Message, &l.Channel, &l.TS, &l.Origin)
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("%w: slack link", bus.ErrNotFound)
	}
	return l, err
}

func (s *Store) SlackCursor(ctx context.Context) (int64, error) {
	var seq int64
	err := s.q().QueryRowContext(ctx, `SELECT seq FROM slack_cursor WHERE id = 1`).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%w: slack cursor", bus.ErrNotFound)
	}
	return seq, err
}

func (s *Store) SetSlackCursor(ctx context.Context, seq int64) error {
	if seq < 0 {
		return fmt.Errorf("%w: slack cursor %d", bus.ErrInvalid, seq)
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO slack_cursor(id, seq) VALUES (1, ?)
ON CONFLICT(id) DO UPDATE SET seq = excluded.seq WHERE excluded.seq > slack_cursor.seq`, seq)
	return err
}

func (s *Store) PutLink(ctx context.Context, l bus.Link) error {
	if err := bus.ValidLink(l); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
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
	return scanLink(s.q().QueryRowContext(ctx, `SELECT system, key, message, origin FROM sync_links WHERE system = ? AND key = ?`, system, key))
}

func (s *Store) LinkByMessage(ctx context.Context, system string, message int64) (bus.Link, error) {
	return scanLink(s.q().QueryRowContext(ctx, `SELECT system, key, message, origin FROM sync_links WHERE system = ? AND message = ?`, system, message))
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
	err := s.q().QueryRowContext(ctx, `SELECT value FROM sync_cursors WHERE system = ? AND name = ?`, system, name).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: %s cursor %s", bus.ErrNotFound, system, name)
	}
	return v, err
}

func (s *Store) SetSyncCursor(ctx context.Context, system, name, value string) error {
	if system == "" || name == "" {
		return fmt.Errorf("%w: cursor %q/%q", bus.ErrInvalid, system, name)
	}
	_, err := s.q().ExecContext(ctx, `INSERT INTO sync_cursors(system, name, value) VALUES (?, ?, ?)
ON CONFLICT(system, name) DO UPDATE SET value = excluded.value`, system, name, value)
	return err
}

func (s *Store) CachedUnfurl(ctx context.Context, url string) (bus.Unfurl, error) {
	var card string
	err := s.q().QueryRowContext(ctx, `SELECT card FROM unfurls WHERE url = ?`, url).Scan(&card)
	if errors.Is(err, sql.ErrNoRows) {
		return bus.Unfurl{}, fmt.Errorf("%w: unfurl %s", bus.ErrNotFound, url)
	}
	if err != nil {
		return bus.Unfurl{}, err
	}
	var u bus.Unfurl
	return u, json.Unmarshal([]byte(card), &u)
}

func (s *Store) SaveUnfurl(ctx context.Context, u bus.Unfurl) error {
	if u.URL == "" || u.Kind == "" {
		return fmt.Errorf("%w: unfurl %+v", bus.ErrInvalid, u)
	}
	if u.FetchedAt.IsZero() {
		u.FetchedAt = s.now()
	}
	card, err := json.Marshal(u)
	if err != nil {
		return err
	}
	_, err = s.q().ExecContext(ctx, `INSERT INTO unfurls(url, card, fetched_at) VALUES (?, ?, ?)
ON CONFLICT(url) DO UPDATE SET card = excluded.card, fetched_at = excluded.fetched_at`, u.URL, string(card), u.FetchedAt.UTC())
	return err
}

func (s *Store) HideUnfurls(ctx context.Context, actor string, id int64) error {
	if err := bus.ValidActor(actor); err != nil {
		return err
	}
	return s.tx(ctx, func(tx q) error {
		if _, err := loadMessage(ctx, tx, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO unfurl_hidden(message, actor, hidden_at) VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, id, actor, s.stamp())
		return err
	})
}

func (s *Store) HiddenUnfurls(ctx context.Context, ids []int64) (map[int64]bool, error) {
	out := map[int64]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.q().QueryContext(ctx, `SELECT message FROM unfurl_hidden WHERE message IN `+placeholders(len(ids)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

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
	err = s.tx(ctx, func(tx q) error {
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
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO schedules(author, channel, re, text, labels, next_at, every_s, until_at, times_left, created_at, weekdays)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, in.Author, channel, nullID(in.Re), in.Text, string(labels), in.At.UTC(),
			nullID(int64(in.Every/time.Second)), nullTime(in.Until), nullID(int64(in.Times)), at, in.Weekdays).Scan(&id); err != nil {
			return err
		}
		out, err = loadSchedule(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) Schedules(ctx context.Context, f bus.ScheduleFilter) ([]bus.Schedule, error) {
	query := `SELECT ` + scheduleColumns + ` FROM schedules WHERE (?::text = '' OR author = ?::text)`
	if !f.IncludeDone {
		query += ` AND next_at IS NOT NULL`
	}
	return scanSchedules(s.q().QueryContext(ctx, query+` ORDER BY id`, f.Author, f.Author))
}

func (s *Store) CancelSchedule(ctx context.Context, actor string, id int64) (bus.Schedule, error) {
	if err := bus.ValidActor(actor); err != nil {
		return bus.Schedule{}, err
	}
	var out bus.Schedule
	err := s.tx(ctx, func(tx q) error {
		sch, err := loadSchedule(ctx, tx, id)
		if err != nil {
			return err
		}
		if sch.Author != actor {
			return fmt.Errorf("%w: schedule s%d belongs to %s", bus.ErrNotFound, id, sch.Author)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE schedules SET next_at = NULL, canceled_at = ? WHERE id = ? AND canceled_at IS NULL`, s.stamp(), id); err != nil {
			return err
		}
		out, err = loadSchedule(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) SendDue(ctx context.Context, now time.Time) (int, error) {
	due, err := scanSchedules(s.q().QueryContext(ctx, `SELECT `+scheduleColumns+` FROM schedules
WHERE next_at IS NOT NULL AND next_at <= ? ORDER BY next_at, id`, now.UTC()))
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, d := range due {
		err := s.tx(ctx, func(tx q) error {
			sch, err := loadSchedule(ctx, tx, d.ID)
			if err != nil || sch.N != d.N || sch.NextAt == nil || sch.NextAt.After(now) {
				return err
			}
			in := sch.PostInput()
			known, err := actors(ctx, tx, s.stamp())
			if err != nil {
				return err
			}
			if in.Mentions, err = bus.ResolveMentions(in.Channel, sch.Author, sch.Text, known); err != nil {
				return err
			}
			res, err := s.post(ctx, tx, in, nil)
			if err != nil {
				return fmt.Errorf("schedule s%d: %w", sch.ID, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO inbox(actor, message, reason) VALUES (?, ?, 'mention') ON CONFLICT DO NOTHING`,
				sch.Author, res.Message.ID); err != nil {
				return err
			}
			next := sch.Advance(now)
			var timesLeft any
			if sch.TimesLeft != 0 {
				timesLeft = next.TimesLeft
			}
			var nextAt any
			if next.NextAt != nil {
				nextAt = next.NextAt.UTC()
			}
			if _, err := tx.ExecContext(ctx, `UPDATE schedules SET n = ?, next_at = ?::timestamptz, times_left = ?::integer WHERE id = ?`,
				next.N, nextAt, timesLeft, sch.ID); err != nil {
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

func loadSchedule(ctx context.Context, tx q, id int64) (bus.Schedule, error) {
	out, err := scanSchedules(tx.QueryContext(ctx, `SELECT `+scheduleColumns+` FROM schedules WHERE id = ?`, id))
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
		var labels string
		var next, until, canceled sql.NullTime
		if err := rows.Scan(&sch.ID, &sch.Author, &sch.Channel, &sch.Re, &sch.Text, &labels, &next, &sch.EverySecs,
			&until, &sch.TimesLeft, &sch.N, &canceled, &sch.CreatedAt, &sch.Weekdays); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(labels), &sch.Labels); err != nil {
			return nil, fmt.Errorf("schedule s%d labels: %w", sch.ID, err)
		}
		if len(sch.Labels) == 0 {
			sch.Labels = nil
		}
		sch.NextAt, sch.Until, sch.CanceledAt = optionalTime(next), optionalTime(until), optionalTime(canceled)
		sch.CreatedAt = sch.CreatedAt.UTC()
		out = append(out, sch)
	}
	return out, rows.Err()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}
