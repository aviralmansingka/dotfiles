package main

import (
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

func TestFailEndsTheRunAndCannotBeUpgraded(t *testing.T) {
	s, h := fixture(t)
	var c mission.Claim
	var r mission.Record
	for n := 1; n <= 3; n++ {
		var e error
		c, e = s.claims().Claim(h, "", claims.RunSpec{Actor: "worker"})
		must(t, e)
		r, e = s.verifier().Fail(h, "S01", c.Attempt.ID, "Cannot satisfy the request", nil)
		must(t, e)
		if n < 3 && (r.State.Active != "" || r.State.Steps["S01"].Status != "pending" || r.State.Steps["S01"].Attempts != n || r.State.Status != mission.StatusRunning) {
			t.Fatalf("a failed attempt with attempts left returns the step: %+v", r.State)
		}
	}
	if r.State.Active != "" || r.State.Steps["S01"].Status != "failed" || r.State.Status != "failed" {
		t.Fatalf("fail on the last attempt must end the run and fail the step: %+v", r.State)
	}
	_, e := s.verifier().Finish(h, c.Attempt.ID, false, "process exited zero")
	wantCode(t, e, "claim_lost")
	_, e = s.runs().Retry(h, "S01", "general", "try again")
	wantCode(t, e, "attempts_spent")
	_, e = s.claims().Claim(h, "S01", claims.RunSpec{Actor: "worker"})
	wantCode(t, e, "invalid_move")
	crew := stubCrew(t)
	general(t, s, "reopen", h)
	crew.waitCalls(t, "pi", 1)
	_, e = s.claims().Claim(h, "S01", claims.RunSpec{Actor: "worker"})
	must(t, e)
}
