package verify

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/domain/mission"
)

func TestReviewReopenRebindsEvidence(t *testing.T) {
	s, h, c, r := pendingFixture(t)
	result(t, s, c, "Fixed evidence\n")
	_, e := s.Decide(review.Request{Handle: h, ID: "C01", Decision: "accept", Note: "Reviewed", Actor: "aviral"})
	wantCode(t, e, "evidence_changed")
	if !strings.Contains(e.Error(), "mission accept "+h+" C01") {
		t.Fatalf("evidence error does not name the repair: %v", e)
	}
	reopened, e := s.reopen(h, "C01", "Refreshed after the worker fix")
	must(t, e)
	if reopened.State.Checkpoints["C01"].Hash == r.State.Checkpoints["C01"].Hash {
		t.Fatal("reopen did not rebind the evidence hash")
	}
	if reopened.State.Checkpoints["C01"].Status != "pending" {
		t.Fatal("reopen decided the review")
	}
	out, e := s.Decide(review.Request{Handle: h, ID: "C01", Decision: "accept", Note: "Reviewed", Actor: "aviral"})
	must(t, e)
	if out.Record.State.Status != "running" {
		t.Fatal("accept after reopen did not move the mission")
	}
}

func pendingFixture(t *testing.T) (*testApp, string, mission.Claim, mission.Record) {
	t.Helper()
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "First evidence\n")
	r, e := s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	return s, h, c, r
}
