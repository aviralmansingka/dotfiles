package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/pulls"
)

const settleBrief = "---\ntitle: Target\ngoal: Target\nkind: research\nlabels: {attempts: 1, sorties: 1}\nsteps:\n- title: Inspect\n  labels: {harness: pi, model: tiny}\n---\nBrief\n"

func addTarget(t *testing.T, s *app, slug string) string {
	t.Helper()
	h := "dotfiles/" + slug
	general(t, s, "define", h, "--file", testBrief(t, settleBrief))
	return h
}

func setState(t *testing.T, s *app, h string, fn func(*mission.Record)) {
	t.Helper()
	_, e := s.Store.Update(h, "test", func(r *mission.Record) error {
		fn(r)
		return nil
	})
	must(t, e)
}

func parkMission(t *testing.T, s *app, h, target string) {
	t.Helper()
	setRunning(t, s, h)
	_, e := generalCLI(t, s, "park", h, "--on", target, "--note", "wait", "--as", "general")
	must(t, e)
}

func succeedWithPull(t *testing.T, s *app, gh *githubfake.Server, h string, number int) {
	t.Helper()
	setState(t, s, h, func(r *mission.Record) {
		r.State.Status = mission.StatusSucceeded
		r.State.PullRequest = &mission.PullRequest{URL: gh.PullURL(number), Number: number, Branch: "target-branch", Base: "main", At: mission.Now()}
	})
}

func requireParked(t *testing.T, s *app, h string) {
	t.Helper()
	r := load(t, s, h)
	if r.State.Status != mission.StatusParked || r.State.Parked == nil {
		t.Fatalf("%s is %s %+v, want parked", h, r.State.Status, r.State.Parked)
	}
}

func requireRunning(t *testing.T, s *app, h string) {
	t.Helper()
	r := load(t, s, h)
	if r.State.Status != mission.StatusRunning || r.State.Parked != nil {
		t.Fatalf("%s is %s %+v, want running", h, r.State.Status, r.State.Parked)
	}
}

func TestAParkedMissionWaitsForTheTargetPullRequest(t *testing.T) {
	s, gh, h := trackedFixture(t)
	target := addTarget(t, s, "wait-target")
	setRunning(t, s, target)
	parkMission(t, s, h, target)
	syncOnce(t, s)
	requireParked(t, s, h)

	setState(t, s, target, func(r *mission.Record) { r.State.Status = mission.StatusFailed })
	syncOnce(t, s)
	requireParked(t, s, h)

	gh.OpenPull(1201, "Target")
	succeedWithPull(t, s, gh, target, 1201)
	syncOnce(t, s)
	requireParked(t, s, h)
	if got := missionEvents(t, s, h, "unparked"); len(got) != 0 {
		t.Fatalf("an open pull request sent the mission on: %+v", got)
	}

	gh.MergePull(1201)
	syncOnce(t, s)
	requireRunning(t, s, h)
	events := missionEvents(t, s, h, "unparked")
	if len(events) != 1 || !strings.Contains(events[0].Text, "#1201 merged") {
		t.Fatalf("unpark event: %+v", events)
	}
	captain, e := ledger.Actor(ledger.CaptainName(load(t, s, h)))
	must(t, e)
	if len(events[0].Mentions) != 1 || events[0].Mentions[0] != captain || events[0].Author == captain {
		t.Fatalf("the unpark event must tag the captain from another actor: %+v", events[0])
	}
}

func TestAParkedMissionGoesOnWhenAPullRequestClosesOrAMissionIsCanceled(t *testing.T) {
	t.Run("pull request closed without merging", func(t *testing.T) {
		s, gh, h := trackedFixture(t)
		target := addTarget(t, s, "closed-target")
		gh.OpenPull(1202, "Target")
		succeedWithPull(t, s, gh, target, 1202)
		parkMission(t, s, h, target)
		gh.ClosePull(1202)
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, "#1202 was closed without merging") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
	t.Run("mission canceled", func(t *testing.T) {
		s, _, h := trackedFixture(t)
		target := addTarget(t, s, "canceled-target")
		setState(t, s, target, func(r *mission.Record) { r.State.Status = mission.StatusCanceled })
		parkMission(t, s, h, target)
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, target+" was canceled") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
}

func TestAParkedMissionGoesOnForPlainIssuesPullRequestsAndResearch(t *testing.T) {
	t.Run("plain issue closed", func(t *testing.T) {
		s, gh, h := trackedFixture(t)
		tk := gh.NewIssue("Plain issue", "Body")
		parkMission(t, s, h, "#"+tk.ID)
		syncOnce(t, s)
		requireParked(t, s, h)
		must(t, gh.Close(tk, "", "completed"))
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, "#"+tk.ID+" was closed") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
	t.Run("plain pull request merged", func(t *testing.T) {
		s, gh, h := trackedFixture(t)
		gh.OpenPull(1203, "Plain pull request")
		parkMission(t, s, h, gh.PullURL(1203))
		syncOnce(t, s)
		requireParked(t, s, h)
		gh.MergePull(1203)
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, "#1203 merged") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
	t.Run("plain pull request closed without merging", func(t *testing.T) {
		s, gh, h := trackedFixture(t)
		gh.OpenPull(1204, "Plain pull request")
		parkMission(t, s, h, gh.PullURL(1204))
		gh.ClosePull(1204)
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, "#1204 was closed without merging") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
	t.Run("research mission without a pull request", func(t *testing.T) {
		s, _, h := trackedFixture(t)
		target := addTarget(t, s, "research-target")
		setState(t, s, target, func(r *mission.Record) { r.State.Status = mission.StatusSucceeded })
		parkMission(t, s, h, target)
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, target+" succeeded") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
	t.Run("issue that belongs to a mission", func(t *testing.T) {
		s, gh, h := trackedFixture(t)
		target := addTarget(t, s, "ticket-target")
		tk := load(t, s, target).State.Ticket
		if tk == nil || tk.Tracker != "github" {
			t.Fatalf("target ticket: %+v", tk)
		}
		gh.OpenPull(1205, "Ticket target")
		succeedWithPull(t, s, gh, target, 1205)
		parkMission(t, s, h, "#"+tk.ID)
		syncOnce(t, s)
		requireParked(t, s, h)
		gh.MergePull(1205)
		syncOnce(t, s)
		requireRunning(t, s, h)
		events := missionEvents(t, s, h, "unparked")
		if len(events) != 1 || !strings.Contains(events[0].Text, "#1205 merged") {
			t.Fatalf("unpark event: %+v", events)
		}
	})
}

func TestAFailedReadLeavesTheMissionParkedAndDoesNotStopTheNext(t *testing.T) {
	s, gh, h := trackedFixture(t)
	a := addTarget(t, s, "target-a")
	gh.OpenPull(1210, "A")
	succeedWithPull(t, s, gh, a, 1210)
	b := addTarget(t, s, "target-b")
	setState(t, s, b, func(r *mission.Record) { r.State.Status = mission.StatusCanceled })
	other := "dotfiles/waiting-b"
	general(t, s, "define", other, "--file", testBrief(t, settleBrief))
	parkMission(t, s, h, a)
	parkMission(t, s, other, b)
	synced := gh.Open("Synced during failure", "Body")

	gh.FailNext("GET pull", 1)
	_, err := generalCLI(t, s, "tracker", "sync", "--once", "--as", "general")
	if err == nil || !strings.Contains(err.Error(), h) {
		t.Fatalf("sync error = %v, want a report for %s", err, h)
	}
	requireParked(t, s, h)
	requireRunning(t, s, other)
	if events := missionEvents(t, s, other, "unparked"); len(events) != 1 {
		t.Fatalf("the next mission did not go on: %+v", events)
	}
	if got := handles(t, s); !slices.Contains(got, "dotfiles/synced-during-failure-"+synced.ID) {
		t.Fatalf("the failed read held up the tracker sync: missions %v", got)
	}
}

func TestAStoppedMissionStaysStoppedUntilResumed(t *testing.T) {
	c := stubCrew(t)
	s, _, h := trackedFixture(t)
	c.inRex(t)
	target := addTarget(t, s, "stopped-target")
	parkMission(t, s, h, target)
	_, e := generalCLI(t, s, "stop", h, "--note", "pause", "--as", "general")
	must(t, e)
	setState(t, s, target, func(r *mission.Record) { r.State.Status = mission.StatusCanceled })
	syncOnce(t, s)
	if r := load(t, s, h); r.State.Status != mission.StatusStopped {
		t.Fatalf("a settled stopped mission became %s", r.State.Status)
	}
	if got := missionEvents(t, s, h, "unparked"); len(got) != 0 {
		t.Fatalf("a stopped mission sent an unpark event: %+v", got)
	}
	_, e = generalCLI(t, s, "resume", h, "--as", "general")
	must(t, e)
	if r := load(t, s, h); r.State.Status != mission.StatusParked {
		t.Fatalf("resume left %s, want parked", r.State.Status)
	}
	syncOnce(t, s)
	requireRunning(t, s, h)
	if got := missionEvents(t, s, h, "unparked"); len(got) != 1 {
		t.Fatalf("one pass after resume wrote %d unpark events", len(got))
	}
}

type blockingReads struct {
	inner   pulls.Reader
	ready   chan struct{}
	release chan struct{}
}

func (b blockingReads) Read(ctx context.Context, repo string, number int) (pulls.Item, error) {
	item, err := b.inner.Read(ctx, repo, number)
	b.ready <- struct{}{}
	<-b.release
	return item, err
}

func TestTwoPassesAtOnceWriteOneEvent(t *testing.T) {
	s, gh, h := trackedFixture(t)
	target := addTarget(t, s, "race-target")
	gh.OpenPull(1220, "Race")
	gh.MergePull(1220)
	succeedWithPull(t, s, gh, target, 1220)
	parkMission(t, s, h, target)
	s2, e := openApp(t, s.Store.Root())
	must(t, e)
	ready, release := make(chan struct{}, 2), make(chan struct{})
	reads := blockingReads{inner: s.pullsReader(), ready: ready, release: release}
	s.Pulls, s2.Pulls = reads, reads
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, a := range []*app{s, s2} {
		wg.Add(1)
		go func(i int, a *app) {
			defer wg.Done()
			b, err := openBus(context.Background())
			if err != nil {
				errs[i] = err
				return
			}
			defer b.Close()
			<-start
			_, errs[i] = a.refresh(context.Background(), b, false)
		}(i, a)
	}
	close(start)
	for range 2 {
		<-ready
	}
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
	}
	requireRunning(t, s, h)
	if events := missionEvents(t, s, h, "unparked"); len(events) != 1 {
		t.Fatalf("two passes wrote %d unpark events: %+v", len(events), events)
	}
}
