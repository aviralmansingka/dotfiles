package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func TestAdvisoryCheckFailsWithoutBlockingRecord(t *testing.T) {
	s, h, _ := recordFixture(t, "advisory:cmd:false", "cmd:true")
	out, e := s.complete(h, "S01", completeReq{Evidence: []string{"abc1234"}, Note: "Built", Cwd: "", Actor: "owner"})
	must(t, e)
	if out.Status != "succeeded" || out.Checks != "nonempty-artifact: passed, cmd:true: passed; advisory: advisory:cmd:false: failed" {
		t.Fatalf("advisory record: %+v", out)
	}
	r, e := s.load(h)
	must(t, e)
	a, _ := mission.FindAttempt(&r.State, out.Attempt)
	if res := a.Verifications[0].Results[1]; res.Verdict != "failed" || len(res.Evidence) == 0 {
		t.Fatalf("advisory verdict or log not recorded: %+v", res)
	}
}

func TestAdvisoryCheckFailsWithoutBlockingFinish(t *testing.T) {
	s, h := fixture(t)
	r, e := s.load(h)
	must(t, e)
	st := r.Mission.Steps[0]
	st.Checks = []string{"advisory:cmd:no-such-tool-xyz"}
	_, e = s.editStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "work")
	r, e = s.finish(h, c.Attempt.ID, false, "done")
	must(t, e)
	if r.State.Steps["S01"].Status != "passed" {
		t.Fatalf("advisory check blocked finish: %+v", r.State)
	}
}

func TestMissingRequiredToolIsInconclusiveAndBlocks(t *testing.T) {
	s, h, _ := recordFixture(t, "cmd:no-such-tool-xyz tapes/x.tape")
	out, e := s.complete(h, "S01", completeReq{Evidence: []string{"abc1234"}, Note: "Built", Cwd: "", Actor: "owner"})
	wantCode(t, e, "checks_failed")
	failure := e
	r, e := s.load(h)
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

func TestAdvisoryPrefixAcceptedByStepEditAndNewFrom(t *testing.T) {
	s, h := fixture(t)
	for name, ok := range map[string]bool{"advisory:cmd:vhs tapes/x.tape": true, "advisory:go-test": true, "advisory:": false, "advisory:bogus": false, "advisory:advisory:go-test": false} {
		if mission.KnownCheck(name) != ok {
			t.Fatalf("KnownCheck(%q) != %v", name, ok)
		}
	}
	args, e := platform.ParseArgs([]string{"step", "edit", h, "S01", "--checks", "advisory:cmd:cd go/mission && vhs tapes/x.tape"})
	must(t, e)
	v, e := cmdStep(args, s)
	must(t, e)
	if got := mission.StepChecks(v.(mission.Record).Mission.Steps[0]); got[1] != "advisory:cmd:cd go/mission && vhs tapes/x.tape" {
		t.Fatalf("step edit checks: %v", got)
	}

	brief := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(brief, []byte("---\ntitle: Tapes\ngoal: Record tapes\nkind: research\nsteps:\n  - title: Tape\n    checks:\n      - advisory:cmd:vhs tapes/x.tape\n---\nBody\n"), 0600))
	args, e = platform.ParseArgs([]string{"new", "dotfiles/tapes", "--from", brief})
	must(t, e)
	m, e := missionFromArgs(args)
	must(t, e)
	if got := mission.StepChecks(m.Steps[0]); got[1] != "advisory:cmd:vhs tapes/x.tape" {
		t.Fatalf("new --from checks: %v", got)
	}
}

func TestHelpListsCompleteAndClaims(t *testing.T) {
	for _, want := range []string{"mission complete REPO/SLUG STEP [--evidence REF]...", "--take", "advisory:", "MISSION_TOKEN are accepted and ignored"} {
		if !strings.Contains(help, want) {
			t.Fatalf("help misses %q", want)
		}
	}
}
