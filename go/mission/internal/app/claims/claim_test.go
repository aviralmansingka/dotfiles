package claims

import (
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func claimState(t *testing.T, s *testApp, h, run string) string {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, run)
	must(t, e)
	v, e := s.ClaimOf(*a)
	must(t, e)
	return v.State
}

func beatAt(t *testing.T, s *testApp, run string, ago time.Duration) {
	t.Helper()
	must(t, s.Beats.Beat(run, time.Now().Add(-ago)))
}

func TestClaimIsLiveWhileItBeatsAndStaleOnceItStops(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	if got := claimState(t, s, h, c.Attempt.ID); got != ClaimUnknown {
		t.Fatalf("a claim that never beat is %s", got)
	}
	must(t, s.Beat(h, c.Attempt.ID))
	if got := claimState(t, s, h, c.Attempt.ID); got != ClaimLive {
		t.Fatalf("a beating claim is %s", got)
	}
	beatAt(t, s, c.Attempt.ID, 3*time.Minute)
	if got := claimState(t, s, h, c.Attempt.ID); got != ClaimStale {
		t.Fatalf("a claim whose beats stopped is %s", got)
	}
	r, e := s.Load(h)
	must(t, e)
	if r.State.Active != c.Attempt.ID || r.State.Steps["S01"].Status != "running" {
		t.Fatal("a stale claim must never be freed on a timer")
	}
}

func TestLiveClaimIsRefusedNamingTheHolder(t *testing.T) {
	s, h := fixture(t)
	c, e := s.Claim(h, "S01", RunSpec{Actor: "scout", Harness: "claude"})
	must(t, e)
	must(t, s.Beat(h, c.Attempt.ID))
	_, e = s.Claim(h, "S01", RunSpec{Actor: "other", Take: true})
	wantCode(t, e, "claim_held")
	for _, want := range []string{c.Attempt.ID, "scout via claude", platformMachine(s), "mission open " + h + " S01"} {
		if !strings.Contains(e.Error(), want) {
			t.Fatalf("refusal must name %q: %v", want, e)
		}
	}
}

func platformMachine(s *testApp) string { return s.Host.Machine() }

func TestUnknownClaimNeedsTake(t *testing.T) {
	s, h := fixture(t)
	old := claimTest(t, s, h)
	_, e := s.Claim(h, "S01", RunSpec{Actor: "worker"})
	wantCode(t, e, "claim_unknown")
	if !strings.Contains(e.Error(), "--take") || !strings.Contains(e.Error(), old.Attempt.ID) {
		t.Fatalf("refusal must name the holder and --take: %v", e)
	}
	next, e := s.Claim(h, "S01", RunSpec{Actor: "worker", Take: true})
	must(t, e)
	r, e := s.Load(h)
	must(t, e)
	if a, _ := mission.FindAttempt(&r.State, old.Attempt.ID); a.TakenOverBy != next.Attempt.ID {
		t.Fatalf("takeover not recorded: %+v", a)
	}
}

func TestReleaseFreesTheStepAndFencesTheRun(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	r, e := s.Release(h, "S01", c.Attempt.ID, "")
	must(t, e)
	if r.State.Active != "" || r.State.Steps["S01"].Status != "pending" || r.State.Attempts[0].Status != ClaimReleased {
		t.Fatalf("release: %+v", r.State)
	}
	wantCode(t, s.Beat(h, c.Attempt.ID), "claim_lost")
	if _, e := s.Claim(h, "S01", RunSpec{Actor: "worker"}); e != nil {
		t.Fatalf("a released step is claimable without --take: %v", e)
	}
}
