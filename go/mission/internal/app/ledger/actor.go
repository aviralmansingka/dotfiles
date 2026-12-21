package ledger

import (
	"errors"
	"os"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
)

func User() string {
	if u := strings.TrimSpace(os.Getenv("MISSION_USER")); u != "" {
		return u
	}
	return strings.TrimSpace(os.Getenv("USER"))
}

func Actor(profile string) (string, error) {
	user := User()
	actor := user
	if profile != "" {
		actor += "/" + profile
	}
	if strings.Contains(user, "/") || bus.ValidActor(actor) != nil {
		return "", mission.Problem("usage", "invalid actor %q; set MISSION_USER or USER, and use a single profile in --as", actor)
	}
	return actor, nil
}

func BusError(err error) error {
	var conflict *bus.IdempotencyConflict
	switch {
	case errors.As(err, &conflict):
		return mission.Problem("idempotency_conflict", "%s", err)
	case errors.Is(err, bus.ErrUnknownMention):
		return mission.Problem("unknown_mention", "%s", err)
	case errors.Is(err, bus.ErrNotFound):
		return mission.Problem("not_found", "%s", err)
	case errors.Is(err, bus.ErrForbidden):
		return mission.Problem("forbidden", "%s", err)
	case errors.Is(err, bus.ErrConflict):
		return mission.Problem("revision_conflict", "%s", err)
	case errors.Is(err, bus.ErrMoved):
		return mission.Problem("bus_moved", "%s", err)
	case errors.Is(err, bus.ErrInvalid):
		return mission.Problem("usage", "%s", err)
	case errors.Is(err, bus.ErrTooLarge):
		return mission.Problem("too_large", "%s", err)
	case errors.Is(err, bus.ErrReservedLabel):
		return mission.Problem("reserved_label", "%s", err)
	default:
		return err
	}
}

func DefaultActor(id git.Identity) string {
	if out, e := id.UserName(); e == nil {
		if v := strings.TrimSpace(out); v != "" {
			return v
		}
	}
	return User()
}

func TrimNote(note string) string {
	n := []rune(strings.TrimSpace(note))
	if len(n) > 2000 {
		n = append(n[:1999], '…')
	}
	return string(n)
}
