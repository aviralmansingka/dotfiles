package holotable_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"mission.local/prototype/internal/adapters/board"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	ui "mission.local/prototype/internal/ui/holotable"
)

type seed struct {
	slug, status, step, actor, harness, machine string
	age, beat                                   time.Duration
}

func seededBoard(t *testing.T, rows ...seed) (*ui.Model, *board.Source, *time.Time) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	stamp := func(age time.Duration) string { return now.Add(-age).Format(time.RFC3339Nano) }
	v, err := vaultfs.Open(t.TempDir())
	check(err)
	_, err = v.AddRepo("repo", t.TempDir(), "")
	check(err)
	bus, err := sqlitebus.Open(t.Context(), filepath.Join(t.TempDir(), "bus.db"))
	check(err)
	t.Cleanup(func() { bus.Close() })
	for _, row := range rows {
		m := mission.Mission{Repo: "repo", Slug: row.slug, ID: row.slug, Created: stamp(48 * time.Hour), Steps: []mission.Step{{ID: "S01", Title: "Check " + row.slug, Labels: mission.Labels{"model": "alpha", "update_every": "1m"}}}}
		if row.slug == "available" {
			m.Steps = append(m.Steps, mission.Step{ID: "S02", Title: "Later"})
		}
		if row.slug == "review" {
			m.Checkpoints = []mission.Checkpoint{{ID: "C01", After: "S01", Question: "Accept?"}}
		}
		r, err := v.Create(m)
		check(err)
		_, err = v.Update(r.Handle, "seed", func(r *mission.Record) error {
			s := &r.State
			s.Status, s.Current = row.status, "S01"
			if row.slug == "review" {
				s.Pending = "C01"
			} else if row.status == "waiting" {
				s.Question = "Decide?"
			}
			if row.actor == "" {
				return nil
			}
			a := mission.Attempt{ID: row.slug, Step: "S01", Agent: row.actor, Harness: row.harness, Machine: row.machine, Status: row.step, Started: stamp(row.age), Progress: []mission.Progress{{At: stamp(row.age), Summary: "Checked reports\nmore"}}}
			if row.step == "running" {
				s.Active = a.ID
			} else {
				a.Ended = stamp(row.age)
			}
			s.Steps["S01"] = mission.StepState{Status: row.step, Attempt: a.ID, ThreadID: 17}
			s.Attempts = []mission.Attempt{a}
			return nil
		})
		check(err)
		if row.step == "running" {
			check(bus.Beat(t.Context(), row.slug, now.Add(-row.beat)))
		}
	}
	clock := func() time.Time { return now }
	src := &board.Source{Tracker: v, Vault: v, Bus: bus, Now: clock}
	return ui.OpenTestBoard(t, bus, src, clock), src, &now
}

func TestBoardGroups(t *testing.T) {
	m, src, _ := seededBoard(t,
		seed{"review", "waiting", "passed", "trooper-review-1", "pi", "mac", 26 * time.Hour, 0},
		seed{slug: "decision", status: "waiting"},
		seed{"broken", "failed", "failed", "trooper-broken-1", "pi", "mac", time.Hour, 0},
		seed{"stale", "running", "running", "trooper-stale-1", "pi", "mac", time.Minute, 3 * time.Minute},
		seed{slug: "paused", status: "stopped"},
		seed{"active", "running", "running", "trooper-active-1", "pi", "mac", time.Minute, 0},
		seed{"again", "retrying", "failed", "trooper-again-1", "pi", "mac", time.Hour, 0},
		seed{slug: "available", status: "ready"},
		seed{"recent", "succeeded", "passed", "trooper-recent-1", "pi", "mac", 23 * time.Hour, 0},
		seed{"old", "succeeded", "passed", "trooper-old-1", "pi", "mac", 25 * time.Hour, 0},
		seed{slug: "hidden", status: "draft"})
	want := "decision/S01 review/S01 broken/S01 stale/S01 paused/S01 active/S01 again/S01 available/S01 recent/S01 available/S02"
	if got := strings.Join(ui.BoardIDs(m), " "); got != want {
		t.Fatalf("%s, want %s", got, want)
	}
	frame := ansi.Strip(m.Render())
	for _, header := range []string{"blocked (2)", "failed (1)", "stuck (1)", "stopped (1)", "running (1)", "retrying (1)", "ready (1)", "just finished (1)", "queued (1)"} {
		_, after, ok := strings.Cut(frame, header)
		if !ok {
			t.Fatalf("missing %q:\n%s", header, frame)
		}
		frame = after
	}
	for _, text := range []string{"repo/active", "S01 Check active", "trooper-active-1", "trooper", "pi", "alpha", "1m", "Checked reports"} {
		if !strings.Contains(ansi.Strip(m.Render()), text) {
			t.Errorf("missing %q", text)
		}
	}
	step, events, err := src.Get(t.Context(), "repo/active/S01")
	if err != nil || step.Thread != 17 || len(events) == 0 || events[len(events)-1].Note != "Checked reports\nmore" {
		t.Fatalf("Get: %+v %+v %v", step, events, err)
	}
}

func TestBoardStuck(t *testing.T) {
	m, _, now := seededBoard(t,
		seed{"stale", "running", "running", "trooper-stale-1", "pi", "mac", time.Minute, 119 * time.Second},
		seed{"quiet", "running", "running", "trooper-quiet-1", "pi", "mac", 179 * time.Second, 0},
		seed{"judge", "running", "running", "judge-checks-1", "pi", "mac", 179 * time.Second, 0})
	if !strings.Contains(ansi.Strip(m.Render()), "running (3)") {
		t.Fatal(ansi.Strip(m.Render()))
	}
	*now = now.Add(time.Second)
	m.BoardTick()
	f := ansi.Strip(m.Render())
	if !strings.Contains(f, "stuck (2)") || !strings.Contains(f, "running (1)") || !slices.Equal(ui.BoardIDs(m), []string{"quiet/S01", "stale/S01", "judge/S01"}) {
		t.Fatal(f)
	}
}

func TestBoardFinishedCutoff(t *testing.T) {
	age := 24*time.Hour - time.Second
	m, _, now := seededBoard(t,
		seed{"recent", "succeeded", "passed", "trooper-recent-1", "pi", "mac", age, 0},
		seed{"broken", "failed", "failed", "trooper-broken-1", "pi", "mac", age, 0},
		seed{"ended", "canceled", "canceled", "trooper-ended-1", "pi", "mac", age, 0})
	if got := strings.Join(ui.BoardIDs(m), " "); got != "broken/S01 ended/S01 recent/S01" {
		t.Errorf("recent: %s", got)
	}
	ui.PressBoard(m, "/", "group:just-finished", "enter")
	if len(ui.BoardIDs(m)) != 2 {
		t.Errorf("just finished: %v", ui.BoardIDs(m))
	}
	ui.PressBoard(m, "backspace")
	*now = now.Add(time.Second)
	m.BoardTick()
	if len(ui.BoardIDs(m)) != 0 {
		t.Errorf("expired: %v", ui.BoardIDs(m))
	}
}

func TestBoardRunningCounts(t *testing.T) {
	m, _, _ := seededBoard(t,
		seed{"one", "running", "running", "trooper-one-1", "pi", "mac", 0, 0},
		seed{"two", "running", "running", "trooper-two-1", "pi", "linux", 0, 0},
		seed{"three", "running", "running", "trooper-three-1", "claude", "mac", 0, 0})
	frame := ansi.Strip(m.Render())
	for _, text := range []string{"running (3)", "repo/one 1", "repo/three 1", "repo/two 1", "pi 2", "claude 1", "mac 2", "linux 1"} {
		if !strings.Contains(frame, text) {
			t.Errorf("missing %q:\n%s", text, frame)
		}
	}
}

func TestBoardFilters(t *testing.T) {
	m, _, _ := seededBoard(t,
		seed{"first", "running", "running", "trooper-first-1", "pi", "mac", 0, 0},
		seed{"second", "running", "running", "trooper-second-1", "claude", "mac", 0, 0},
		seed{"third", "running", "running", "judge-third-1", "pi", "linux", 0, 0},
		seed{"last", "stopped", "stopped", "trooper-last-1", "pi", "mac", 0, 0})
	for i, token := range []string{"role:trooper", "harness:pi", "group:running"} {
		ui.PressBoard(m, "/", token, "enter")
		if len(ui.BoardIDs(m)) != 3-i {
			t.Fatalf("%s: %v", token, ui.BoardIDs(m))
		}
	}
	ui.PressBoard(m, "backspace")
	if !slices.Equal(ui.BoardIDs(m), []string{"last/S01", "first/S01"}) {
		t.Fatal(ui.BoardIDs(m))
	}
}
