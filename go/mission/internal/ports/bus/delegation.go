package bus

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type Delegation struct {
	ID        int64     `json:"id"`
	Sender    string    `json:"sender"`
	Recipient string    `json:"recipient"`
	Source    int64     `json:"source"`
	Delivery  int64     `json:"delivery"`
	Receipt   int64     `json:"receipt,omitempty"`
	Mission   string    `json:"mission,omitempty"`
	Channel   string    `json:"channel,omitempty"`
	State     string    `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

type DelegateInput struct {
	Sender    string `json:"sender"`
	Recipient string `json:"recipient"`
	Source    int64  `json:"source"`
	Channel   string `json:"channel"`
	Mission   string `json:"mission,omitempty"`
	Note      string `json:"note,omitempty"`
}

type DelegationResult struct {
	Delegation Delegation `json:"delegation"`
	Delivery   Message    `json:"delivery"`
	Receipt    Message    `json:"receipt"`
	Duplicate  bool       `json:"duplicate"`
}

type Delegator interface {
	Delegate(ctx context.Context, in ...DelegateInput) ([]DelegationResult, error)
	DelegationByDelivery(ctx context.Context, delivery int64) (Delegation, error)
	Delegations(ctx context.Context) ([]Delegation, error)
}

type DelegationBlocker interface {
	BlockDelegation(ctx context.Context, delivery int64, host, reason string) (Message, bool, error)
}

const (
	DelegationPosted       = "posted"
	DelegationAcknowledged = "acknowledged"
	DelegationBlocked      = "blocked"
)

func CheckDelegationSource(m Message, sender string) error {
	if m.ID == 0 || m.DeletedAt != nil {
		return fmt.Errorf("%w: the delegation source is missing or deleted", ErrForbidden)
	}
	commander, ok := ConversationWith(m.Channel, m.Re, m.Author)
	if !ok {
		return fmt.Errorf("%w: message #%d is not a person's request in the %s channel", ErrForbidden, m.ID, CommanderChannel)
	}
	if sender != commander {
		return fmt.Errorf("%w: only %s may delegate message #%d", ErrForbidden, commander, m.ID)
	}
	return nil
}

func CheckDelegationRecipient(sender, recipient string) error {
	if err := ValidActor(sender); err != nil {
		return err
	}
	if err := ValidActor(recipient); err != nil {
		return err
	}
	user, _, ok := strings.Cut(sender, "/")
	if !ok || !IsCommander(sender) {
		return fmt.Errorf("%w: sender %s is not a commander", ErrForbidden, sender)
	}
	owner, profile, ok := strings.Cut(recipient, "/")
	if !ok || owner != user {
		return fmt.Errorf("%w: recipient %s is not %s's clone", ErrForbidden, recipient, user)
	}
	role, err := mission.RoleOf(profile)
	if err != nil || (role != mission.RoleCaptain && role != mission.RoleTrooper && role != mission.RoleScout && role != mission.RoleJudge) {
		return fmt.Errorf("%w: recipient %s is not a clone", ErrForbidden, recipient)
	}
	return nil
}

func DelegationProfile(actor string) string {
	if _, profile, ok := strings.Cut(actor, "/"); ok {
		return profile
	}
	return actor
}

func DelegationText(source Message, note string) string {
	text := fmt.Sprintf("Request from the general, message #%d:\n%s", source.ID, strings.TrimSpace(source.Text))
	if note = strings.TrimSpace(note); note != "" {
		text += "\n\n" + note
	}
	return text
}

func DelegationReceipt(source Message, sent []Delegation) PostInput {
	var names, targets, deliveries []string
	for _, d := range sent {
		delivery := strconv.FormatInt(d.Delivery, 10)
		names = append(names, fmt.Sprintf("@%s: message #%s", DelegationProfile(d.Recipient), delivery))
		targets = append(targets, d.Recipient)
		deliveries = append(deliveries, delivery)
	}
	return PostInput{
		Channel: source.Channel,
		Author:  sent[0].Sender,
		Text:    fmt.Sprintf("Delegated request #%d to %s. Posted; no acknowledgment yet.", source.ID, strings.Join(names, ", ")),
		Labels: map[string]string{
			"kind":                "delegation",
			"delegation.source":   strconv.FormatInt(source.ID, 10),
			"delegation.target":   strings.Join(targets, ","),
			"delegation.delivery": strings.Join(deliveries, ","),
		},
		Reserved:       true,
		IdempotencyKey: "delegation/" + strconv.FormatInt(source.ID, 10) + "/" + deliveries[0] + "/receipt",
	}
}

func OneRequest(ins []DelegateInput) ([]DelegateInput, error) {
	if len(ins) == 0 {
		return nil, fmt.Errorf("%w: a delegation needs a recipient", ErrInvalid)
	}
	for _, in := range ins {
		if in.Source != ins[0].Source || in.Sender != ins[0].Sender {
			return nil, fmt.Errorf("%w: one delegation passes on one message from one sender", ErrInvalid)
		}
	}
	same := func(a, b DelegateInput) int {
		return cmp.Or(cmp.Compare(a.Recipient, b.Recipient), cmp.Compare(a.Channel, b.Channel))
	}
	ins = slices.SortedStableFunc(slices.Values(ins), same)
	return slices.CompactFunc(ins, func(a, b DelegateInput) bool { return same(a, b) == 0 }), nil
}

func DelegationAck(source int64, recipient string, delivery, reply int64) string {
	return fmt.Sprintf("Delegation request #%d to @%s: message #%d. Acknowledged by reply #%d.", source, DelegationProfile(recipient), delivery, reply)
}

func DelegationBlockedText(source int64, recipient, host, reason string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		host = "unknown"
	}
	reason = strings.Join(strings.Fields(reason), " ")
	return fmt.Sprintf("Could not deliver request #%d to @%s on host %s: %s.", source, DelegationProfile(recipient), host, reason)
}

func DelegationNotFound(err error) bool { return errors.Is(err, ErrNotFound) }
