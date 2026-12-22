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
	must(t, commands{s}.Redefine(h, m))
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

func TestTheServerFollowsTheTracker(t *testing.T) {
	s, gh := liveFixture(t)
	one := gh.Open("Already there", "One.")
	b, e := openBus(t.Context())
	must(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		followTrackers(ctx, t.TempDir(), b, 10*time.Millisecond, func(ctx context.Context, e error) {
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
