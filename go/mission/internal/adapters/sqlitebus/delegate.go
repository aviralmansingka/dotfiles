package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"mission.local/prototype/internal/ports/bus"
)

var _ bus.Delegator = (*Store)(nil)

const delegationColumns = `id, sender, recipient, source, delivery, receipt, mission, channel, state, created_at`

func scanDelegation(scan func(...any) error) (bus.Delegation, error) {
	var d bus.Delegation
	var at string
	err := scan(&d.ID, &d.Sender, &d.Recipient, &d.Source, &d.Delivery, &d.Receipt, &d.Mission, &d.Channel, &d.State, &at)
	d.CreatedAt = parseTime(at)
	return d, err
}

func loadDelegation(ctx context.Context, q rowQueryer, where string, args ...any) (bus.Delegation, error) {
	row := q.QueryRowContext(ctx, `SELECT `+delegationColumns+` FROM delegations WHERE `+where, args...)
	d, err := scanDelegation(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return bus.Delegation{}, fmt.Errorf("%w: delegation", bus.ErrNotFound)
	}
	return d, err
}

func delegationResult(ctx context.Context, q *sql.Tx, d bus.Delegation, duplicate bool) (bus.DelegationResult, error) {
	res := bus.DelegationResult{Delegation: d, Duplicate: duplicate}
	var err error
	if d.Delivery != 0 {
		res.Delivery, err = loadMessage(ctx, q, d.Delivery)
		if err != nil {
			return res, err
		}
	}
	if d.Receipt != 0 {
		res.Receipt, err = loadMessage(ctx, q, d.Receipt)
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

func (s *Store) Delegate(ctx context.Context, in bus.DelegateInput) (bus.DelegationResult, error) {
	var out bus.DelegationResult
	err := s.tx(ctx, func(tx *sql.Tx) error {
		source, err := loadMessage(ctx, tx, in.Source)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: message %d", bus.ErrNotFound, in.Source)
		}
		if err != nil {
			return err
		}
		if err := bus.CheckDelegationSource(source, in.Sender); err != nil {
			return err
		}
		if err := bus.CheckDelegationRecipient(in.Sender, in.Recipient); err != nil {
			return err
		}
		if err := bus.ValidChannel(in.Channel); err != nil {
			return err
		}
		if existing, err := loadDelegation(ctx, tx, `source = ?`, in.Source); err == nil {
			out, err = delegationResult(ctx, tx, existing, true)
			return err
		} else if !errors.Is(err, bus.ErrNotFound) {
			return err
		}
		at := s.stamp()
		n, err := affected(tx.ExecContext(ctx, `INSERT INTO delegations(sender, recipient, source, delivery, receipt, mission, channel, state, created_at)
VALUES (?, ?, ?, 0, 0, ?, ?, ?, ?) ON CONFLICT(source) DO NOTHING`, in.Sender, in.Recipient, in.Source, in.Mission, in.Channel, bus.DelegationPosted, at))
		if err != nil {
			return err
		}
		if n == 0 {
			existing, err := loadDelegation(ctx, tx, `source = ?`, in.Source)
			if err != nil {
				return err
			}
			out, err = delegationResult(ctx, tx, existing, true)
			return err
		}
		if err := s.touchActor(ctx, tx, in.Recipient, "", at); err != nil {
			return err
		}
		delivered, err := s.post(ctx, tx, bus.PostInput{
			Channel:        in.Channel,
			Author:         in.Sender,
			Text:           bus.DelegationText(source, in.Note),
			Labels:         map[string]string{"kind": "delegation", "mission.source": strconv.FormatInt(in.Source, 10), "mission.handle": in.Mission},
			Mentions:       []string{in.Recipient},
			Reserved:       true,
			IdempotencyKey: "delegation/" + strconv.FormatInt(in.Source, 10) + "/delivery",
		}, nil)
		if err != nil {
			return err
		}
		receipt, err := s.post(ctx, tx, bus.PostInput{
			Channel: source.Channel,
			Author:  in.Sender,
			Text:    bus.DelegationReceipt(in.Source, in.Recipient, delivered.Message.ID),
			Labels: map[string]string{
				"kind":                "delegation",
				"delegation.source":   strconv.FormatInt(in.Source, 10),
				"delegation.target":   in.Recipient,
				"delegation.delivery": strconv.FormatInt(delivered.Message.ID, 10),
			},
			Reserved:       true,
			IdempotencyKey: "delegation/" + strconv.FormatInt(in.Source, 10) + "/receipt",
		}, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delegations SET delivery = ?, receipt = ? WHERE source = ?`, delivered.Message.ID, receipt.Message.ID, in.Source); err != nil {
			return err
		}
		d, err := loadDelegation(ctx, tx, `source = ?`, in.Source)
		if err != nil {
			return err
		}
		out, err = delegationResult(ctx, tx, d, false)
		return err
	})
	return out, err
}

func (s *Store) DelegationOf(ctx context.Context, source int64) (bus.Delegation, error) {
	return loadDelegation(ctx, s.db, `source = ?`, source)
}

func (s *Store) DelegationByDelivery(ctx context.Context, delivery int64) (bus.Delegation, error) {
	return loadDelegation(ctx, s.db, `delivery = ?`, delivery)
}

func (s *Store) Delegations(ctx context.Context) ([]bus.Delegation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+delegationColumns+` FROM delegations ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []bus.Delegation
	for rows.Next() {
		d, err := scanDelegation(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func delegationNoticeKey(source int64, kind string) string {
	return "delegation/" + strconv.FormatInt(source, 10) + "/" + kind
}

func (s *Store) acknowledgeDelegation(ctx context.Context, tx *sql.Tx, id, thread int64, in bus.PostInput) error {
	if in.Labels["dispatch"] == "failed" {
		return nil
	}
	d, err := loadDelegation(ctx, tx, `delivery = ? AND recipient = ?`, thread, in.Author)
	if errors.Is(err, bus.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if d.State == bus.DelegationAcknowledged {
		return nil
	}
	n, err := affected(tx.ExecContext(ctx, `UPDATE delegations SET state = ? WHERE source = ? AND state <> ?`, bus.DelegationAcknowledged, d.Source, bus.DelegationAcknowledged))
	if err != nil || n == 0 {
		return err
	}
	chat, err := delegationChat(ctx, tx, d)
	if err != nil {
		return err
	}
	_, err = s.post(ctx, tx, bus.PostInput{
		Channel: chat,
		Author:  d.Sender,
		Text:    bus.DelegationAck(d.Source, d.Recipient, d.Delivery, id),
		Labels: map[string]string{
			"kind":                "delegation-ack",
			"delegation.source":   strconv.FormatInt(d.Source, 10),
			"delegation.target":   d.Recipient,
			"delegation.delivery": strconv.FormatInt(d.Delivery, 10),
			"delegation.reply":    strconv.FormatInt(id, 10),
		},
		Reserved:       true,
		IdempotencyKey: delegationNoticeKey(d.Source, "ack"),
	}, nil)
	return err
}

func (s *Store) BlockDelegation(ctx context.Context, source int64, host, reason string) (bus.Message, bool, error) {
	var out bus.Message
	var duplicate bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		d, err := loadDelegation(ctx, tx, `source = ?`, source)
		if err != nil {
			return err
		}
		if d.State == bus.DelegationAcknowledged {
			out, err = loadMessage(ctx, tx, d.Receipt)
			duplicate = true
			return err
		}
		key := delegationNoticeKey(d.Source, "blocked")
		if d.State == bus.DelegationBlocked {
			var id int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM messages WHERE author = ? AND idempotency_key = ?`, d.Sender, key).Scan(&id)
			if err == nil {
				out, err = loadMessage(ctx, tx, id)
				duplicate = true
				return err
			}
			if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE delegations SET state = ? WHERE source = ?`, bus.DelegationBlocked, d.Source); err != nil {
			return err
		}
		reason = strings.Join(strings.Fields(reason), " ")
		host = strings.TrimSpace(host)
		if host == "" {
			host = "unknown"
		}
		chat, err := delegationChat(ctx, tx, d)
		if err != nil {
			return err
		}
		posted, err := s.post(ctx, tx, bus.PostInput{
			Channel: chat,
			Author:  d.Sender,
			Text:    bus.DelegationBlockedText(d.Source, d.Recipient, host, reason),
			Labels: map[string]string{
				"kind":                "delegation-blocked",
				"delegation.source":   strconv.FormatInt(d.Source, 10),
				"delegation.target":   d.Recipient,
				"delegation.delivery": strconv.FormatInt(d.Delivery, 10),
				"delegation.host":     host,
				"delegation.blocker":  reason,
			},
			Reserved:       true,
			IdempotencyKey: key,
		}, nil)
		if err != nil {
			return err
		}
		out, duplicate = posted.Message, posted.Duplicate
		return nil
	})
	return out, duplicate, err
}

func delegationChat(ctx context.Context, tx *sql.Tx, d bus.Delegation) (string, error) {
	source, err := loadMessage(ctx, tx, d.Source)
	return source.Channel, err
}
