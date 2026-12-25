package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/domain/mission"
)

type editableTracker interface {
	liveTracker
	Comment(t mission.Ticket, key, author, body string) error
}

func onEachEditable(t *testing.T, run func(t *testing.T, s *app, tr editableTracker)) {
	onEachTracker(t, func(t *testing.T, s *app, tr liveTracker, _ func(mission.Ticket, string) bool) {
		t.Setenv("MISSION_TRACKER_ACTORS", "aviralmansingka=general")
		run(t, s, tr.(editableTracker))
	})
}

func shownGoal(t *testing.T, s *app, tk mission.Ticket) string {
	t.Helper()
	repos, e := s.Store.Repos()
	must(t, e)
	specs, e := specsFor(repos[0])
	must(t, e)
	snap, e := specs.Fetch(t.Context(), tk, time.Time{})
	must(t, e)
	return snap.Spec.Mission.Goal
}

func bothChanged(t *testing.T, s *app, tr editableTracker) (string, mission.Ticket) {
	t.Helper()
	h := "dotfiles/tracked"
	general(t, s, "define", h, "--file", testBrief(t, trackedBrief))
	tk := *load(t, s, h).State.Ticket
	must(t, tr.Edit(tk, "", "", "## Goal\nFrom the ticket\n\n## Brief\nBrief\n"))
	general(t, s, "define", h, "--file", testBrief(t, strings.Replace(trackedBrief, "Test the tracker", "From the CLI", 1)))
	return h, *load(t, s, h).State.Ticket
}

func conflictNotes(tr editableTracker, tk mission.Ticket) []string {
	var out []string
	for _, n := range tr.Notes(tk, "") {
		if strings.Contains(strings.ToLower(n), "spec conflict") {
			out = append(out, n)
		}
	}
	return out
}

func TestAConflictKeepsBothVersions(t *testing.T) {
	onEachEditable(t, func(t *testing.T, s *app, tr editableTracker) {
		h, tk := bothChanged(t, s, tr)
		check := func() {
			t.Helper()
			r := load(t, s, h)
			c := r.State.Ticket.Conflict
			if c == nil || len(c.Changes) != 1 || c.Changes[0] != (mission.SpecChange{Part: "Goal", Mission: "From the CLI", Tracker: "From the ticket"}) {
				t.Fatalf("conflict %+v", c)
			}
			if r.Mission.Goal != "From the CLI" || shownGoal(t, s, tk) != "From the ticket" || len(r.State.Outbox) != 0 {
				t.Fatalf("mission %q, ticket %q, queue %v", r.Mission.Goal, shownGoal(t, s, tk), r.State.Outbox)
			}
			if n := conflictNotes(tr, tk); len(n) != 1 || !strings.Contains(n[0], "From the CLI") || !strings.Contains(n[0], "From the ticket") {
				t.Fatalf("notes %q", n)
			}
		}
		check()
		syncOnce(t, s)
		syncOnce(t, s)
		check()
	})
}

func TestAConflictIsSettledFromEitherSide(t *testing.T) {
	for _, by := range []string{"cli", "comment"} {
		for side, want := range map[string]string{"mission": "From the CLI", "tracker": "From the ticket"} {
			how := map[string]string{"mission": "the ticket now shows the mission's version", "tracker": "the mission now runs the tracker's version"}[side]
			t.Run(by+" keeps "+side, func(t *testing.T) {
				onEachEditable(t, func(t *testing.T, s *app, tr editableTracker) {
					h, tk := bothChanged(t, s, tr)
					if by == "cli" {
						_, e := generalCLI(t, s, "tracker", "keep", h, side)
						must(t, e)
					} else {
						c := tk
						c.Conflict.At = "2000-01-01T00:00:00Z"
						must(t, s.Store.Queue.AckOutbox(t.Context(), h, "", &c))
						must(t, tr.Comment(tk, "", "aviralmansingka", "/keep "+side))
					}
					for range 3 {
						syncOnce(t, s)
						r := load(t, s, h)
						if r.State.Ticket.Conflict != nil || r.Mission.Goal != want || shownGoal(t, s, tk) != want {
							t.Fatalf("mission %q, ticket %q, conflict %+v", r.Mission.Goal, shownGoal(t, s, tk), r.State.Ticket.Conflict)
						}
					}
					if n := conflictNotes(tr, tk); len(n) != 1 || !strings.Contains(n[0], "settled**: "+how) {
						t.Fatalf("notes %q", n)
					}
				})
			})
		}
	}
}

func TestAConflictClearsWhenOneSideGoesBack(t *testing.T) {
	onEachEditable(t, func(t *testing.T, s *app, tr editableTracker) {
		h, tk := bothChanged(t, s, tr)
		must(t, tr.Edit(tk, "", "", "## Goal\nTest the tracker\n\n## Brief\nBrief\n"))
		syncOnce(t, s)
		if r := load(t, s, h); r.State.Ticket.Conflict != nil || shownGoal(t, s, tk) != "From the CLI" {
			t.Fatalf("ticket %q, conflict %+v", shownGoal(t, s, tk), r.State.Ticket.Conflict)
		}
	})
}

func TestKeepRefusesAVersionNobodyHasSeen(t *testing.T) {
	onEachEditable(t, func(t *testing.T, s *app, tr editableTracker) {
		h, tk := bothChanged(t, s, tr)
		must(t, tr.Edit(tk, "", "", "## Goal\nEdited again\n\n## Brief\nBrief\n"))
		_, e := generalCLI(t, s, "tracker", "keep", h, "mission")
		var p *mission.DomainError
		if !errors.As(e, &p) || p.Code != "conflict_moved" || shownGoal(t, s, tk) != "Edited again" {
			t.Fatalf("keep = %v, ticket %q", e, shownGoal(t, s, tk))
		}
		syncOnce(t, s)
		if c := load(t, s, h).State.Ticket.Conflict; c == nil || c.Changes[0].Tracker != "Edited again" {
			t.Fatalf("conflict %+v", c)
		}
		_, e = generalCLI(t, s, "tracker", "keep", h, "mission")
		must(t, e)
	})
}

func TestAStepAddedDuringAConflictDoesNotStallTheQueue(t *testing.T) {
	onEachEditable(t, func(t *testing.T, s *app, tr editableTracker) {
		h, _ := bothChanged(t, s, tr)
		brief := strings.Replace(trackedBrief, "checkpoints:", "- title: Ship\ncheckpoints:", 1)
		general(t, s, "define", h, "--file", testBrief(t, brief))
		r := load(t, s, h)
		if len(r.State.Outbox) != 0 || r.State.Ticket.Conflict == nil || len(r.State.Ticket.Conflict.Changes) != 2 {
			t.Fatalf("queue %v, conflict %+v", r.State.Outbox, r.State.Ticket.Conflict)
		}
	})
}

func TestAReformattingTrackerIsNotAConflict(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	lin.Rewrite = func(text string) string { return strings.ReplaceAll(text, "- ", "* ") }
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
	must(t, e)
	for _, body := range []string{"- one\n- two\n", "- one\n- three\n", "- four\n"} {
		general(t, s, "define", "dotfiles/tracked", "--file", testBrief(t, strings.Replace(trackedBrief, "Brief\n", body, 1)))
		if c := load(t, s, "dotfiles/tracked").State.Ticket.Conflict; c != nil {
			t.Fatalf("conflict %+v", c)
		}
	}
}

func TestAReadOnlyTicketConflictStaysOnTheBus(t *testing.T) {
	onEachEditable(t, func(t *testing.T, s *app, tr editableTracker) {
		h := "dotfiles/tracked"
		general(t, s, "define", h, "--file", testBrief(t, trackedBrief))
		_, e := generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--read-only", "yes")
		must(t, e)
		tk := *load(t, s, h).State.Ticket
		must(t, tr.Edit(tk, "", "", "## Goal\nFrom the ticket\n\n## Brief\nBrief\n"))
		general(t, s, "define", h, "--file", testBrief(t, strings.Replace(trackedBrief, "Test the tracker", "From the CLI", 1)))
		syncOnce(t, s)
		if r := load(t, s, h); r.State.Ticket.Conflict == nil || r.Mission.Goal != "From the CLI" || len(conflictNotes(tr, tk)) != 0 {
			t.Fatalf("mission %q, ticket %+v, notes %q", r.Mission.Goal, r.State.Ticket, conflictNotes(tr, tk))
		}
		_, e = generalCLI(t, s, "tracker", "keep", h, "mission")
		must(t, e)
		syncOnce(t, s)
		if r := load(t, s, h); r.State.Ticket.Conflict != nil || r.Mission.Goal != "From the CLI" || shownGoal(t, s, tk) != "From the ticket" {
			t.Fatalf("mission %q, ticket %+v", r.Mission.Goal, r.State.Ticket)
		}
	})
}

func TestDoctorSaysHowFarATrackerIsBehind(t *testing.T) {
	s, gh := liveFixture(t)
	doctorEnv(t, os.Getenv("MISSION_BUS"))
	gh.FailNext("POST issues", 1)
	general(t, s, "define", "dotfiles/tracked", "--file", testBrief(t, trackedBrief))
	code, out := runDoctorCommand(t)
	if code != 1 || !strings.Contains(out, "FAIL  trackers    GitHub "+gh.Repo+" is behind by 1 write on 1 mission; next try ") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
	q, e := s.Store.Queue.Outbox(t.Context(), "dotfiles/tracked")
	must(t, e)
	must(t, s.Store.Queue.RetryOutbox(t.Context(), "dotfiles/tracked", q[0].Event.ID, time.Now().Add(-time.Hour), q[0].Error))
	syncOnce(t, s)
	if code, out = runDoctorCommand(t); code != 0 || !strings.Contains(out, "GitHub "+gh.Repo+" has every write") {
		t.Fatalf("doctor = %d:\n%s", code, out)
	}
}
