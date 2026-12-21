package main

import (
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

const trackedBrief = "---\ntitle: Ticket\ngoal: Test the tracker\nkind: research\nlabels: {attempts: 2, sorties: 1}\nsteps:\n- title: Build\n  labels: {harness: pi, model: tiny}\ncheckpoints:\n- {id: C01, after: S01, kind: human, question: 'Proceed?'}\n---\nBrief\n"

func trackedFixture(t *testing.T) (*app, *githubfake.Server, string) {
	t.Helper()
	t.Setenv("MISSION_ACTOR", "")
	gh := githubfake.New(t, "aviralmansingka/mission-sandbox")
	t.Setenv("MISSION_GITHUB_API_URL", gh.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	t.Setenv("MISSION_GITHUB_OWNER", "aviralmansingka")
	t.Setenv("MISSION_TRACKER_ACTORS", "aviralmansingka=general")
	t.Setenv("MISSION_TRACKER_OWNER_ACTOR", "general")
	for _, k := range []string{"MISSION_GITHUB_APP_ID", "MISSION_GITHUB_INSTALLATION_ID", "MISSION_GITHUB_APP_PRIVATE_KEY"} {
		t.Setenv(k, "")
	}
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "github", "--github-repo", gh.Repo)
	must(t, e)
	h := "dotfiles/tracked"
	general(t, s, "define", h, "--file", testBrief(t, trackedBrief))
	return s, gh, h
}

func syncOnce(t *testing.T, s *app) trackerPass {
	t.Helper()
	v, e := generalCLI(t, s, "tracker", "sync", "--once")
	must(t, e)
	return v.(trackerPass)
}

func issueFor(t *testing.T, gh *githubfake.Server, ticket mission.Ticket, key string) githubfake.Issue {
	t.Helper()
	n, _ := strconv.Atoi(ticket.ID)
	parent, ok := gh.Issue(n)
	if !ok {
		t.Fatalf("no issue %s", ticket.ID)
	}
	if key == "" {
		return parent
	}
	for _, sub := range parent.Subs {
		it, _ := gh.Issue(sub)
		if strings.HasPrefix(it.Title, key+" · ") {
			return it
		}
	}
	t.Fatalf("no sub-issue %s under #%d", key, n)
	return githubfake.Issue{}
}

func TestDefinePublishesTheMissionAsIssues(t *testing.T) {
	s, gh, h := trackedFixture(t)
	r := load(t, s, h)
	if r.State.Ticket == nil || r.State.Ticket.Tracker != "github" || len(r.State.Outbox) != 0 {
		t.Fatalf("define left ticket %+v and outbox %+v", r.State.Ticket, r.State.Outbox)
	}
	top := issueFor(t, gh, *r.State.Ticket, "")
	if top.Title != "Ticket" || !strings.Contains(top.Body, "## Goal\nTest the tracker") || !strings.Contains(top.Body, `"handle":"dotfiles/tracked"`) {
		t.Fatalf("mission issue %+v", top)
	}
	s01, c01 := issueFor(t, gh, *r.State.Ticket, "S01"), issueFor(t, gh, *r.State.Ticket, "C01")
	if !strings.Contains(strings.Join(s01.Labels, ","), "harness:pi") || !strings.Contains(c01.Body, "After: S01") {
		t.Fatalf("items %+v %+v", s01, c01)
	}
	if notes := gh.Notes(*r.State.Ticket, ""); len(notes) != 1 || !strings.Contains(notes[0], "**ready**") {
		t.Fatalf("status note %q", notes)
	}
}

func TestTrackerOutageQueuesAndSyncPublishes(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	gh := githubfake.New(t, "aviralmansingka/mission-sandbox")
	t.Setenv("MISSION_GITHUB_API_URL", gh.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir(), "--tracker", "github", "--github-repo", gh.Repo)
	must(t, e)
	gh.FailNext("POST issues", 1)
	general(t, s, "define", "dotfiles/tracked", "--file", testBrief(t, trackedBrief))
	r := load(t, s, "dotfiles/tracked")
	if r.State.Ticket != nil || len(r.State.Outbox) != 1 {
		t.Fatalf("an outage must queue the define: %+v %+v", r.State.Ticket, r.State.Outbox)
	}
	queued, e := s.Store.Queue.Outbox(t.Context(), "dotfiles/tracked")
	must(t, e)
	if len(queued) != 1 || !strings.Contains(queued[0].Error, "github") {
		t.Fatalf("queued %+v", queued)
	}
	must(t, s.Store.Queue.RetryOutbox(t.Context(), "dotfiles/tracked", queued[0].Event.ID, queued[0].NextAt.Add(-24*3600e9), queued[0].Error))
	if pass := syncOnce(t, s); pass.Pushed != 1 {
		t.Fatalf("sync pushed %d", pass.Pushed)
	}
	if r := load(t, s, "dotfiles/tracked"); r.State.Ticket == nil || len(r.State.Outbox) != 0 || gh.Count() != 3 {
		t.Fatalf("after sync: %+v %+v with %d issues", r.State.Ticket, r.State.Outbox, gh.Count())
	}
}

func TestWorkProjectsAndHumansDecideInTheTracker(t *testing.T) {
	s, gh, h := trackedFixture(t)
	c := claimTest(t, s, h)
	tk := *load(t, s, h).State.Ticket
	if s01 := issueFor(t, gh, tk, "S01"); strings.Join(s01.Labels, ",") != "harness:pi,mission-step,model:tiny,state:running" {
		t.Fatalf("claimed step labels %v", s01.Labels)
	}
	result(t, s, c, "First evidence\n")
	_, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	s01, c01 := issueFor(t, gh, tk, "S01"), issueFor(t, gh, tk, "C01")
	if s01.State != "closed" || c01.State != "open" || len(c01.Assignees) != 1 || c01.Assignees[0] != "aviralmansingka" {
		t.Fatalf("after finish S01=%s C01=%s %v", s01.State, c01.State, c01.Assignees)
	}
	if notes := gh.Notes(tk, "S01"); len(notes) != 1 || !strings.Contains(notes[0], "**"+c.Attempt.ID+"** · succeeded") {
		t.Fatalf("attempt note %q", notes)
	}
	must(t, gh.Comment(tk, "C01", "aviralmansingka", "/accept looks right"))
	must(t, gh.Comment(tk, "C01", "stranger", "/accept me too"))
	syncOnce(t, s)
	r := load(t, s, h)
	if cs := r.State.Checkpoints["C01"]; cs.Status != mission.CheckpointAccepted || cs.Note != "looks right" || len(r.State.Decisions) != 1 {
		t.Fatalf("C01 = %+v, decisions %+v", cs, r.State.Decisions)
	}
	if c01 := issueFor(t, gh, tk, "C01"); c01.State != "closed" || len(gh.Notes(tk, "C01")) != 1 {
		t.Fatalf("decided C01 = %+v notes %q", c01, gh.Notes(tk, "C01"))
	}
}

func TestTrackerEditsReachTheBusOrAreReverted(t *testing.T) {
	s, gh, h := trackedFixture(t)
	tk := *load(t, s, h).State.Ticket
	must(t, gh.AddItem(tk, "Ship it", "Merge the branch.\n\n## Checks\n- `nonempty-artifact`\n"))
	must(t, gh.Edit(tk, "", "", "## Goal\nTest the tracker, end to end\n\n## Brief\nBrief\n"))
	syncOnce(t, s)
	r := load(t, s, h)
	if len(r.Mission.Steps) != 2 || r.Mission.Steps[1].ID != "S02" || r.Mission.Steps[1].Instructions != "Merge the branch." || r.Mission.Goal != "Test the tracker, end to end" {
		t.Fatalf("bus spec %+v", r.Mission)
	}
	if issueFor(t, gh, tk, "S02").Title != "S02 · Ship it" {
		t.Fatal("the new step was not renamed with its ID")
	}
	c := claimTest(t, s, h)
	result(t, s, c, "done\n")
	_, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	general(t, s, "accept", h, "C01", "--note", "ok")
	merged := issueFor(t, gh, tk, "S01")
	must(t, gh.Edit(tk, "S01", "", "Rewrite history.\n"))
	syncOnce(t, s)
	if got := load(t, s, h).Mission.Steps[0].Instructions; got != "" {
		t.Fatalf("a merged step took a tracker edit: %q", got)
	}
	if after := issueFor(t, gh, tk, "S01"); strings.Contains(after.Body, "Rewrite history") || after.Number != merged.Number {
		t.Fatalf("the refused edit stayed in the tracker: %q", after.Body)
	}
	if notes := gh.Notes(tk, ""); !strings.Contains(strings.Join(notes, "\n"), "This edit was not applied") {
		t.Fatalf("no refusal note: %q", notes)
	}
	must(t, gh.Close(tk, "", missions.NotPlanned))
	syncOnce(t, s)
	if st := load(t, s, h).State.Status; st != mission.StatusCanceled {
		t.Fatalf("closing the issue as not planned left the mission %s", st)
	}
}
