package usage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type Turn struct {
	Key          string    `json:"key"`
	Actor        string    `json:"actor"`
	Harness      string    `json:"harness"`
	Model        string    `json:"model,omitempty"`
	Session      string    `json:"session"`
	Seq          int       `json:"seq"`
	Machine      string    `json:"machine,omitempty"`
	Thread       int64     `json:"thread,omitempty"`
	Mission      string    `json:"mission,omitempty"`
	Step         string    `json:"step,omitempty"`
	Attempt      string    `json:"attempt,omitempty"`
	Prompt       string    `json:"prompt,omitempty"`
	Started      time.Time `json:"started"`
	Ended        time.Time `json:"ended"`
	Open         bool      `json:"open,omitempty"`
	Input        int64     `json:"input"`
	Output       int64     `json:"output"`
	CacheRead    int64     `json:"cache_read"`
	CacheWrite   int64     `json:"cache_write"`
	NoCacheWrite bool      `json:"no_cache_write,omitempty"`
	HarnessCost  float64   `json:"harness_cost,omitempty"`
}

type Filter struct {
	Since   time.Time `json:"since,omitzero"`
	Until   time.Time `json:"until,omitzero"`
	Actor   string    `json:"actor,omitempty"`
	Mission string    `json:"mission,omitempty"`
	Limit   int       `json:"limit,omitempty"`
}

type Store interface {
	RecordUsage(ctx context.Context, turns []Turn) error
	Usage(ctx context.Context, f Filter) ([]Turn, error)
}

const MaxRecord = 500

func Key(harness, session string, seq int) string {
	return fmt.Sprintf("%s/%s/%d", harness, session, seq)
}

func (t Turn) Duration() time.Duration { return t.Ended.Sub(t.Started) }

func (t Turn) Tokens() int64 { return t.Input + t.Output + t.CacheRead + t.CacheWrite }

func Check(turns []Turn) error {
	if len(turns) > MaxRecord {
		return fmt.Errorf("%w: %d turns; record at most %d at once", bus.ErrInvalid, len(turns), MaxRecord)
	}
	for _, t := range turns {
		switch {
		case t.Key == "" || t.Harness == "" || t.Session == "":
			return fmt.Errorf("%w: a usage turn needs a key, a harness and a session", bus.ErrInvalid)
		case t.Key != Key(t.Harness, t.Session, t.Seq):
			return fmt.Errorf("%w: usage key %q does not match %s", bus.ErrInvalid, t.Key, Key(t.Harness, t.Session, t.Seq))
		case t.Started.IsZero() || t.Ended.Before(t.Started):
			return fmt.Errorf("%w: usage turn %s ends before it starts", bus.ErrInvalid, t.Key)
		case t.Input < 0 || t.Output < 0 || t.CacheRead < 0 || t.CacheWrite < 0 || t.HarnessCost < 0:
			return fmt.Errorf("%w: usage turn %s has a negative count", bus.ErrInvalid, t.Key)
		}
		if err := bus.ValidActor(t.Actor); err != nil {
			return err
		}
	}
	return nil
}

func (f Filter) Match(t Turn) bool {
	return (f.Since.IsZero() || !t.Ended.Before(f.Since)) &&
		(f.Until.IsZero() || t.Started.Before(f.Until)) &&
		(f.Actor == "" || f.Actor == t.Actor) &&
		(f.Mission == "" || f.Mission == t.Mission)
}

func Sort(turns []Turn) {
	slices.SortStableFunc(turns, func(a, b Turn) int {
		if c := a.Started.Compare(b.Started); c != 0 {
			return c
		}
		if a.Key < b.Key {
			return -1
		}
		if a.Key > b.Key {
			return 1
		}
		return 0
	})
}

func Apply(f Filter, turns []Turn) []Turn {
	out := []Turn{}
	for _, t := range turns {
		if f.Match(t) {
			out = append(out, t)
		}
	}
	Sort(out)
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[len(out)-f.Limit:]
	}
	return out
}
