package main

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func mergingMission(t *testing.T, s *app, gh *githubfake.Server, h string, number int) {
	t.Helper()
	gh.OpenPull(number, "Tracked")
	setState(t, s, h, func(r *mission.Record) {
		for _, st := range r.Mission.Steps {
			ss := r.State.Steps[st.ID]
			ss.Status = mission.StepPassed
			r.State.Steps[st.ID] = ss
		}
		for _, cp := range r.Mission.Checkpoints {
			r.State.Checkpoints[cp.ID] = mission.CheckState{Status: mission.CheckpointAccepted}
		}
	})
	setRunning(t, s, h)
	setState(t, s, h, func(r *mission.Record) {
		r.State.Status = mission.StatusMerging
		r.State.Merge = &mission.Merge{Since: mission.Now()}
		r.State.PullRequest = &mission.PullRequest{URL: gh.PullURL(number), Number: number, Branch: "mission/tracked", Base: "main", At: mission.Now()}
	})
}

func clean(p *githubfake.Pull) {
	yes := true
	p.Mergeable, p.Checks = &yes, map[string]string{"CI result": "success"}
}

func TestAMergingMissionWakesItsCaptainOncePerTrouble(t *testing.T) {
	no := false
	for name, c := range map[string]struct {
		before func(*githubfake.Pull)
		change func(*githubfake.Pull)
		want   string
		waits  string
	}{
		"conflicts": {clean, func(p *githubfake.Pull) { p.Mergeable = &no }, "conflicts with main", "conflicts with main"},
		"failed check": {clean, func(p *githubfake.Pull) { p.Checks["Go tests"] = "failure" }, "These checks failed: Go tests",
			"a check failed"},
		"failed status": {clean, func(p *githubfake.Pull) { p.Statuses = map[string]string{"deploy": "failure"} }, "These checks failed: deploy",
			"a check failed"},
		"requested changes": {clean, func(p *githubfake.Pull) {
			p.Reviews = []githubfake.Review{{Login: "reviewer", State: "CHANGES_REQUESTED", Commit: p.Head}}
		}, "reviewer requested changes", "changes requested"},
		"left the merge queue": {func(p *githubfake.Pull) { clean(p); p.Labels = []string{"queue"} },
			func(p *githubfake.Pull) { p.Labels = nil }, "left the merge queue", "left the merge queue"},
		"closed": {clean, func(p *githubfake.Pull) { p.State = "closed" }, "closed without merging", "the pull request was closed"},
	} {
		t.Run(name, func(t *testing.T) {
			s, gh, h := trackedFixture(t)
			mergingMission(t, s, gh, h, 1301)
			gh.ChangePull(1301, c.before)
			syncOnce(t, s)
			if got := missionEvents(t, s, h, "pull-request-trouble"); len(got) != 0 {
				t.Fatalf("a healthy pull request woke the captain: %+v", got)
			}
			gh.ChangePull(1301, c.change)
			syncOnce(t, s)
			syncOnce(t, s)
			got := missionEvents(t, s, h, "pull-request-trouble")
			if len(got) != 1 || !strings.Contains(got[0].Text, c.want) || !strings.Contains(got[0].Text, gh.PullURL(1301)) {
				t.Fatalf("trouble posts: %+v", got)
			}
			r := load(t, s, h)
			captain, e := ledger.Actor(ledger.CaptainName(r))
			must(t, e)
			if len(got[0].Mentions) != 1 || got[0].Mentions[0] != captain || got[0].Author == captain {
				t.Fatalf("the captain is not woken: %+v", got[0])
			}
			if r.State.Status != mission.StatusMerging || r.MergeWait() != c.waits {
				t.Fatalf("%s waits for %q", r.State.Status, r.MergeWait())
			}
			if name == "closed" {
				return
			}
			gh.ChangePull(1301, func(p *githubfake.Pull) {
				p.Head = "head-2"
				for i := range p.Reviews {
					p.Reviews[i].Commit = p.Head
				}
				if name == "left the merge queue" {
					p.Labels = []string{"queue"}
				}
			})
			syncOnce(t, s)
			gh.ChangePull(1301, c.change)
			syncOnce(t, s)
			if got := missionEvents(t, s, h, "pull-request-trouble"); len(got) != 2 {
				t.Fatalf("after a new push there are %d posts", len(got))
			}
		})
	}
}

func TestAnUnansweredQuestionDoesNotHideThePullRequest(t *testing.T) {
	s, gh, h := trackedFixture(t)
	mergingMission(t, s, gh, h, 1307)
	gh.ChangePull(1307, clean)
	setState(t, s, h, func(r *mission.Record) { r.State.Status, r.State.Question = mission.StatusWaiting, "Please merge it" })
	syncOnce(t, s)
	no := false
	gh.ChangePull(1307, func(p *githubfake.Pull) { p.Mergeable = &no })
	syncOnce(t, s)
	syncOnce(t, s)
	r := load(t, s, h)
	if got := missionEvents(t, s, h, "pull-request-trouble"); len(got) != 1 || r.State.Status != mission.StatusWaiting || r.MergeWait() != "conflicts with main" {
		t.Fatalf("%s %q, posts %+v", r.State.Status, r.MergeWait(), got)
	}
	gh.MergePull(1307)
	syncOnce(t, s)
	if r = load(t, s, h); r.State.Status != mission.StatusSucceeded {
		t.Fatalf("after the merge: %s", r.State.Status)
	}
}

func TestUnknownAndRunningWakeNobody(t *testing.T) {
	s, gh, h := trackedFixture(t)
	mergingMission(t, s, gh, h, 1302)
	gh.ChangePull(1302, func(p *githubfake.Pull) { p.Checks = map[string]string{"CI result": ""} })
	syncOnce(t, s)
	syncOnce(t, s)
	r := load(t, s, h)
	if got := missionEvents(t, s, h, "pull-request-trouble"); len(got) != 0 || r.MergeWait() != "checks running" {
		t.Fatalf("waits for %q, posts %+v", r.MergeWait(), got)
	}
	if n := gh.Requests("GET pull"); n != 2 {
		t.Fatalf("two passes read the pull request %d times", n)
	}
	gh.ChangePull(1302, func(p *githubfake.Pull) { clean(p); p.Labels = []string{"queue"} })
	syncOnce(t, s)
	if got := load(t, s, h).MergeWait(); got != "in the merge queue" {
		t.Fatalf("waits for %q", got)
	}
}

func TestAMergedPullRequestEndsTheMissionAndClosesItsIssue(t *testing.T) {
	s, gh, h := trackedFixture(t)
	waiting := addTarget(t, s, "waits-for-merge")
	mergingMission(t, s, gh, h, 1303)
	parkMission(t, s, waiting, h)
	syncOnce(t, s)
	ticket := *load(t, s, h).State.Ticket
	it := issueFor(t, gh, ticket, "")
	if it.State != "open" || !strings.Contains(strings.Join(it.Labels, " "), "state:merging") {
		t.Fatalf("while merging the issue is %s %v", it.State, it.Labels)
	}
	requireParked(t, s, waiting)

	gh.MergePull(1303)
	syncOnce(t, s)
	r := load(t, s, h)
	if r.State.Status != mission.StatusSucceeded || !strings.Contains(r.State.CloseNote, "#1303 merged") {
		t.Fatalf("after the merge: %s %q", r.State.Status, r.State.CloseNote)
	}
	if got := missionEvents(t, s, h, "succeeded"); len(got) != 1 || !strings.Contains(got[0].Text, "#1303 merged") {
		t.Fatalf("success posts: %+v", got)
	}
	syncOnce(t, s)
	if it = issueFor(t, gh, ticket, ""); it.State != "closed" || it.StateReason != "completed" {
		t.Fatalf("after the merge the issue is %s %s", it.State, it.StateReason)
	}
	requireRunning(t, s, waiting)
}

func TestOneFailedLookDoesNotStopTheNext(t *testing.T) {
	s, gh, h := trackedFixture(t)
	other := addTarget(t, s, "another-merge")
	mergingMission(t, s, gh, h, 1304)
	mergingMission(t, s, gh, other, 1305)
	no := false
	for _, n := range []int{1304, 1305} {
		gh.ChangePull(n, func(p *githubfake.Pull) { p.Head = p.Title + string(rune('a'+n-1304)); p.Mergeable = &no })
	}
	gh.FailNext("GET pull", 1)
	if _, e := generalCLI(t, s, "tracker", "sync", "--once", "--as", "general"); e == nil {
		t.Fatal("the failed read was not reported")
	}
	count := func() (n int) {
		for _, m := range []string{h, other} {
			n += len(missionEvents(t, s, m, "pull-request-trouble"))
		}
		return n
	}
	if count() != 1 {
		t.Fatalf("%d missions were told after one failed read", count())
	}
	syncOnce(t, s)
	if count() != 2 {
		t.Fatalf("the next pass told %d missions", count())
	}
}

func TestClosingTheIssueByHandEndsAMergingMission(t *testing.T) {
	s, gh, h := trackedFixture(t)
	mergingMission(t, s, gh, h, 1306)
	syncOnce(t, s)
	must(t, gh.Close(*load(t, s, h).State.Ticket, "", "completed"))
	syncOnce(t, s)
	if r := load(t, s, h); r.State.Status != mission.StatusSucceeded {
		t.Fatalf("the mission is %s", r.State.Status)
	}
}
