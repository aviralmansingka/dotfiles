package verify

import (
	"os/exec"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestPiRunCompletesOnPassingChecksAndKeepsItsWorktree(t *testing.T) {
	s, h, p := piFixture(t)
	c, e := s.Attach(h, p)
	must(t, e)
	_, e = s.Hook(h, c.Attempt.ID, mission.Event{ID: "end-1", Type: "agent-settled", SessionID: p.SessionID, Quiescent: true})
	must(t, e)
	_, e = s.Finish(h, c.Attempt.ID, false, "ready")
	wantCode(t, e, "missing_artifact")
	result(t, s, c, "Step result and evidence")
	r, e := s.Finish(h, c.Attempt.ID, false, "ready")
	must(t, e)
	a := r.State.Attempts[0]
	if a.Status != "succeeded" || a.Harness != "pi" || r.State.Pending != "C01" {
		t.Fatalf("invalid completion or checkpoint: %+v", a)
	}
	if a.Transcript == "" {
		t.Fatal("transcript not preserved")
	}
	_, e = s.Attach(h, p)
	wantCode(t, e, "review_pending")
	r, e = s.checkpoint(h, "C01", "accept", "Reviewed", "aviral", r.State.Revision)
	must(t, e)
	next, e := s.Attach(h, p)
	must(t, e)
	if next.Step.ID != "S02" || next.Attempt.Cwd != c.Attempt.Cwd || next.Attempt.ID == c.Attempt.ID {
		t.Fatal("step lost durable workspace/owner")
	}
}

func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}
