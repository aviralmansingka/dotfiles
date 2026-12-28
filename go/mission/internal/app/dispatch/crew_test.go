package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/bus"
)

type fakeCrew struct {
	here  string
	wakes map[string]Wake
	homes map[string]string
	enter func(session string, w Wake) (Room, error)
}

func (c fakeCrew) Machine() string { return c.here }

func (c fakeCrew) Home(channel string) (string, error) { return c.homes[channel], nil }

func (c fakeCrew) Latest(actor string) (Wake, bool, error) {
	w, ok := c.wakes[actor]
	return w, ok, nil
}

func (c fakeCrew) Enter(actor, session, step string, w Wake) (Room, error) {
	if c.enter != nil {
		return c.enter(session, w)
	}
	if w.Judging {
		return Room{Cwd: w.Cwd, Session: session, Model: "judge-of-" + step, Note: "You judge " + step + ".", Leave: func() {}}, nil
	}
	return Room{Cwd: w.Cwd, Session: session, Leave: func() {}}, nil
}

func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

func TestDispatchResumesAFinishedTrooperInItsOwnSessionAndWorktree(t *testing.T) {
	f := newDispatchFixture(t, "trooper-smoke-1")
	worktree := realDir(t)
	f.cfg.Cwd = realDir(t)
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/trooper-smoke-1": {Harness: "claude", Model: "sonnet", Cwd: worktree, Session: "trooper-session-1", Machine: "lab"},
	}}
	root := f.say("m/sandbox/smoke", "@trooper-smoke-1 is this enough for you to validate it?")
	follow := f.say(strconv.FormatInt(root.ID, 10), "@trooper-smoke-1 and the edge case?")
	jobs := f.once()
	if len(jobs) != 2 || jobs[0].State != "done" || jobs[1].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	runs := f.runs()
	if len(runs) != 2 {
		t.Fatalf("runs = %+v", runs)
	}
	for _, r := range runs {
		if r.bin != "claude" || r.flag("--model") != "sonnet" || r.flag("--session") != "trooper-session-1" || r.cwd != worktree {
			t.Fatalf("trooper ran %v in %s, want its claude session trooper-session-1 in %s", r.argv, r.cwd, worktree)
		}
		if strings.HasPrefix(r.argv[len(r.argv)-1], "@") {
			t.Fatalf("trooper started fresh: %v", r.argv)
		}
	}
	if first := runs[0].argv[len(runs[0].argv)-1]; !strings.Contains(first, "resumed your last session") || !strings.Contains(first, "validate it?") {
		t.Fatalf("first prompt:\n%s", first)
	}
	if got := replyTos(f.replies(root.ID)); !slices.Equal(got, []int64{root.ID, follow.ID}) {
		t.Fatalf("replies answer %v", got)
	}
}

func TestDispatchRunsAWokenTrooperInTheRoomItsCrewGivesIt(t *testing.T) {
	f := newDispatchFixture(t, "trooper-smoke-1")
	worktree, room := realDir(t), realDir(t)
	left := 0
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/trooper-smoke-1": {Harness: "pi", Cwd: worktree, Session: "/s/old.jsonl", Machine: "lab"},
	}, enter: func(session string, w Wake) (Room, error) {
		if session != "/s/old.jsonl" || w.Cwd != worktree {
			t.Errorf("entered with %q %+v", session, w)
		}
		return Room{Cwd: room, Session: "/s/moved.jsonl", Note: "You are in a copy.", Leave: func() { left++ }}, nil
	}}
	f.say("m/sandbox/smoke", "@trooper-smoke-1 why this way?")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	runs := f.runs()
	if len(runs) != 1 || runs[0].cwd != room || runs[0].flag("--session") != "/s/moved.jsonl" || !strings.Contains(runs[0].argv[len(runs[0].argv)-1], "You are in a copy.") {
		t.Fatalf("runs = %+v", runs)
	}
	if left != 1 {
		t.Fatalf("left the room %d times", left)
	}
}

func TestDispatchNeverFallsBackToTheWorktreeWhenNoRoomIsFree(t *testing.T) {
	f := newDispatchFixture(t, "trooper-smoke-1")
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/trooper-smoke-1": {Harness: "pi", Cwd: realDir(t), Session: "s", Machine: "lab"},
	}, enter: func(string, Wake) (Room, error) {
		return Room{}, mission.Problem("no_commit", "no commit to revive at")
	}}
	m := f.say("m/sandbox/smoke", "@trooper-smoke-1 why this way?")
	jobs := f.once()
	replies := f.replies(m.ID)
	if len(jobs) != 1 || jobs[0].State != "failed" || len(f.runs()) != 0 || len(replies) != 1 || !strings.Contains(replies[0].Text, "couldn't start: no commit to revive at") {
		t.Fatalf("jobs = %+v, replies = %+v", jobs, replies)
	}
}

func TestDispatchLeavesAnotherMachinesTrooperQueued(t *testing.T) {
	f := newDispatchFixture(t, "trooper-smoke-1")
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/trooper-smoke-1": {Harness: "pi", Cwd: realDir(t), Session: "s", Machine: "macbook"},
	}}
	m := f.say("m/sandbox/smoke", "@trooper-smoke-1 still there?")
	if jobs := f.once(); len(jobs) != 0 {
		t.Fatalf("the lab claimed the MacBook's trooper: %+v", jobs)
	}
	all, err := f.store.DispatchJobs(context.Background())
	must(t, err)
	if len(all) != 1 || all[0].State != "queued" || all[0].Tries != 0 {
		t.Fatalf("jobs = %+v", all)
	}
	if len(f.runs()) != 0 || len(f.replies(m.ID)) != 0 {
		t.Fatal("dispatch answered for another machine's trooper")
	}
}

func TestDispatchStartsAJudgeOnTheModelOfTheThreadsStep(t *testing.T) {
	f := newDispatchFixture(t, "judge-smoke-1")
	worktree := realDir(t)
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{"aviral/judge-smoke-1": {Harness: "pi", Cwd: worktree, Machine: "lab", Judging: true}}}
	root, err := f.store.Post(context.Background(), bus.PostInput{Channel: "m/sandbox/smoke", Author: "aviral", Text: "S02 Vote", Labels: map[string]string{"kind": "thread", "step": "S02"}})
	must(t, err)
	f.say(strconv.FormatInt(root.Message.ID, 10), "@judge-smoke-1 does it meet the acceptance?")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	f.say(strconv.FormatInt(root.Message.ID, 10), "@judge-smoke-1 and now?")
	f.once()
	runs := f.runs()
	if len(runs) != 2 {
		t.Fatalf("runs = %+v", runs)
	}
	for _, r := range runs {
		if r.bin != "pi" || r.flag("--model") != "judge-of-S02" || r.cwd != worktree || r.flag("--session") != runs[0].flag("--session") {
			t.Fatalf("the judge ran %v in %s", r.argv, r.cwd)
		}
	}
}

func TestLedgerCrewBenchesAJudgeWithItsStep(t *testing.T) {
	worktree, checkout := realDir(t), realDir(t)
	r := mission.Record{Handle: "sandbox/smoke", Mission: mission.Mission{Repo: "sandbox", Slug: "smoke", Steps: []mission.Step{
		{ID: "S01", Title: "Build", Acceptance: "It builds.", Checks: []string{"cmd:go build ./..."}, Labels: mission.Labels{"judge_model": "haiku"}},
		{ID: "S02", Title: "Ship", Labels: mission.Labels{"model": "opus"}},
	}}}
	r.State.Status, r.State.Current = mission.StatusRunning, "S02"
	r.State.Attempts = []mission.Attempt{{ID: "run-1", Step: "S01", Agent: "trooper-smoke-1", Status: mission.AttemptSucceeded, Cwd: worktree, Machine: "lab", Artifact: "artifacts/001/step-01.md"}}
	older := mission.Record{Handle: "other/smoke", Mission: mission.Mission{Repo: "other", Slug: "smoke"}}
	older.State.Status = mission.StatusSucceeded
	crew := &LedgerCrew{Worktree: &claims.Worktree{
		Ledger: &ledger.Ledger{Records: fakeRecords{[]mission.Record{older, r}}},
		Repos:  fakeRepos{mission.Repo{Slug: "sandbox", Bindings: map[string]string{"lab": checkout}}},
		Host:   fakeHost("lab"), Files: fakeFiles{},
	}}
	w, found, err := crew.Latest("ana/judge-smoke-1")
	must(t, err)
	if want := (Wake{Harness: "pi", Cwd: checkout, Judging: true}); !found || w != want {
		t.Fatalf("judge = %+v %v, want %+v", w, found, want)
	}
	room, err := crew.Enter("ana/judge-smoke-1", "", "S01", w)
	must(t, err)
	if room.Model != "haiku" || room.Cwd != worktree || room.Leave == nil {
		t.Fatalf("room = %+v", room)
	}
	for _, want := range []string{"You judge S01 (Build) of sandbox/smoke", "It builds.", "cmd:go build ./...", "/files/sandbox/smoke/artifacts/001/step-01.md", "Verdict: pass"} {
		if !strings.Contains(room.Note, want) {
			t.Errorf("the note lacks %q:\n%s", want, room.Note)
		}
	}
	if room, err = crew.Enter("ana/judge-smoke-1", "", "S02", w); err != nil || room.Model != "" || room.Cwd != checkout || !strings.Contains(room.Note, "no attempt yet") {
		t.Fatalf("S02 room = %+v, %v", room, err)
	}
	if room, _ = crew.Enter("ana/judge-smoke-1", "", "", w); room.Model != "haiku" {
		t.Fatalf("outside a step's thread the judge takes the latest attempt's step, got %+v", room)
	}
	if _, found, _ := crew.Latest("ana/judge-elsewhere-1"); found {
		t.Fatal("found a judge of no mission")
	}
}

type fakeFiles struct{ artifacts.Files }

func (fakeFiles) Path(parts ...string) (string, error) {
	return filepath.Join(append([]string{"/files"}, parts...)...), nil
}

func TestDispatchWakesTheCaptainForAnUntaggedMessage(t *testing.T) {
	for _, tc := range []struct {
		name, machine string
		jobs          int
	}{{"here", "lab", 1}, {"on another machine", "devbox", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDispatchFixture(t, "commander", "trooper-smoke-1")
			worktree := realDir(t)
			f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
				"aviral/captain-smoke":   {Harness: "pi", Cwd: worktree, Session: "/s/captain.jsonl", Machine: tc.machine},
				"aviral/trooper-smoke-1": {Harness: "pi", Cwd: worktree, Session: "/s/trooper.jsonl", Machine: "lab"},
			}}
			f.post("aviral/captain-smoke", "m/sandbox/smoke", "succeeded", false)
			m := f.say("m/sandbox/smoke", "what did you change?")
			if jobs := f.once(); len(jobs) != tc.jobs {
				t.Fatalf("jobs = %+v, want %d", jobs, tc.jobs)
			}
			all, err := f.store.DispatchJobs(context.Background())
			must(t, err)
			if len(all) != 1 || all[0].Actor != "aviral/captain-smoke" || all[0].Message != m.ID {
				t.Fatalf("queued %+v, want the captain once", all)
			}
			if tc.jobs == 0 {
				if all[0].State != "queued" {
					t.Fatalf("job = %+v, want it left for %s", all[0], tc.machine)
				}
				return
			}
			replies, runs := f.replies(m.ID), f.runs()
			if len(replies) != 1 || replies[0].Author != "aviral/captain-smoke" || len(runs) != 1 || runs[0].flag("--session") != "/s/captain.jsonl" {
				t.Fatalf("replies = %+v, runs = %+v", replies, runs)
			}
		})
	}
}

func TestDispatchLeavesAnUnknownCrewMemberQueued(t *testing.T) {
	f := newDispatchFixture(t, "trooper-smoke-9")
	f.crew = fakeCrew{here: "lab"}
	f.say("m/sandbox/smoke", "@trooper-smoke-9 hello?")
	if jobs := f.once(); len(jobs) != 0 || len(f.runs()) != 0 {
		t.Fatalf("jobs = %+v", jobs)
	}
}

func TestDispatchSaysAClosedMissionsTrooperCouldNotStart(t *testing.T) {
	f := newDispatchFixture(t, "trooper-smoke-1")
	f.crew = fakeCrew{here: "lab", wakes: map[string]Wake{
		"aviral/trooper-smoke-1": {Harness: "pi", Machine: "lab", Unavailable: "its worktree /gone no longer exists (mission sandbox/smoke is succeeded)"},
	}}
	m := f.say("m/sandbox/smoke", "@trooper-smoke-1 one more thing")
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].State != "failed" || jobs[0].Tries != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if len(f.runs()) != 0 {
		t.Fatal("dispatch ran the trooper outside its worktree")
	}
	replies := f.replies(m.ID)
	want := "aviral/trooper-smoke-1 couldn't start: its worktree /gone no longer exists (mission sandbox/smoke is succeeded)"
	if len(replies) != 1 || replies[0].Text != want || replies[0].Labels["dispatch"] != "failed" {
		t.Fatalf("replies = %+v", replies)
	}
}

func TestDispatchStillWakesTheCommanderFromItsConfig(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	f.cfg.Cwd = realDir(t)
	f.crew = fakeCrew{here: "lab"}
	m := f.say("general", "@commander what's running?")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	runs := f.runs()
	if len(runs) != 1 || runs[0].bin != "pi" || runs[0].cwd != f.cfg.Cwd || !strings.HasPrefix(runs[0].argv[len(runs[0].argv)-1], "@") {
		t.Fatalf("commander runs = %+v", runs)
	}
	if len(f.replies(m.ID)) != 1 {
		t.Fatal("commander did not reply")
	}
}

func TestCrewNames(t *testing.T) {
	for actor, crew := range map[string]bool{
		"aviral/trooper-harness-smoke-1": true, "aviral/scout-bus-store-2": true, "aviral/judge-x-1": true,
		"aviral/captain-harness-smoke": true, "aviral/commander": false, "aviral/trooper-demo": false, "aviral/mission-worker": false,
	} {
		if IsCrew(actor) != crew {
			t.Errorf("IsCrew(%q) = %v", actor, !crew)
		}
	}
}

type fakeRecords struct{ recs []mission.Record }

func (r fakeRecords) Read(h string) (mission.Record, error) {
	for _, rec := range r.recs {
		if rec.Handle == h {
			return rec, nil
		}
	}
	return mission.Record{}, os.ErrNotExist
}
func (r fakeRecords) List() ([]mission.Record, error) { return r.recs, nil }
func (fakeRecords) Update(string, string, func(*mission.Record) error) (mission.Record, error) {
	return mission.Record{}, mission.ErrNoWrite
}
func (fakeRecords) UpdatePending(string, string, func(*mission.Record) error) (mission.Record, error) {
	return mission.Record{}, mission.ErrNoWrite
}
func (fakeRecords) CreateQueued(mission.Mission, []mission.PendingSync, ...func(*mission.State)) (mission.Record, error) {
	return mission.Record{}, mission.ErrNoWrite
}

type fakeHost string

func (h fakeHost) Machine() string { return string(h) }

type fakeRepos struct{ repo mission.Repo }

func (r fakeRepos) Repo(string) (mission.Repo, error) { return r.repo, nil }
func (r fakeRepos) Repos() ([]mission.Repo, error)    { return []mission.Repo{r.repo}, nil }
func (fakeRepos) AddRepo(string, string, string, ...mission.TrackerSettings) (mission.Repo, error) {
	return mission.Repo{}, mission.ErrNoWrite
}

func TestLedgerCrewFindsTheLatestAttemptAndItsWorktree(t *testing.T) {
	worktree, checkout := realDir(t), realDir(t)
	smoke := mission.Record{Handle: "sandbox/harness-smoke", Mission: mission.Mission{Repo: "sandbox", Slug: "harness-smoke"}}
	smoke.State.Status = mission.StatusRunning
	smoke.State.Attempts = []mission.Attempt{
		{Agent: "trooper-harness-smoke-1", Harness: "claude", Cwd: "/old", SessionID: "old", Machine: "lab", Started: "2026-12-20T10:00:00Z"},
		{Agent: "trooper-harness-smoke-1", Harness: "", Model: "m", Cwd: worktree, SessionID: "/s/new.jsonl", Machine: "lab", Started: "2026-12-21T10:00:00Z"},
		{Agent: "trooper-harness-smoke-2", Cwd: filepath.Join(worktree, "gone"), Machine: "lab", Started: "2026-12-21T11:00:00Z"},
	}
	smoke.State.Attempts = append(smoke.State.Attempts,
		mission.Attempt{Agent: "trooper-harness-smoke-3", Harness: "claude", Cwd: worktree, Definition: &mission.Step{Labels: mission.Labels{"model": "sonnet"}}},
		mission.Attempt{Agent: "trooper-harness-smoke-4", Harness: "claude", Model: "opus", Cwd: worktree, Definition: &mission.Step{Labels: mission.Labels{"model": "sonnet"}}})
	smoke.State.Sorties = []mission.Sortie{{Number: 1, Session: "/s/captain.jsonl", Machine: "lab"}}
	smoke.Mission.Labels = map[string]string{"captain_model": "opus-ish"}
	closed := mission.Record{Handle: "sandbox/closed", Mission: mission.Mission{Repo: "sandbox", Slug: "closed"}}
	closed.State.Status = mission.StatusSucceeded
	crew := &LedgerCrew{Worktree: &claims.Worktree{
		Ledger: &ledger.Ledger{Records: fakeRecords{[]mission.Record{smoke, closed}}},
		Repos:  fakeRepos{mission.Repo{Slug: "sandbox", Bindings: map[string]string{"lab": checkout}}},
		Host:   fakeHost("lab"),
	}}

	w, found, err := crew.Latest("avirus/trooper-harness-smoke-1")
	must(t, err)
	if want := (Wake{Harness: "pi", Model: "m", Cwd: worktree, Session: "/s/new.jsonl", Machine: "lab"}); !found || w != want {
		t.Fatalf("trooper 1 = %+v %v, want %+v", w, found, want)
	}
	w, _, _ = crew.Latest("avirus/trooper-harness-smoke-2")
	if !strings.Contains(w.Unavailable, "no longer exists (mission sandbox/harness-smoke is running)") {
		t.Fatalf("trooper 2 = %+v", w)
	}
	for actor, want := range map[string]string{"avirus/trooper-harness-smoke-3": "sonnet", "avirus/trooper-harness-smoke-4": "opus"} {
		if w, _, _ := crew.Latest(actor); w.Model != want {
			t.Fatalf("%s wakes on %q, want %q", actor, w.Model, want)
		}
	}
	w, found, _ = crew.Latest("avirus/captain-harness-smoke")
	if want := (Wake{Harness: "pi", Model: "opus-ish", Cwd: checkout, Session: "/s/captain.jsonl", Machine: "lab"}); !found || w != want {
		t.Fatalf("captain = %+v %v, want %+v", w, found, want)
	}
	if _, found, _ := crew.Latest("avirus/commander"); found {
		t.Fatal("the commander is not crew")
	}
	if _, found, _ := crew.Latest("avirus/trooper-harness-smoke-7"); found {
		t.Fatal("found a trooper with no attempt")
	}
}
