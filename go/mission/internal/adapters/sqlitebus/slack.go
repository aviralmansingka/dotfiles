package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"mission.local/prototype/internal/ports/bus"
)

func (s *Store) LinkSlack(ctx context.Context, l bus.SlackLink) error {
	if err := bus.ValidSlackLink(l); err != nil {
		return err
	}
	return s.tx(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM messages WHERE id = ?)`, l.Message).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("%w: message %d", bus.ErrNotFound, l.Message)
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
	return scanSlackLink(s.db.QueryRowContext(ctx, `SELECT message, channel, ts, origin FROM slack_links WHERE channel = ? AND ts = ?`, channel, ts))
}

func (s *Store) SlackLinkByMessage(ctx context.Context, id int64) (bus.SlackLink, error) {
	return scanSlackLink(s.db.QueryRowContext(ctx, `SELECT message, channel, ts, origin FROM slack_links WHERE message = ?`, id))
}

func scanSlackLink(row *sql.Row) (bus.SlackLink, error) {
	var l bus.SlackLink
	err := row.Scan(&l.Message, &l.Channel, &l.TS, &l.Origin)
	if errors.Is(err, sql.ErrNoRows) {
		return l, fmt.Errorf("%w: slack link", bus.ErrNotFound)
	}
	return l, err
}
