package missions

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestAdvisoryCheckFailsWithoutBlockingRecord(t *testing.T) {
	s, h, _ := recordFixture(t, "advisory:cmd:false", "cmd:true")
	out, e := s.Complete(h, "S01", CompleteReq{Evidence: []string{"abc1234"}, Note: "Built", Cwd: "", Actor: "owner"})
	must(t, e)
	if out.Status != "succeeded" || out.Checks != "nonempty-artifact: passed, cmd:true: passed; advisory: advisory:cmd:false: failed" {
		t.Fatalf("advisory record: %+v", out)
	}
	r, e := s.Load(h)
	must(t, e)
	a, _ := mission.FindAttempt(&r.State, out.Attempt)
	if res := a.Verifications[0].Results[1]; res.Verdict != "failed" || len(res.Evidence) == 0 {
		t.Fatalf("advisory verdict or log not recorded: %+v", res)
	}
}

func TestAdvisoryCheckFailsWithoutBlockingFinish(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	st := r.Mission.Steps[0]
	st.Checks = []string{"advisory:cmd:no-such-tool-xyz"}
	_, e = s.editStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "work")
	r, e = s.Finish(h, c.Attempt.ID, false, "done")
	must(t, e)
	if r.State.Steps["S01"].Status != "passed" {
		t.Fatalf("advisory check blocked finish: %+v", r.State)
	}
}

func TestMissingRequiredToolIsInconclusiveAndBlocks(t *testing.T) {
	s, h, _ := recordFixture(t, "cmd:no-such-tool-xyz tapes/x.tape")
	out, e := s.Complete(h, "S01", CompleteReq{Evidence: []string{"abc1234"}, Note: "Built", Cwd: "", Actor: "owner"})
	wantCode(t, e, "checks_failed")
	failure := e
	r, e := s.Load(h)
	must(t, e)
	a, _ := mission.FindAttempt(&r.State, out.Attempt)
	res := a.Verifications[0].Results[1]
	if a.Status != "running" || res.Verdict != "inconclusive" || !strings.Contains(res.Summary, "no-such-tool-xyz not found") {
		t.Fatalf("missing tool: %+v", res)
	}
	if !strings.Contains(failure.Error(), "required tool no-such-tool-xyz not found") || !strings.Contains(out.Checks, "required tool no-such-tool-xyz not found") {
		t.Fatalf("top-level error and checks line must name the tool: %v / %s", failure, out.Checks)
	}
}
