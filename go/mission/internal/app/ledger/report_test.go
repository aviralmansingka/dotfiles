package ledger

import (
	"context"
	"slices"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func reportJobs(t *testing.T, b bus.Store) []string {
	t.Helper()
	jobs, e := b.(bus.DispatchQueue).OpenDispatch(context.Background())
	must(t, e)
	var out []string
	for _, j := range jobs {
		r, e := b.(bus.Reporter).OpenReport(context.Background(), j.Actor, j.Report)
		must(t, e)
		i := slices.IndexFunc(r.Events, func(ev bus.ReportEvent) bool { return ev.Message == j.Message })
		out = append(out, r.Events[i].Event+" | "+r.Project+" | "+r.Events[i].Detail)
		if j.Actor != "projection-test/commander" {
			t.Fatalf("job for %s", j.Actor)
		}
	}
	return out
}

func TestLedgerHandsTheCommanderOnlyWhatTheGeneralMustKnow(t *testing.T) {
	run := func(id string, events ...mission.Event) func(r *mission.Record) {
		return func(r *mission.Record) {
			r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: id, Sequence: 1, Step: "S01", Status: "running", Agent: "trooper-test-mission-1", Events: events})
		}
	}
	to := func(status mission.MissionStatus) func(r *mission.Record) {
		return func(r *mission.Record) { r.State.Status, r.State.Sortie = status, 1 }
	}
	both := func(fns ...func(r *mission.Record)) func(r *mission.Record) {
		return func(r *mission.Record) {
			for _, fn := range fns {
				fn(r)
			}
		}
	}
	failed := mission.Event{ID: "e1", Type: "run-failed", Summary: "the tests time out"}
	for name, tc := range map[string]struct {
		from   mission.MissionStatus
		change func(r *mission.Record)
		want   []string
	}{
		"finished": {mission.StatusRunning, to(mission.StatusSucceeded), []string{"succeeded | Widgets | "}},
		"failed for good": {mission.StatusRunning, both(run("run-1", failed), to(mission.StatusFailed)),
			[]string{"failed | Widgets | S01: the tests time out"}},
		"checkpoint": {mission.StatusRunning, both(to(mission.StatusWaiting), func(r *mission.Record) {
			r.State.Pending = "C01"
			r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointPending}
		}), []string{"checkpoint-reached | Widgets | C01: Proceed?"}},
		"pull request": {mission.StatusSucceeded, func(r *mission.Record) {
			r.State.OpenedPullRequest(mission.PullRequest{URL: "https://github.com/acme/widgets/pull/7", Number: 7})
		}, []string{"pull-request | Widgets | "}},
		"no pull request": {mission.StatusSucceeded, func(r *mission.Record) { r.State.MissedPullRequest("b", "main", "HTTP 502") },
			[]string{"pull-request-failed | Widgets | HTTP 502\n\nRetry with `mission pr dotfiles/test-mission`."}},
		"claimed":              {mission.StatusRunning, run("run-1"), nil},
		"passed":               {mission.StatusRunning, run("run-1", mission.Event{ID: "e1", Type: "run-succeeded"}), nil},
		"failed, tries remain": {mission.StatusRunning, both(run("run-1", failed), to(mission.StatusRetrying)), nil},
		"started":              {mission.StatusReady, to(mission.StatusRunning), nil},
		"parked":               {mission.StatusRunning, to(mission.StatusParked), nil},
		"unparked":             {mission.StatusParked, to(mission.StatusRunning), nil},
		"stopped":              {mission.StatusRunning, to(mission.StatusStopped), nil},
		"resumed":              {mission.StatusStopped, to(mission.StatusRunning), nil},
		"canceled":             {mission.StatusRunning, to(mission.StatusCanceled), nil},
	} {
		t.Run(name, func(t *testing.T) {
			s, h, b := projectionFixture(t)
			s.Ledger.Projects = func() ([]mission.Project, error) {
				return []mission.Project{{Name: "Widgets", Repo: load(t, s, h).Mission.Repo}}, nil
			}
			_, e := s.Records.Update(h, "fixture", func(r *mission.Record) error {
				r.State.Status = tc.from
				return nil
			})
			must(t, e)
			_, e = b.(bus.DispatchQueue).DispatchFloor(context.Background())
			must(t, e)
			_, e = b.Post(context.Background(), bus.PostInput{Channel: "general", Author: "projection-test", Text: "first"})
			must(t, e)
			_, e = s.Update(h, func(r *mission.Record) error { tc.change(r); return nil })
			must(t, e)
			if got := reportJobs(t, b); !slices.Equal(got, tc.want) {
				t.Fatalf("queued %q, want %q", got, tc.want)
			}
		})
	}
}
