package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.Memory = (*Store)(nil)

const noteColumns = `id, owner, project, kind, text, source, author, replaces, created_at, ended_at, ended_by, ended_source`

func scanNote(scan func(...any) error) (bus.Note, error) {
	var n bus.Note
	var at string
	var ended sql.NullString
	err := scan(&n.ID, &n.Owner, &n.Project, &n.Kind, &n.Text, &n.Source, &n.Author, &n.Replaces, &at, &ended, &n.EndedBy, &n.EndedSource)
	n.CreatedAt, n.EndedAt = parseTime(at), optionalTime(ended)
	return n, err
}

func loadNote(ctx context.Context, tx *sql.Tx, id int64) (bus.Note, error) {
	n, err := scanNote(tx.QueryRowContext(ctx, `SELECT `+noteColumns+` FROM memory_notes WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return bus.Note{}, fmt.Errorf("%w: note %d", bus.ErrNotFound, id)
	}
	return n, err
}

func listNotes(ctx context.Context, tx queryer, f bus.NoteFilter) ([]bus.Note, error) {
	where := `owner = ?`
	if !f.Ended {
		where += ` AND ended_at IS NULL`
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+noteColumns+` FROM memory_notes WHERE `+where+` ORDER BY id`, f.Owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []bus.Note{}
	for rows.Next() {
		n, err := scanNote(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func noteOwner(ctx context.Context, tx *sql.Tx, actor string, source int64) (string, error) {
	owner, err := bus.NoteOwner(actor, source)
	if err != nil || source == 0 {
		return owner, err
	}
	m, err := loadMessage(ctx, tx, source)
	if err != nil {
		return "", err
	}
	return owner, bus.CheckNoteSource(m, actor)
}

func endNote(ctx context.Context, tx *sql.Tx, id int64, actor string, source int64, at string) error {
	_, err := tx.ExecContext(ctx, `UPDATE memory_notes SET ended_at = ?, ended_by = ?, ended_source = ? WHERE id = ?`, at, actor, source, id)
	return err
}

func (s *Store) Remember(ctx context.Context, in bus.NoteInput) (bus.Note, error) {
	var out bus.Note
	in, err := in.Clean()
	if err != nil {
		return out, err
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		owner, err := noteOwner(ctx, tx, in.Actor, in.Source)
		if err != nil {
			return err
		}
		current, err := listNotes(ctx, tx, bus.NoteFilter{Owner: owner})
		if err != nil {
			return err
		}
		for _, n := range current {
			if in.Same(n) && (in.Replaces == 0 || in.Replaces == n.ID || in.Replaces == n.Replaces) {
				out = n
				return nil
			}
		}
		at := s.stamp()
		if in.Replaces != 0 {
			old, err := loadNote(ctx, tx, in.Replaces)
			if err != nil {
				return err
			}
			if err := old.Replaceable(owner, in); err != nil {
				return err
			}
			if err := endNote(ctx, tx, old.ID, in.Actor, in.Source, at); err != nil {
				return err
			}
		}
		var id int64
		if err := tx.QueryRowContext(ctx, `INSERT INTO memory_notes(owner, project, kind, text, source, author, replaces, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, owner, in.Project, in.Kind, in.Text, in.Source, in.Actor, in.Replaces, at).Scan(&id); err != nil {
			return err
		}
		out, err = loadNote(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Store) Forget(ctx context.Context, in bus.ForgetInput) (bus.Note, error) {
	var out bus.Note
	err := s.tx(ctx, func(tx *sql.Tx) error {
		owner, err := noteOwner(ctx, tx, in.Actor, in.Source)
		if err != nil {
			return err
		}
		n, err := loadNote(ctx, tx, in.ID)
		if err != nil {
			return err
		}
		if err := n.Endable(owner, strings.TrimSpace(in.Project)); err != nil {
			return err
		}
		if err := endNote(ctx, tx, n.ID, in.Actor, in.Source, s.stamp()); err != nil {
			return err
		}
		out, err = loadNote(ctx, tx, n.ID)
		return err
	})
	return out, err
}

func (s *Store) Notes(ctx context.Context, f bus.NoteFilter) ([]bus.Note, error) {
	return listNotes(ctx, s.db, f)
}
