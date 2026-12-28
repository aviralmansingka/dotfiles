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

func (s *Store) Delegate(ctx context.Context, ins ...bus.DelegateInput) ([]bus.DelegationResult, error) {
	ins, err := bus.OneRequest(ins)
	if err != nil {
		return nil, err
	}
	var out []bus.DelegationResult
	err = s.tx(ctx, func(tx *sql.Tx) error {
		out = nil
		source, err := loadMessage(ctx, tx, ins[0].Source)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: message %d", bus.ErrNotFound, ins[0].Source)
		}
		if err != nil {
			return err
		}
		if err := bus.CheckDelegationSource(source, ins[0].Sender); err != nil {
			return err
		}
		var sent []bus.Delegation
		for _, in := range ins {
			if err := bus.CheckDelegationRecipient(in.Sender, in.Recipient); err != nil {
				return err
			}
			if err := bus.ValidChannel(in.Channel); err != nil {
				return err
			}
			at := s.stamp()
			n, err := affected(tx.ExecContext(ctx, `INSERT INTO delegations(sender, recipient, source, delivery, receipt, mission, channel, state, created_at)
VALUES (?, ?, ?, 0, 0, ?, ?, ?, ?) ON CONFLICT(source, recipient, channel) DO NOTHING`, in.Sender, in.Recipient, in.Source, in.Mission, in.Channel, bus.DelegationPosted, at))
			if err != nil {
				return err
			}
			if n > 0 {
				if err := s.deliver(ctx, tx, source, in, at); err != nil {
					return err
				}
			}
			d, err := loadDelegation(ctx, tx, `source = ? AND recipient = ? AND channel = ?`, in.Source, in.Recipient, in.Channel)
			if err != nil {
				return err
			}
			if n > 0 {
				sent = append(sent, d)
			}
			out = append(out, bus.DelegationResult{Delegation: d, Duplicate: n == 0})
		}
		if len(sent) > 0 {
			receipt, err := s.post(ctx, tx, bus.DelegationReceipt(source, sent), nil)
			if err != nil {
				return err
			}
			for _, d := range sent {
				if _, err := tx.ExecContext(ctx, `UPDATE delegations SET receipt = ? WHERE id = ?`, receipt.Message.ID, d.ID); err != nil {
					return err
				}
			}
		}
		for i := range out {
			d, err := loadDelegation(ctx, tx, `id = ?`, out[i].Delegation.ID)
			if err != nil {
				return err
			}
			if out[i], err = delegationResult(ctx, tx, d, out[i].Duplicate); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func (s *Store) deliver(ctx context.Context, tx *sql.Tx, source bus.Message, in bus.DelegateInput, at string) error {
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
		IdempotencyKey: "delegation/" + strconv.FormatInt(in.Source, 10) + "/" + in.Channel + "/" + bus.DelegationProfile(in.Recipient),
	}, nil)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE delegations SET delivery = ? WHERE source = ? AND recipient = ? AND channel = ?`, delivered.Message.ID, in.Source, in.Recipient, in.Channel)
	return err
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

func delegationNoticeKey(d bus.Delegation, kind string) string {
	return "delegation/" + strconv.FormatInt(d.Source, 10) + "/" + strconv.FormatInt(d.Delivery, 10) + "/" + kind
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
	n, err := affected(tx.ExecContext(ctx, `UPDATE delegations SET state = ? WHERE id = ? AND state <> ?`, bus.DelegationAcknowledged, d.ID, bus.DelegationAcknowledged))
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
		IdempotencyKey: delegationNoticeKey(d, "ack"),
	}, nil)
	return err
}

func (s *Store) BlockDelegation(ctx context.Context, delivery int64, host, reason string) (bus.Message, bool, error) {
	var out bus.Message
	var duplicate bool
	err := s.tx(ctx, func(tx *sql.Tx) error {
		d, err := loadDelegation(ctx, tx, `delivery = ?`, delivery)
		if err != nil {
			return err
		}
		if d.State == bus.DelegationAcknowledged {
			out, err = loadMessage(ctx, tx, d.Receipt)
			duplicate = true
			return err
		}
		key := delegationNoticeKey(d, "blocked")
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
		if _, err := tx.ExecContext(ctx, `UPDATE delegations SET state = ? WHERE id = ?`, bus.DelegationBlocked, d.ID); err != nil {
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
