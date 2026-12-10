package main

import (
	"strings"
	"testing"
)

func TestReviewGateNamesTheDecision(t *testing.T) {
	s, h, _, _ := pendingFixture(t)
	_, e := s.claim(h, "", runSpec{Actor: "worker"})
	wantCode(t, e, "review_pending")
	if !strings.Contains(e.Error(), "mission accept "+h+" C01 --note") {
		t.Fatalf("gate error does not name the decision line: %v", e)
	}
}

func TestFinishRefusesWhileReviewPending(t *testing.T) {
	s, h, c, _ := pendingFixture(t)
	_, e := s.finish(h, missionAttemptID(), false, "")
	wantCode(t, e, "review_pending")
	if !strings.Contains(e.Error(), "mission accept "+h+" C01 --note") {
		t.Fatalf("finish error does not name the decision line: %v", e)
	}
	r, e := s.finish(h, c.Attempt.ID, false, "")
	must(t, e)
	if r.State.Checkpoints["C01"].Status != "pending" || r.State.Pending != "C01" {
		t.Fatal("settling the covering attempt changed the review")
	}
}

func TestStepEditAllowedWhileCheckpointPending(t *testing.T) {
	s, h, _, r := pendingFixture(t)
	st := r.Mission.Steps[1]
	st.Title = "Refined next step"
	r, e := s.editStep(h, "S02", st, r.State.Revision, false)
	must(t, e)
	if r.Mission.Steps[1].Title != st.Title || r.State.Pending != "C01" {
		t.Fatal("edit lost the checkpoint")
	}
}

func missionAttemptID() string { return "attempt-other" }
