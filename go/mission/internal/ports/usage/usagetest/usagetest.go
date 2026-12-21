package usagetest

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/usage"
)

type Factory func(t *testing.T) (usage.Store, func(*testing.T) usage.Store)

var base = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

func Turn(actor, harness, session string, seq int, startMin, minutes int) usage.Turn {
	start := base.Add(time.Duration(startMin) * time.Minute)
	return usage.Turn{
		Key: usage.Key(harness, session, seq), Actor: actor, Harness: harness, Model: "model-a", Session: session, Seq: seq,
		Machine: "lab", Mission: "dotfiles/clones", Step: "S01", Attempt: "A1", Prompt: "do the thing",
		Started: start, Ended: start.Add(time.Duration(minutes) * time.Minute),
		Input: 1000, Output: 200, CacheRead: 9000, CacheWrite: 300,
	}
}

func Run(t *testing.T, open Factory) {
	ctx := context.Background()

	t.Run("a recorded turn reads back whole, from another connection too", func(t *testing.T) {
		s, reopen := open(t)
		want := Turn("ana/captain", "claude", "s1", 0, 0, 5)
		want.Thread, want.NoCacheWrite, want.HarnessCost, want.Open = 42, true, 0.25, true
		if err := s.RecordUsage(ctx, []usage.Turn{want}); err != nil {
			t.Fatal(err)
		}
		for _, store := range []usage.Store{s, reopen(t)} {
			got, err := store.Usage(ctx, usage.Filter{})
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		}
	})

	t.Run("recording a key again replaces the turn: a running turn grows", func(t *testing.T) {
		s, _ := open(t)
		first := Turn("ana/captain", "pi", "s2", 3, 0, 2)
		first.Open = true
		later := first
		later.Open, later.Ended, later.Output = false, first.Ended.Add(4*time.Minute), 900
		for _, tr := range []usage.Turn{first, later} {
			if err := s.RecordUsage(ctx, []usage.Turn{tr}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := s.Usage(ctx, usage.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || !reflect.DeepEqual(got[0], later) {
			t.Fatalf("got %+v, want only %+v", got, later)
		}
	})

	t.Run("filters by time window, actor and mission, oldest first, limit keeps the newest", func(t *testing.T) {
		s, _ := open(t)
		a := Turn("ana/captain", "claude", "s3", 0, 0, 10)
		b := Turn("ana/trooper-1", "pi", "s4", 0, 30, 10)
		c := Turn("ana/captain", "claude", "s3", 1, 60, 10)
		c.Mission = "dotfiles/other"
		if err := s.RecordUsage(ctx, []usage.Turn{c, a, b}); err != nil {
			t.Fatal(err)
		}
		check := func(f usage.Filter, want ...usage.Turn) {
			t.Helper()
			got, err := s.Usage(ctx, f)
			if err != nil {
				t.Fatal(err)
			}
			if len(want) == 0 {
				want = []usage.Turn{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("filter %+v: got %d turns %+v, want %+v", f, len(got), keys(got), keys(want))
			}
		}
		check(usage.Filter{}, a, b, c)
		check(usage.Filter{Since: base.Add(35 * time.Minute)}, b, c)
		check(usage.Filter{Until: base.Add(30 * time.Minute)}, a)
		check(usage.Filter{Actor: "ana/captain"}, a, c)
		check(usage.Filter{Mission: "dotfiles/other"}, c)
		check(usage.Filter{Limit: 2}, b, c)
		check(usage.Filter{Actor: "bob"})
	})

	t.Run("an invalid turn refuses the whole batch", func(t *testing.T) {
		s, _ := open(t)
		good := Turn("ana/captain", "claude", "s5", 0, 0, 1)
		bad := Turn("ana/captain", "claude", "s5", 1, 0, 1)
		bad.Ended = bad.Started.Add(-time.Minute)
		err := s.RecordUsage(ctx, []usage.Turn{good, bad})
		if !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("want ErrInvalid, got %v", err)
		}
		got, err := s.Usage(ctx, usage.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 0 {
			t.Fatalf("nothing is recorded from a refused batch: %+v", got)
		}
	})
}

func keys(ts []usage.Turn) []string {
	out := []string{}
	for _, t := range ts {
		out = append(out, t.Key)
	}
	return out
}
