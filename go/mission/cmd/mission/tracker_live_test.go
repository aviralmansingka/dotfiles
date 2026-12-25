package main

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

func liveFixture(t *testing.T) (*app, *githubfake.Server) {
	t.Helper()
	t.Setenv("MISSION_ACTOR", "")
	gh := githubfake.New(t, "aviralmansingka/mission-sandbox")
	t.Setenv("MISSION_GITHUB_API_URL", gh.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("MISSION_TRACKER_OWNER_ACTOR", "general")
	for _, k := range []string{"MISSION_GITHUB_APP_ID", "MISSION_GITHUB_INSTALLATION_ID", "MISSION_GITHUB_APP_PRIVATE_KEY"} {
		t.Setenv(k, "")
	}
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "github", "--github-repo", gh.Repo)
	must(t, e)
	return s, gh
}

func research(t *testing.T, s *app, h string) string {
	t.Helper()
	m := load(t, s, h).Mission
	m.Kind = "research"
	must(t, commands{s}.Redefine(h, m, 0))
	return h
}

func handles(t *testing.T, s *app) []string {
	t.Helper()
	recs, e := s.ledger().List()
	must(t, e)
	var out []string
	for _, r := range recs {
		out = append(out, r.Handle)
	}
	return out
}

func TestALabeledIssueIsAMissionWithoutABrief(t *testing.T) {
	s, gh := liveFixture(t)
	body := "Login loops on Safari.\n\nSeen since Monday."
	tk := gh.Open("Fix the login page", body)
	h := "dotfiles/fix-the-login-page-" + tk.ID
	syncOnce(t, s)
	r := load(t, s, h)
	if r.Mission.Goal != "Login loops on Safari." || r.Mission.Body != "Seen since Monday." || len(r.Mission.Steps) != 1 || r.State.Ticket.URL != tk.URL || len(r.State.Outbox) != 0 {
		t.Fatalf("mission %+v ticket %+v outbox %+v", r.Mission, r.State.Ticket, r.State.Outbox)
	}
	if brief := mission.AssignedBrief(r.Mission, r.Mission.Steps[0]); !strings.Contains(brief, "Login loops on Safari.") || !strings.Contains(brief, "Seen since Monday.") {
		t.Fatalf("the trooper's brief misses the issue: %s", brief)
	}
	must(t, gh.Edit(tk, "", "Fix login on Safari", body+"\n\nAlso on iPad."))
	syncOnce(t, s)
	if r = load(t, s, h); r.Mission.Title != "Fix login on Safari" || !strings.HasSuffix(r.Mission.Body, "Also on iPad.") {
		t.Fatalf("an edit did not arrive: %+v", r.Mission)
	}
	c := claimTest(t, s, research(t, s, h))
	result(t, s, c, "done\n")
	_, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	top := issueFor(t, gh, tk, "")
	if top.Body != body+"\n\nAlso on iPad." || gh.Count() != 1 || top.State != "closed" || top.StateReason != missions.Completed {
		t.Fatalf("issue after the run: %+v, %d issues", top, gh.Count())
	}
	if notes := strings.Join(gh.Notes(tk, ""), "\n"); !strings.Contains(notes, "**"+c.Attempt.ID+"** · succeeded") {
		t.Fatalf("notes %q", notes)
	}
	syncOnce(t, s)
	if got := handles(t, s); !slices.Equal(got, []string{h}) {
		t.Fatalf("missions %v", got)
	}
}

func TestAnIssuesOwnSubIssuesAreItsSteps(t *testing.T) {
	s, gh := liveFixture(t)
	tk := gh.Open("Ship the board", "")
	must(t, gh.AddItem(tk, "Draw it", "Three options."))
	must(t, gh.AddItem(tk, "Build it", "The picked one."))
	syncOnce(t, s)
	h := "dotfiles/ship-the-board-" + tk.ID
	r := load(t, s, h)
	if len(r.Mission.Steps) != 2 || r.Mission.Steps[1].ID != "S02" || r.Mission.Steps[1].Instructions != "The picked one." || r.Mission.Goal != "Ship the board" {
		t.Fatalf("mission %+v", r.Mission)
	}
	if issueFor(t, gh, tk, "").Body != "" || gh.Count() != 3 {
		t.Fatalf("the issue was rewritten: %q, %d issues", issueFor(t, gh, tk, "").Body, gh.Count())
	}
	must(t, gh.Close(tk, "S01", missions.Completed))
	again, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, again, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "github", "--github-repo", gh.Repo)
	must(t, e)
	syncOnce(t, again)
	if got := load(t, again, h).State.Steps; got["S01"].Status != mission.StepPassed || got["S02"].Status != mission.StepPending {
		t.Fatalf("a refilled bus has steps %+v", got)
	}
	must(t, gh.Close(tk, "", missions.Completed))
	syncOnce(t, s)
	r = load(t, s, h)
	if top := issueFor(t, gh, tk, ""); r.State.Status != mission.StatusSucceeded || top.State != "closed" || top.StateReason != missions.Completed {
		t.Fatalf("closing the issue left %s and %+v", r.State.Status, top)
	}
}

func TestAnEmptyBusRefillsFromTheTracker(t *testing.T) {
	first, gh, h := trackedFixture(t)
	c := claimTest(t, first, h)
	result(t, first, c, "First evidence\n")
	_, e := first.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	tk, id := *load(t, first, h).State.Ticket, load(t, first, h).Mission.ID
	count := gh.Count()
	fresh, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, fresh, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "github", "--github-repo", gh.Repo)
	must(t, e)
	syncOnce(t, fresh)
	r := load(t, fresh, h)
	if r.Mission.ID != id || r.State.Ticket.ID != tk.ID || r.State.Steps["S01"].Status != mission.StepPending || gh.Count() != count {
		t.Fatalf("refilled %+v %+v, %d issues", r.Mission, r.State, gh.Count())
	}
}

func TestAnIssueThatCannotRunSaysWhy(t *testing.T) {
	s, gh := liveFixture(t)
	tk := gh.Open("Broken", "Try it.")
	must(t, gh.AddItem(tk, "Check it", "## Checks\n- `no-such-check`\n"))
	syncOnce(t, s)
	syncOnce(t, s)
	if notes := gh.Notes(tk, ""); len(handles(t, s)) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "no-such-check") {
		t.Fatalf("missions %v, notes %q", handles(t, s), notes)
	}
}

func TestLinearTicketsAreMissions(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "work", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
	must(t, e)
	tk := lin.Open("Rotate the keys", "Before Friday.")
	syncOnce(t, s)
	it, _ := lin.Issue(tk.ID)
	h := "work/rotate-the-keys-" + strings.ToLower(it.Identifier)
	c := claimTest(t, s, research(t, s, h))
	if it, _ = lin.Issue(tk.ID); it.State != "st-progress" || it.Description != "Before Friday." {
		t.Fatalf("claimed ticket %+v", it)
	}
	result(t, s, c, "done\n")
	_, e = s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	if it, _ = lin.Issue(tk.ID); it.State != "st-done" || lin.Count() != 1 {
		t.Fatalf("finished ticket %+v of %d", it, lin.Count())
	}
}

func TestAdoptingATicketLeavesItsWorkflowStateAlone(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "work", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
	must(t, e)
	tk := lin.Open("Move the stacks", "## Goal\n\nNo old cloud.\n\n## Brief\n\n**Mission handle:** `work/move-stacks`. Checks look for it.")
	must(t, lin.AddItem(tk, "S01 · Plan it", "Do it."))
	must(t, lin.AddItem(tk, "C01 · Is the plan right?", "After: S01"))
	want := map[string]string{"": "st-progress", "S01": "st-backlog", "C01": "st-todo"}
	for key, state := range want {
		must(t, lin.Move(tk, key, state))
	}
	unmoved := func() {
		t.Helper()
		for key, state := range want {
			if got := lin.StateOf(t, tk, key); got != state {
				t.Fatalf("%q moved to %s, want %s", key, got, state)
			}
		}
	}
	syncOnce(t, s)
	h := "work/move-stacks"
	if got := handles(t, s); !slices.Equal(got, []string{h}) || len(lin.Notes(tk, "")) != 1 {
		t.Fatalf("missions %v, notes %q", got, lin.Notes(tk, ""))
	}
	unmoved()
	want[""], want["S01"] = "st-backlog", "st-review"
	must(t, lin.Move(tk, "", want[""]))
	must(t, lin.Move(tk, "S01", want["S01"]))
	m := load(t, s, h).Mission
	m.Goal = "No old cloud by spring."
	must(t, commands{s}.Redefine(h, m, 0))
	must(t, s.push(h))
	unmoved()
	must(t, lin.Move(tk, "", "st-todo"))
	claimTest(t, s, research(t, s, h))
	if top, step := lin.StateOf(t, tk, ""), lin.StateOf(t, tk, "S01"); top != "st-progress" || step != "st-progress" {
		t.Fatalf("claimed ticket is %s and its step %s", top, step)
	}
}

func TestTheServerFollowsTheTracker(t *testing.T) {
	s, gh := liveFixture(t)
	one := gh.Open("Already there", "One.")
	b, e := openBus(t.Context())
	must(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		followTrackers(ctx, t.TempDir(), b, 10*time.Millisecond, true, func(ctx context.Context, e error) {
			if e != nil && ctx.Err() == nil {
				t.Error(e)
			}
		})
	}()
	defer func() { cancel(); <-done; b.Close() }()
	appears := func(h string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !slices.Contains(handles(t, s), h); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s never appeared: %v", h, handles(t, s))
			}
		}
	}
	appears("dotfiles/already-there-" + one.ID)
	two := gh.Open("Added later", "Two.")
	time.Sleep(50 * time.Millisecond)
	if len(handles(t, s)) != 1 {
		t.Fatal("the tracker was read again within the minute")
	}
	must(t, b.SetSyncCursor(ctx, trackerSystem, trackerTried, time.Now().Add(-refreshEvery).Format(time.RFC3339Nano)))
	appears("dotfiles/added-later-" + two.ID)
}

func TestLinkingARepoReadsItsOlderTickets(t *testing.T) {
	s, gh := liveFixture(t)
	gh.Open("Already there", "One.")
	syncOnce(t, s)
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	lin.Open("Opened long ago", "**Mission handle:** `work/old-ticket`")
	b, e := openBus(t.Context())
	must(t, e)
	defer b.Close()
	pass := func() {
		t.Helper()
		must(t, b.SetSyncCursor(t.Context(), trackerSystem, trackerCursor, time.Now().Add(time.Hour).Format(time.RFC3339Nano)))
		_, e := s.refresh(t.Context(), b, false)
		must(t, e)
	}
	_, e = generalCLI(t, s, "repo", "add", "work", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
	must(t, e)
	pass()
	if got := handles(t, s); !slices.Contains(got, "work/old-ticket") {
		t.Fatalf("missions %v", got)
	}
	before := lin.Ops("MissionChanged")
	pass()
	if got := lin.Ops("MissionChanged") - before; got != 1 {
		t.Fatalf("an unchanged link was read in full again: %d reads", got)
	}
}

func TestListReadsAStaleTrackerFirst(t *testing.T) {
	s, gh := liveFixture(t)
	one := gh.Open("Seen on list", "One.")
	state := t.TempDir()
	if code := execute([]string{"list", "--json", "--state-dir", state}); code != 0 {
		t.Fatalf("list exited %d", code)
	}
	want := []string{"dotfiles/seen-on-list-" + one.ID}
	if got := handles(t, s); !slices.Equal(got, want) {
		t.Fatalf("missions %v", got)
	}
	gh.Open("Too soon", "Two.")
	execute([]string{"list", "--json", "--state-dir", state})
	if got := handles(t, s); !slices.Equal(got, want) {
		t.Fatalf("a fresh list read the tracker again: %v", got)
	}
}

type liveTracker interface {
	Open(title, body string) mission.Ticket
	AddItem(t mission.Ticket, title, body string) error
	Close(t mission.Ticket, key, reason string) error
	Edit(t mission.Ticket, key, title, body string) error
	Notes(t mission.Ticket, key string) []string
}

func onEachTracker(t *testing.T, run func(t *testing.T, s *app, tr liveTracker, closed func(tk mission.Ticket, key string) bool)) {
	closed := func(t *testing.T, s *app) func(mission.Ticket, string) bool {
		return func(tk mission.Ticket, key string) bool {
			t.Helper()
			repos, e := s.Store.Repos()
			must(t, e)
			specs, e := specsFor(repos[0])
			must(t, e)
			snap, e := specs.Fetch(t.Context(), tk, time.Time{})
			must(t, e)
			it, ok := snap.Item(key)
			if !ok {
				t.Fatalf("no item %q in %+v", key, snap.Items)
			}
			return it.Closed && it.Reason == missions.Completed
		}
	}
	t.Run("github", func(t *testing.T) {
		s, gh := liveFixture(t)
		run(t, s, gh, closed(t, s))
	})
	t.Run("linear", func(t *testing.T) {
		t.Setenv("MISSION_ACTOR", "")
		lin := linearfake.New(t)
		t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
		t.Setenv("LINEAR_API_KEY", "lin_api_test")
		s, e := openApp(t, t.TempDir())
		must(t, e)
		_, e = generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
		must(t, e)
		run(t, s, lin, closed(t, s))
	})
}

func threeSteps(t *testing.T, s *app, tr liveTracker) (mission.Ticket, string) {
	t.Helper()
	tk := tr.Open("Ship the board", "")
	for _, title := range []string{"Draw it", "Build it", "Ship it"} {
		must(t, tr.AddItem(tk, title, "Do it."))
	}
	syncOnce(t, s)
	h := handles(t, s)[0]
	return *load(t, s, h).State.Ticket, research(t, s, h)
}

func TestAStepClosedByHandStaysClosedAndPasses(t *testing.T) {
	onEachTracker(t, func(t *testing.T, s *app, tr liveTracker, closed func(mission.Ticket, string) bool) {
		tk, h := threeSteps(t, s, tr)
		must(t, tr.Close(tk, "S01", missions.Completed))
		must(t, tr.Close(tk, "S03", missions.Completed))
		m := load(t, s, h).Mission
		m.Goal = "Ship it sooner"
		must(t, commands{s}.Redefine(h, m, 0))
		must(t, s.push(h))
		if !closed(tk, "S01") || !closed(tk, "S03") {
			t.Fatal("posting progress reopened a step that was closed by hand")
		}
		syncOnce(t, s)
		r := load(t, s, h)
		if r.State.Steps["S01"].Status != mission.StepPassed || r.State.Steps["S02"].Status != mission.StepPending || r.State.Current != "S02" {
			t.Fatalf("steps %+v, current %s", r.State.Steps, r.State.Current)
		}
		c := claimTest(t, s, h)
		result(t, s, c, "done\n")
		_, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
		must(t, e)
		syncOnce(t, s)
		if r = load(t, s, h); c.Step.ID != "S02" || r.State.Status != mission.StatusSucceeded || !closed(tk, "") || !closed(tk, "S03") {
			t.Fatalf("ran %s, mission %s %+v", c.Step.ID, r.State.Status, r.State.Steps)
		}
	})
}

func TestAnIssueClosedByHandKeepsItsStepsClosed(t *testing.T) {
	onEachTracker(t, func(t *testing.T, s *app, tr liveTracker, closed func(mission.Ticket, string) bool) {
		tk, h := threeSteps(t, s, tr)
		for _, key := range []string{"S01", "S02", ""} {
			must(t, tr.Close(tk, key, missions.Completed))
		}
		syncOnce(t, s)
		syncOnce(t, s)
		r := load(t, s, h)
		if r.State.Status != mission.StatusSucceeded || !r.State.Passed("S01") || !r.State.Passed("S02") || r.State.Passed("S03") {
			t.Fatalf("mission %s %+v", r.State.Status, r.State.Steps)
		}
		if !closed(tk, "") || !closed(tk, "S01") || !closed(tk, "S02") || closed(tk, "S03") {
			t.Fatal("the tracker no longer shows what was closed by hand")
		}
	})
}

func TestStartingOverReopensWhatTheMissionClosed(t *testing.T) {
	onEachTracker(t, func(t *testing.T, s *app, tr liveTracker, closed func(mission.Ticket, string) bool) {
		tk, h := threeSteps(t, s, tr)
		must(t, tr.Close(tk, "S01", missions.Completed))
		syncOnce(t, s)
		_, e := s.Store.Update(h, "test", func(r *mission.Record) error {
			ss := r.State.Steps["S01"]
			ss.Status = mission.StepPending
			r.State.Steps["S01"] = ss
			r.State.Outbox = append(r.State.Outbox, mission.PendingSync{ID: "start-over", Kind: "update"})
			return nil
		})
		must(t, e)
		must(t, s.push(h))
		if closed(tk, "S01") {
			t.Fatal("a step the mission has to run again stayed closed")
		}
	})
}

func TestAFinishedMissionLeavesItsTicketAlone(t *testing.T) {
	onEachTracker(t, func(t *testing.T, s *app, tr liveTracker, closed func(mission.Ticket, string) bool) {
		tk, h := threeSteps(t, s, tr)
		must(t, tr.Close(tk, "", missions.Completed))
		syncOnce(t, s)
		if got := load(t, s, h).State.Status; got != mission.StatusSucceeded {
			t.Fatalf("mission is %s", got)
		}
		must(t, tr.Edit(tk, "", "", "Only what the audit needs."))
		must(t, tr.Edit(tk, "S03", "", "Left out."))
		must(t, tr.Close(tk, "S03", missions.NotPlanned))
		notes := len(tr.Notes(tk, ""))
		syncOnce(t, s)
		syncOnce(t, s)
		repos, e := s.Store.Repos()
		must(t, e)
		specs, e := specsFor(repos[0])
		must(t, e)
		snap, e := specs.Fetch(t.Context(), tk, time.Time{})
		must(t, e)
		dropped, _ := snap.Item("S03")
		if !strings.Contains(snap.Spec.Mission.Goal+snap.Spec.Mission.Body, "Only what the audit needs.") || !dropped.Closed || dropped.Reason != missions.NotPlanned {
			t.Fatalf("the ticket was rewritten: %+v, S03 %+v", snap.Spec, dropped)
		}
		if got := tr.Notes(tk, ""); len(got) != notes {
			t.Fatalf("notes %q", got)
		}
	})
}

func TestARefusedEditIsPutBackOnce(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	lin.Rewrite = func(text string) string { return strings.ReplaceAll(text, "- ", "* ") }
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "work", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
	must(t, e)
	tk := lin.Open("Ship it", "")
	must(t, lin.AddItem(tk, "S01 · Draw it", "- one\n- two"))
	syncOnce(t, s)
	claimTest(t, s, research(t, s, handles(t, s)[0]))
	syncOnce(t, s)
	must(t, lin.Edit(tk, "S01", "", "Something else."))
	syncOnce(t, s)
	if got := lin.Text(t, tk, "S01"); !strings.Contains(got, "* one") {
		t.Fatalf("a running step kept the edit: %q", got)
	}
	writes, notes := lin.Ops("MissionIssueUpdate"), len(lin.Notes(tk, ""))
	syncOnce(t, s)
	syncOnce(t, s)
	if lin.Ops("MissionIssueUpdate") != writes || len(lin.Notes(tk, "")) != notes {
		t.Fatalf("%d more writes, notes %q", lin.Ops("MissionIssueUpdate")-writes, lin.Notes(tk, ""))
	}
}

func writes(lin *linearfake.Server) int {
	n := 0
	for _, op := range []string{"MissionIssueCreate", "MissionIssueUpdate", "MissionCommentCreate", "MissionCommentUpdate", "Label"} {
		n += lin.Ops(op)
	}
	return n
}

func TestAReadOnlyRepoNeverWritesToItsTracker(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	t.Setenv("MISSION_TRACKER_OWNER_ACTOR", "general")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	add := func(flags ...string) {
		t.Helper()
		_, e := generalCLI(t, s, append([]string{"repo", "add", "work", "--checkout", t.TempDir()}, flags...)...)
		must(t, e)
	}
	linear := []string{"--tracker", "linear", "--linear-team", linearfake.TeamKey}
	add(linear...)
	tk := lin.Open("Ship it", "Before.")
	must(t, lin.AddItem(tk, "S01 · Draw it", "One."))
	must(t, lin.AddItem(tk, "S02 · Build it", "Two."))
	syncOnce(t, s)
	h := research(t, s, handles(t, s)[0])
	syncOnce(t, s)
	before := writes(lin)
	if before == 0 {
		t.Fatal("a linked repo should have written to its ticket")
	}
	add("--read-only", "yes")
	add(linear...)
	add()

	must(t, lin.Edit(tk, "", "", "After."))
	other := lin.Open("Draw the map", "")
	must(t, lin.AddItem(other, "No number", "Do it."))
	broken := lin.Open("Broken", "")
	must(t, lin.AddItem(broken, "S01 · Check it", "## Checks\n- `no-such-check`\n"))
	syncOnce(t, s)
	if r := load(t, s, h); r.Mission.Goal != "After." {
		t.Fatalf("the edit did not arrive: %+v", r.Mission)
	}
	if got := handles(t, s); len(got) != 2 {
		t.Fatalf("missions %v", got)
	}
	c := claimTest(t, s, h)
	must(t, lin.Edit(tk, "S01", "", "Something else."))
	syncOnce(t, s)
	syncOnce(t, s)
	if got := lin.Text(t, tk, "S01"); !strings.Contains(got, "Something else.") {
		t.Fatalf("the edit was put back: %q", got)
	}
	result(t, s, c, "done\n")
	_, e = s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	must(t, lin.Close(tk, "", missions.Completed))
	syncOnce(t, s)
	r := load(t, s, h)
	if r.State.Status != mission.StatusSucceeded || len(r.State.Outbox) != 0 || r.State.Ticket == nil || r.State.Ticket.ID != tk.ID {
		t.Fatalf("state %+v", r.State)
	}
	if n := writes(lin) - before; n != 0 {
		t.Fatalf("%d writes to a read-only tracker", n)
	}
}

func TestWritesWaitForAProgramThatHasALogin(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey)
	must(t, e)
	b, e := openBus(t.Context())
	must(t, e)
	defer b.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	must(t, b.SetSyncCursor(t.Context(), trackerSystem, trackerTried, now))
	general(t, s, "define", "dotfiles/tracked", "--file", testBrief(t, trackedBrief))

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	followTrackers(ctx, t.TempDir(), b, 10*time.Millisecond, false, func(context.Context, error) {})
	if tried, e := b.SyncCursor(t.Context(), trackerSystem, trackerTried); e != nil || tried != now {
		t.Fatalf("holotable took the server's turn: %s, %v", tried, e)
	}
	q, e := s.Store.Queue.Outbox(t.Context(), "dotfiles/tracked")
	must(t, e)
	if len(q) == 0 || q[0].Error != "" || q[0].Tries != 0 || q[0].NextAt.After(time.Now()) {
		t.Fatalf("the write is not simply waiting: %+v", q)
	}

	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	syncOnce(t, s)
	if q, e = s.Store.Queue.Outbox(t.Context(), "dotfiles/tracked"); e != nil || len(q) != 0 {
		t.Fatalf("a program with a login left %+v, %v", q, e)
	}
}
