package sqlitebus

import (
	"context"
	"database/sql"
	"encoding/json"

	"mission.local/prototype/internal/ports/usage"
)

var _ usage.Store = (*Store)(nil)

func (s *Store) RecordUsage(ctx context.Context, turns []usage.Turn) error {
	if err := usage.Check(turns); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, t := range turns {
			doc, err := json.Marshal(t)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO usage_turns(key, actor, mission, started, ended, doc) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(key) DO UPDATE SET actor = excluded.actor, mission = excluded.mission, started = excluded.started, ended = excluded.ended, doc = excluded.doc`,
				t.Key, t.Actor, t.Mission, stamp(t.Started), stamp(t.Ended), string(doc)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Usage(ctx context.Context, f usage.Filter) ([]usage.Turn, error) {
	since, until := "", ""
	if !f.Since.IsZero() {
		since = stamp(f.Since)
	}
	if !f.Until.IsZero() {
		until = stamp(f.Until)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT doc FROM usage_turns
WHERE (? = '' OR actor = ?) AND (? = '' OR mission = ?) AND (? = '' OR ended >= ?) AND (? = '' OR started < ?)`,
		f.Actor, f.Actor, f.Mission, f.Mission, since, since, until, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var turns []usage.Turn
	for rows.Next() {
		var doc string
		if err := rows.Scan(&doc); err != nil {
			return nil, err
		}
		var t usage.Turn
		if err := json.Unmarshal([]byte(doc), &t); err != nil {
			return nil, err
		}
		turns = append(turns, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return usage.Apply(f, turns), nil
}
