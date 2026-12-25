package missionstest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

type Stores struct {
	Missions missions.Missions
	Outbox   missions.Outbox
	Repos    missions.Repos
	Projects missions.Projects
}

type Factory func(t *testing.T) (Stores, func(*testing.T) Stores)

func HarnessSmoke() mission.Record {
	m := mission.Mission{
		ID: "mission-harness-smoke", Schema: 1, Repo: "sandbox", Slug: "harness-smoke",
		Title: "Smoke-test the trooper harnesses", Goal: "Smoke-test the trooper harnesses", Kind: "research",
		Created: "2026-12-20T09:00:00Z", Body: "# Smoke-test the trooper harnesses\n\n## Goal\nSmoke-test the trooper harnesses\n",
		Labels: mission.Labels{"attempts": "3"},
		Steps: []mission.Step{
			{ID: "S01", Title: "Probe each harness binary", Labels: mission.Labels{"harness": "codex"}, Checks: []string{"nonempty-artifact"}},
			{ID: "S02", Title: "Claim and heartbeat a step", Labels: mission.Labels{"harness": "codex"}, Checks: []string{"nonempty-artifact"}},
			{ID: "S03", Title: "Run a step end to end with Codex", Labels: mission.Labels{"harness": "codex"}, Checks: []string{"nonempty-artifact", "cmd:go test ./..."}, Instructions: "Drive one step through codex.", Acceptance: "The step passes its checks."},
			{ID: "S04", Title: "Report what broke", Labels: mission.Labels{"harness": "codex"}, Checks: []string{"nonempty-artifact"}},
		},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S02", Kind: "human", Question: "Do the claim and heartbeat look right?"}},
	}
	attempt := func(seq int, id, step string, status mission.AttemptStatus, summary string) mission.Attempt {
		a := mission.Attempt{ID: id, Sequence: seq, Sortie: 1, Step: step, Agent: "trooper-harness-smoke-" + id[len(id)-1:],
			Status: status, Harness: "codex", Model: "gpt-5-codex", Machine: "homelab", Started: "2026-12-20T09:02:00Z",
			Updated: "2026-12-20T09:20:00Z", Artifact: "artifacts/00" + id[len(id)-1:] + "/step.md", Events: []mission.Event{}}
		if summary != "" {
			a.Ended = "2026-12-20T09:20:00Z"
			a.ArtifactHash = mission.Digest([]byte(summary))
			a.Events = append(a.Events, mission.Event{ID: "event-" + id + "-end", Type: "run-succeeded", At: a.Ended, Summary: summary, Fingerprint: "fp-" + id})
			a.Progress = []mission.Progress{{ID: "p-" + id, At: a.Ended, Status: mission.ProgressReady, Summary: summary, Fingerprint: "pf-" + id,
				Evidence: []mission.Evidence{{Path: "artifacts/00" + id[len(id)-1:] + "/log.txt", Hash: mission.Digest([]byte(id))}}}}
		}
		return a
	}
	st := mission.StateFor(m, mission.Digest([]byte("spec")))
	st.Revision, st.Status, st.Sortie, st.Current, st.Active = 2, mission.StatusRunning, 1, "S03", "run-3"
	st.Sorties = []mission.Sortie{{Number: 1, Captain: "captain-harness-smoke", Started: "2026-12-20T09:01:00Z", How: "start", Branch: "mission/harness-smoke"}}
	st.Steps["S01"] = mission.StepState{Status: mission.StepPassed, Attempt: "run-1", Attempts: 1, ThreadID: 41}
	st.Steps["S02"] = mission.StepState{Status: mission.StepPassed, Attempt: "run-2", Attempts: 1}
	st.Steps["S03"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-3", Attempts: 1}
	st.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointAccepted, Attempt: "run-2", Actor: "aviral", Note: "beats look steady"}
	st.Attempts = []mission.Attempt{
		attempt(1, "run-1", "S01", mission.AttemptSucceeded, "claude, codex and pi answer --help"),
		attempt(2, "run-2", "S02", mission.AttemptSucceeded, "claim held 18m on 36 heartbeats"),
		attempt(3, "run-3", "S03", mission.AttemptRunning, ""),
	}
	st.Decisions = []mission.Decision{{Checkpoint: "C01", Decision: mission.RulingAccept, Attempt: "run-2", Actor: "aviral", Note: "beats look steady", At: "2026-12-20T09:45:00Z"}}
	st.Runtime = &mission.RuntimeBinding{Machine: "homelab", Cwd: "/srv/sandbox", Branch: "mission/harness-smoke"}
	return mission.Record{Handle: "sandbox/harness-smoke", DefinitionHash: mission.Digest([]byte("definition")), Mission: m, State: st}
}

func Run(t *testing.T, f Factory) {
	t.Run("RecordRoundTripsLosslessly", func(t *testing.T) {
		s, _ := f(t)
		want := HarnessSmoke()
		create(t, s, want, nil)
		got := load(t, s, want.Handle)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round trip changed the record:\n got %+v\nwant %+v", got.State, want.State)
		}
	})
	t.Run("OutboxAndTicketLeaveTheStateDocument", func(t *testing.T) {
		s, _ := f(t)
		r := HarnessSmoke()
		r.State.Outbox = []mission.PendingSync{{ID: "stale", Kind: "update"}}
		r.State.Ticket = &mission.Ticket{Tracker: "github", ID: "900", URL: "https://github.com/o/r/issues/900"}
		create(t, s, r, nil)
		got := load(t, s, r.Handle)
		if got.State.Outbox != nil || got.State.Ticket == nil || *got.State.Ticket != *r.State.Ticket {
			t.Fatalf("outbox %v ticket %v", got.State.Outbox, got.State.Ticket)
		}
	})
	t.Run("CreateRefusesTakenHandlesAndIDs", func(t *testing.T) {
		s, _ := f(t)
		r := HarnessSmoke()
		create(t, s, r, nil)
		if err := s.Missions.CreateMission(ctx(), encode(t, r), nil); !errors.Is(err, bus.ErrConflict) {
			t.Fatalf("same handle: %v", err)
		}
		other := HarnessSmoke()
		other.Handle, other.Mission.Slug = "sandbox/other", "other"
		if err := s.Missions.CreateMission(ctx(), encode(t, other), nil); !errors.Is(err, bus.ErrConflict) {
			t.Fatalf("same mission id: %v", err)
		}
		bad := HarnessSmoke()
		bad.Handle = "dotfiles/harness-smoke"
		bad.Mission.ID = "mission-bad"
		if err := s.Missions.CreateMission(ctx(), encode(t, bad), nil); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("repo mismatch: %v", err)
		}
	})
	t.Run("UnknownMissionIsNotFound", func(t *testing.T) {
		s, _ := f(t)
		if _, err := s.Missions.Mission(ctx(), "sandbox/nope"); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("read: %v", err)
		}
		d := encode(t, HarnessSmoke())
		d.Revision++
		if _, err := s.Missions.SaveMission(ctx(), d, d.Revision-1, "test", nil); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("save: %v", err)
		}
	})
	t.Run("SaveIsCompareAndSwapOnRevision", func(t *testing.T) {
		s, _ := f(t)
		r := HarnessSmoke()
		create(t, s, r, nil)
		next := advance(r, func(st *mission.State) { st.Status = mission.StatusWaiting })
		saved, err := s.Missions.SaveMission(ctx(), encode(t, next), r.State.Revision, "mission accept", nil)
		if err != nil || saved.Revision != 3 || saved.Status != "waiting" {
			t.Fatalf("save = %+v, %v", saved, err)
		}
		stale := advance(r, func(st *mission.State) { st.Status = mission.StatusStopped })
		if _, err := s.Missions.SaveMission(ctx(), encode(t, stale), r.State.Revision, "mission stop", nil); !errors.Is(err, bus.ErrConflict) {
			t.Fatalf("stale save: %v", err)
		}
		if got := load(t, s, r.Handle); got.State.Status != mission.StatusWaiting {
			t.Fatalf("stale save landed: %s", got.State.Status)
		}
		skip := advance(next, func(*mission.State) {})
		skip.State.Revision++
		if _, err := s.Missions.SaveMission(ctx(), encode(t, skip), next.State.Revision, "x", nil); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("skipped revision: %v", err)
		}
		swapped := advance(next, func(*mission.State) {})
		swapped.Mission.ID = "mission-impostor"
		if _, err := s.Missions.SaveMission(ctx(), encode(t, swapped), next.State.Revision, "x", nil); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("identity swap: %v", err)
		}
		j, err := s.Missions.MissionJournal(ctx(), r.Handle)
		if err != nil {
			t.Fatal(err)
		}
		var results []string
		for _, e := range j {
			results = append(results, e.Writer+":"+e.Result)
		}
		if want := []string{"create:saved", "mission accept:saved", "mission stop:refused"}; !reflect.DeepEqual(results, want) {
			t.Fatalf("journal = %v, want %v", results, want)
		}
		if j[1].Base != 2 || j[1].Revision != 3 || j[1].At.IsZero() {
			t.Fatalf("journal entry = %+v", j[1])
		}
	})
	t.Run("ConcurrentSavesFromOneRevisionLetExactlyOneWin", func(t *testing.T) {
		a, open := f(t)
		b := open(t)
		r := HarnessSmoke()
		create(t, a, r, nil)
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := range 8 {
			s := []Stores{a, b}[i%2]
			wg.Add(1)
			go func() {
				defer wg.Done()
				next := advance(r, func(st *mission.State) { st.Active = "run-" + string(rune('a'+i)) })
				_, err := s.Missions.SaveMission(ctx(), encode(t, next), r.State.Revision, "claim", []missions.Outbound{out("claim-" + next.State.Active)})
				errs <- err
			}()
		}
		wg.Wait()
		close(errs)
		won := 0
		for err := range errs {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, bus.ErrConflict):
				t.Errorf("save: %v", err)
			}
		}
		if won != 1 {
			t.Fatalf("%d saves won", won)
		}
		q := outbox(t, a, r.Handle)
		if len(q) != 1 || q[0].Event.ID != "claim-"+load(t, b, r.Handle).State.Active {
			t.Fatalf("outbox = %+v", q)
		}
	})
	t.Run("OutboxCommitsWithTheSaveOnly", func(t *testing.T) {
		s, _ := f(t)
		r := HarnessSmoke()
		create(t, s, r, []missions.Outbound{out("define")})
		stale := advance(r, func(*mission.State) {})
		stale.State.Revision = 9
		if _, err := s.Missions.SaveMission(ctx(), encode(t, stale), 8, "x", []missions.Outbound{out("lost")}); !errors.Is(err, bus.ErrConflict) {
			t.Fatalf("stale: %v", err)
		}
		next := advance(r, func(*mission.State) {})
		o := out("update")
		o.BaseSpec = "sha256:base"
		if _, err := s.Missions.SaveMission(ctx(), encode(t, next), 2, "x", []missions.Outbound{o, out("define")}); err != nil {
			t.Fatal(err)
		}
		q := outbox(t, s, r.Handle)
		if ids(q) != "define,update" || q[0].Seq >= q[1].Seq || q[1].BaseSpec != "sha256:base" || q[1].Event.Kind != "update" || q[0].Handle != r.Handle {
			t.Fatalf("outbox = %+v", q)
		}
	})
	t.Run("ClaimHandsOutOneHeadPerMissionUnderLease", func(t *testing.T) {
		a, open := f(t)
		b := open(t)
		one, two := HarnessSmoke(), other(HarnessSmoke(), "second")
		create(t, a, one, []missions.Outbound{out("one-1"), out("one-2")})
		create(t, a, two, []missions.Outbound{out("two-1")})
		var wg sync.WaitGroup
		got := make(chan []missions.Outbound, 2)
		for _, s := range []Stores{a, b} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				c, err := s.Outbox.ClaimOutbox(ctx(), 10, time.Minute)
				if err != nil {
					t.Error(err)
				}
				got <- c
			}()
		}
		wg.Wait()
		close(got)
		var all []missions.Outbound
		for c := range got {
			all = append(all, c...)
		}
		if ids(sorted(all)) != "one-1,two-1" || all[0].Tries != 1 {
			t.Fatalf("claimed %+v", all)
		}
		if c := claim(t, a, 10, time.Minute); len(c) != 0 {
			t.Fatalf("leased heads claimed again: %+v", c)
		}
		if err := a.Outbox.AckOutbox(ctx(), one.Handle, "one-1", &mission.Ticket{Tracker: "github", ID: "900", URL: "u"}); err != nil {
			t.Fatal(err)
		}
		if err := a.Outbox.AckOutbox(ctx(), one.Handle, "one-1", nil); err != nil {
			t.Fatalf("second ack: %v", err)
		}
		if c := claim(t, a, 10, time.Minute); ids(c) != "one-2" {
			t.Fatalf("after ack claimed %+v", c)
		}
		if tk := load(t, a, one.Handle).State.Ticket; tk == nil || tk.ID != "900" {
			t.Fatalf("ticket = %+v", tk)
		}
		if err := a.Outbox.RetryOutbox(ctx(), two.Handle, "two-1", time.Now().Add(time.Hour), "github: 502"); err != nil {
			t.Fatal(err)
		}
		if err := a.Outbox.RetryOutbox(ctx(), one.Handle, "one-2", time.Now().Add(-time.Second), "github: 502"); err != nil {
			t.Fatal(err)
		}
		c := claim(t, a, 10, time.Minute)
		if ids(c) != "one-2" || c[0].Tries != 2 || c[0].Error != "github: 502" {
			t.Fatalf("after retry claimed %+v", c)
		}
		q := outbox(t, a, two.Handle)
		if len(q) != 1 || q[0].Error != "github: 502" || !q[0].NextAt.After(time.Now().Add(50*time.Minute)) {
			t.Fatalf("delayed = %+v", q)
		}
		if q := outbox(t, a, ""); ids(sorted(q)) != "one-2,two-1" {
			t.Fatalf("all outbox = %+v", q)
		}
	})
	t.Run("ExpiredLeaseIsClaimedAgain", func(t *testing.T) {
		s, _ := f(t)
		create(t, s, HarnessSmoke(), []missions.Outbound{out("define")})
		if c := claim(t, s, 1, 20*time.Millisecond); len(c) != 1 {
			t.Fatalf("claimed %+v", c)
		}
		time.Sleep(60 * time.Millisecond)
		if c := claim(t, s, 1, time.Minute); len(c) != 1 || c[0].Tries != 2 {
			t.Fatalf("reclaimed %+v", c)
		}
	})
	t.Run("ClaimRespectsTheLimit", func(t *testing.T) {
		s, _ := f(t)
		create(t, s, HarnessSmoke(), []missions.Outbound{out("a")})
		create(t, s, other(HarnessSmoke(), "second"), []missions.Outbound{out("b")})
		if c := claim(t, s, 1, time.Minute); len(c) != 1 {
			t.Fatalf("claimed %+v", c)
		}
		if c := claim(t, s, 1, time.Minute); len(c) != 1 {
			t.Fatalf("second claim %+v", c)
		}
	})
	t.Run("ListFiltersByRepoAndOpen", func(t *testing.T) {
		s, _ := f(t)
		create(t, s, HarnessSmoke(), nil)
		done := other(HarnessSmoke(), "done")
		done.State.Status = mission.StatusSucceeded
		create(t, s, done, nil)
		elsewhere := other(HarnessSmoke(), "elsewhere")
		elsewhere.Handle, elsewhere.Mission.Repo = "dotfiles/elsewhere", "dotfiles"
		create(t, s, elsewhere, nil)
		for _, c := range []struct {
			f    missions.Filter
			want string
		}{
			{missions.Filter{}, "dotfiles/elsewhere,sandbox/done,sandbox/harness-smoke"},
			{missions.Filter{Repo: "sandbox"}, "sandbox/done,sandbox/harness-smoke"},
			{missions.Filter{Repo: "sandbox", Open: true}, "sandbox/harness-smoke"},
		} {
			docs, err := s.Missions.Missions(ctx(), c.f)
			if err != nil {
				t.Fatal(err)
			}
			var hs []string
			for _, d := range docs {
				hs = append(hs, d.Handle)
				if _, err := missions.Decode(d); err != nil {
					t.Fatal(err)
				}
			}
			if got := join(hs); got != c.want {
				t.Fatalf("%+v listed %s, want %s", c.f, got, c.want)
			}
		}
	})
	t.Run("ProjectsNeedARepoAndReplaceByName", func(t *testing.T) {
		a, open := f(t)
		b := open(t)
		missionsProject := mission.Project{Name: "Missions", Repo: "dotfiles", Label: "project:missions"}
		if err := a.Projects.PutMissionProject(ctx(), missionsProject); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("unregistered repo: %v", err)
		}
		if err := a.Projects.PutMissionProject(ctx(), mission.Project{Name: "x", Repo: "dotfiles", Label: "nope"}); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("bad label: %v", err)
		}
		if _, err := a.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "dotfiles", TrackerSettings: mission.TrackerSettings{Tracker: "github", GitHubRepo: "o/dotfiles"}}); err != nil {
			t.Fatal(err)
		}
		for _, p := range []mission.Project{{Name: "dotfiles", Repo: "dotfiles"}, {Name: "Missions", Repo: "dotfiles", Label: "project:old"}, missionsProject} {
			if err := a.Projects.PutMissionProject(ctx(), p); err != nil {
				t.Fatal(err)
			}
		}
		got, err := b.Projects.MissionProjects(ctx())
		want := []mission.Project{missionsProject, {Name: "dotfiles", Repo: "dotfiles"}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("projects = %+v, %v", got, err)
		}
		if err := b.Projects.DeleteMissionProject(ctx(), "dotfiles"); err != nil {
			t.Fatal(err)
		}
		if err := b.Projects.DeleteMissionProject(ctx(), "dotfiles"); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("second delete: %v", err)
		}
		if got, err := a.Projects.MissionProjects(ctx()); err != nil || !reflect.DeepEqual(got, []mission.Project{missionsProject}) {
			t.Fatalf("after delete = %+v, %v", got, err)
		}
	})
	t.Run("ReposMergeSettingsAndBindings", func(t *testing.T) {
		a, open := f(t)
		b := open(t)
		if _, err := a.Repos.MissionRepo(ctx(), "sandbox"); !errors.Is(err, bus.ErrNotFound) {
			t.Fatalf("unknown repo: %v", err)
		}
		if _, err := a.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "No"}); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("bad slug: %v", err)
		}
		first, err := a.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "sandbox", Remote: "git@github.com:o/sandbox.git",
			TrackerSettings: mission.TrackerSettings{Tracker: "github", GitHubRepo: "o/sandbox"}, Bindings: map[string]string{"homelab": "/srv/sandbox"}})
		if err != nil || first.ID != "repo-sandbox" || first.Bindings["homelab"] != "/srv/sandbox" {
			t.Fatalf("put = %+v, %v", first, err)
		}
		if _, err := b.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "sandbox", Bindings: map[string]string{"mac": "/Users/a/sandbox"}}); err != nil {
			t.Fatal(err)
		}
		got, err := b.Repos.MissionRepo(ctx(), "sandbox")
		want := mission.Repo{ID: "repo-sandbox", Slug: "sandbox", Remote: "git@github.com:o/sandbox.git",
			TrackerSettings: mission.TrackerSettings{Tracker: "github", GitHubRepo: "o/sandbox"},
			Bindings:        map[string]string{"homelab": "/srv/sandbox", "mac": "/Users/a/sandbox"}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("merged = %+v, %v", got, err)
		}
		for _, c := range []struct{ put, want string }{{"mac", "mac"}, {"", "mac"}, {"any", ""}} {
			if _, err := a.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "sandbox", Machine: c.put}); err != nil {
				t.Fatal(err)
			}
			if got, err := b.Repos.MissionRepo(ctx(), "sandbox"); err != nil || got.Machine != c.want || got.GitHubRepo != "o/sandbox" {
				t.Fatalf("machine %q left %+v, %v", c.put, got, err)
			}
		}
		linear := mission.TrackerSettings{Tracker: "linear", LinearTeam: "LAB", LinearProject: "Missions", LinearStates: map[string]string{"waiting": "In Review"}}
		if _, err := a.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "sandbox", TrackerSettings: linear}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.Repos.PutMissionRepo(ctx(), mission.Repo{Slug: "work-api", TrackerSettings: linear}); err != nil {
			t.Fatal(err)
		}
		all, err := a.Repos.MissionRepos(ctx())
		if err != nil || len(all) != 2 || all[0].Slug != "sandbox" || all[1].Slug != "work-api" ||
			!reflect.DeepEqual(all[0].TrackerSettings, linear) || all[0].Bindings["mac"] == "" || all[1].Bindings == nil {
			t.Fatalf("repos = %+v, %v", all, err)
		}
	})
}

func ctx() context.Context { return context.Background() }

func encode(t *testing.T, r mission.Record) missions.Doc {
	t.Helper()
	d, err := missions.Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func create(t *testing.T, s Stores, r mission.Record, out []missions.Outbound) {
	t.Helper()
	if err := s.Missions.CreateMission(ctx(), encode(t, r), out); err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, s Stores, handle string) mission.Record {
	t.Helper()
	d, err := s.Missions.Mission(ctx(), handle)
	if err != nil {
		t.Fatal(err)
	}
	r, err := missions.Decode(d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func advance(r mission.Record, fn func(*mission.State)) mission.Record {
	d, _ := missions.Encode(r)
	next, _ := missions.Decode(d)
	next.State.Revision++
	fn(&next.State)
	return next
}

func other(r mission.Record, slug string) mission.Record {
	r.Handle, r.Mission.Slug, r.Mission.ID = r.Mission.Repo+"/"+slug, slug, "mission-"+slug
	r.State.Mission = r.Mission.ID
	return r
}

func out(id string) missions.Outbound {
	return missions.Outbound{Event: mission.PendingSync{ID: id, Kind: "update"}}
}

func outbox(t *testing.T, s Stores, handle string) []missions.Outbound {
	t.Helper()
	q, err := s.Outbox.Outbox(ctx(), handle)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func claim(t *testing.T, s Stores, limit int, lease time.Duration) []missions.Outbound {
	t.Helper()
	c, err := s.Outbox.ClaimOutbox(ctx(), limit, lease)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sorted(q []missions.Outbound) []missions.Outbound {
	out := slices.Clone(q)
	slices.SortFunc(out, func(a, b missions.Outbound) int { return strings.Compare(a.Event.ID, b.Event.ID) })
	return out
}

func ids(q []missions.Outbound) string {
	var s []string
	for _, o := range q {
		s = append(s, o.Event.ID)
	}
	return join(s)
}

func join(s []string) string { return strings.Join(s, ",") }
