package review

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func pendingFixture(t *testing.T) (*testApp, string, mission.Claim, mission.Record) {
	t.Helper()
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "First evidence\n")
	r, e := s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	return s, h, c, r
}

func TestDecisionNeedsNoRevision(t *testing.T) {
	s, h, c, _ := pendingFixture(t)
	for i := 0; i < 3; i++ {
		_, e := s.Hook(h, c.Attempt.ID, mission.Event{ID: mission.UID("event-"), Type: "tool-end", Tool: "bash"})
		must(t, e)
	}
	out, e := s.Decide(Request{Handle: h, Decision: "accept", Note: "Reviewed the evidence", Actor: "aviral"})
	must(t, e)
	if out.Record.State.Status != "running" || len(out.Record.State.Decisions) != 1 {
		t.Fatal("decision without a revision did not clear the review")
	}
}

func TestDecisionErrorListsEveryRequirement(t *testing.T) {
	s, h, _, r := pendingFixture(t)
	_, e := s.Decide(Request{Handle: h, ID: "C01", Decision: "accept", Actor: "aviral"})
	wantCode(t, e, "note_required")
	if !strings.Contains(e.Error(), "--note TEXT") || !strings.Contains(e.Error(), "mission accept "+h+" C01 --note") {
		t.Fatalf("one error did not list the requirement and the example: %v", e)
	}
	msg := requirementMessage(h, "C01", []string{"--note TEXT", "--actor NAME"})
	if !strings.Contains(msg, "--note TEXT") || !strings.Contains(msg, "--actor NAME") || !strings.Contains(msg, "mission accept") {
		t.Fatalf("combined requirement message is incomplete: %s", msg)
	}
	if r.State.Checkpoints["C01"].Status != "pending" {
		t.Fatal("refused decision changed the review")
	}
}

func TestShowEmitsRevisionPendingReviewNextCommand(t *testing.T) {
	_, h, _, r := pendingFixture(t)
	v := ledger.View(r)
	if v.Revision != r.State.Revision {
		t.Fatal("top-level revision does not mirror state.revision")
	}
	if v.PendingReview == nil || v.PendingReview.ID != "C01" || v.PendingReview.Question != "Proceed?" || v.PendingReview.Evidence != "artifacts/001/result.md" {
		t.Fatalf("pending_review mismatch: %+v", v.PendingReview)
	}
	if v.NextCommand == nil || !strings.HasPrefix(*v.NextCommand, "mission accept "+h+" C01 --note") {
		t.Fatalf("next_command mismatch: %v", v.NextCommand)
	}
}

func TestShowNextCommandNullWhenIdle(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	v := ledger.View(r)
	if v.Revision < 1 || v.PendingReview != nil || v.NextCommand != nil {
		t.Fatalf("idle mission view mismatch: %+v", v)
	}
}

func TestDecisionIdempotent(t *testing.T) {
	s, h, _, r := pendingFixture(t)
	req := Request{Handle: h, ID: "C01", Decision: "accept", Note: "Reviewed", Actor: "aviral"}
	out, e := s.Decide(req)
	must(t, e)
	if out.Already {
		t.Fatal("first decision reported as a repeat")
	}
	revision := out.Record.State.Revision
	before := len(out.Record.State.Decisions)
	again, e := s.Decide(req)
	must(t, e)
	if !again.Already || again.Record.State.Revision != revision {
		t.Fatalf("repeated decision changed the ledger: already=%v revision=%d", again.Already, again.Record.State.Revision)
	}
	after, e := s.Load(h)
	must(t, e)
	if len(after.State.Decisions) != before {
		t.Fatal("repeated decision appended a second entry")
	}
	_ = r
}

func TestListViewsCarryRevisionAndPendingReview(t *testing.T) {
	s, h, _, _ := pendingFixture(t)
	rows, e := s.ListViews()
	must(t, e)
	found := false
	for _, row := range rows {
		if row.Handle != h {
			continue
		}
		found = true
		if row.Revision < 1 || row.PendingReview == nil || row.PendingReview.ID != "C01" {
			t.Fatalf("list row missing derived fields: %+v", row)
		}
	}
	if !found {
		t.Fatal("fixture mission missing from list")
	}
}
