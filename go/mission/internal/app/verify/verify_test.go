package verify

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func TestVerifyFailsUntilTheArtifactIsWritten(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	r, e := s.Verify(h, c.Attempt.ID)
	must(t, e)
	if s.Verified(r, *lastRun(t, r)) {
		t.Fatal("verified without an artifact")
	}
	result(t, s, c, "# Evidence\n\nThe suite reached the vault.\n")
	r, e = s.Verify(h, c.Attempt.ID)
	must(t, e)
	if !s.Verified(r, *lastRun(t, r)) {
		t.Fatalf("valid artifact not verified: %+v", lastVerification(t, r).Results)
	}
}

func TestVerifyRefusesStaleEvidence(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "{\"ok\":true}\n")
	r, e := s.Verify(h, c.Attempt.ID)
	must(t, e)
	a := lastRun(t, r)
	if !s.Verified(r, *a) {
		t.Fatal("valid artifact not verified")
	}
	result(t, s, c, "{\"ok\":false}\n")
	if s.Verified(r, *a) {
		t.Fatal("stale evidence still counts as verified")
	}
}

func TestVerifyRunsRegisteredChecksInOrder(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	view, e := s.step(h, "S01")
	must(t, e)
	st := view.Step
	st.Checks = []string{"json-valid", "nonempty-artifact"}
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "not json\n")
	r, e = s.Verify(h, c.Attempt.ID)
	must(t, e)
	res := lastVerification(t, r).Results
	verdict := map[string]mission.Verdict{}
	for _, c := range res {
		verdict[c.Check] = c.Verdict
	}
	if len(res) != 2 || verdict["json-valid"] != "failed" || verdict["nonempty-artifact"] != "passed" {
		t.Fatalf("unexpected results: %+v", res)
	}
}

func TestCmdCheckPresetAndNameRules(t *testing.T) {
	var entry *mission.CheckPreset
	for i := range mission.CheckCatalog() {
		if c := mission.CheckCatalog()[i]; c.Name == "cmd:<shell command>" {
			entry = &c
		}
	}
	if entry == nil {
		t.Fatalf("cmd preset missing from catalog: %+v", mission.CheckCatalog())
	}
	if entry.Version != "1" {
		t.Fatalf("cmd preset version = %q, want 1", entry.Version)
	}
	for _, want := range []string{"attempt checkout", "two-minute deadline"} {
		if !strings.Contains(entry.Description, want) {
			t.Fatalf("cmd preset description %q lacks %q", entry.Description, want)
		}
	}
	for name, want := range map[string]bool{
		"cmd:go version":      true,
		"cmd: mission checks": true,
		"cmd:":                false,
		"cmd:   ":             false,
		"arbitrary-shell":     false,
		"go-test":             true,
	} {
		if got := mission.KnownCheck(name); got != want {
			t.Fatalf("mission.KnownCheck(%q) = %v, want %v", name, got, want)
		}
	}

	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	view, e := s.step(h, "S01")
	must(t, e)
	st := view.Step
	st.Checks = []string{"cmd:go version"}
	r, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	if e != nil {
		t.Fatalf("cmd: check refused: %v", e)
	}
	if got := mission.StepChecks(r.Mission.Steps[0]); len(got) != 2 || got[1] != "cmd:go version" {
		t.Fatalf("stored checks = %v", got)
	}

	st = r.Mission.Steps[0]
	st.Checks = []string{"cmd:"}
	if r, e = s.Load(h); e != nil {
		t.Fatal(e)
	}
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	wantCode(t, e, "invalid_check")
	if e == nil || !strings.Contains(e.Error(), "cmd: prefix") {
		t.Fatalf("empty cmd body refusal = %v", e)
	}

	st.Checks = []string{"arbitrary-shell"}
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	wantCode(t, e, "invalid_check")
}

func commandCheckMission(check string) mission.Mission {
	return mission.Mission{
		Repo: "dotfiles", Slug: "cmd-check", Title: "Command check", Goal: "Prove the preset", Kind: "implementation",
		Steps: []mission.Step{{ID: "S01", Title: "Prove", Agent: "any", Output: "step-01.md", Checks: []string{check}}},
	}
}

func TestCommandCheck(t *testing.T) {
	if e := mission.Validate(commandCheckMission("cmd:exit 0")); e != nil {
		t.Fatalf("validateMission refused the name mission checks lists: %v", e)
	}

	t.Run("passed", func(t *testing.T) {
		s, h, dir := cmdCheckCheckout(t)
		c := cmdCheckStep(t, s, h, dir, "cmd:exit 0")
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		if len(res) != 2 {
			t.Fatalf("results = %+v", res)
		}
		wantCommandResult(t, s, r, res[1], "passed", "cmd:exit 0 passed")
		if !s.Verified(r, *lastRun(t, r)) {
			t.Fatal("a passed cmd: check did not verify")
		}
		a := *lastRun(t, r)
		st, ver := r.AttemptDefinition(a), lastVerification(t, r)
		if s.Subject(r, a, st).Hash != ver.SubjectHash {
			t.Fatal("subject moved between the check and its record")
		}
		must(t, os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("changed\n"), 0o600))
		if s.Subject(r, a, st).Hash == ver.SubjectHash {
			t.Fatal("cmd: subject ignored a change to the checkout")
		}
	})

	t.Run("failed", func(t *testing.T) {
		s, h, dir := cmdCheckCheckout(t)
		c := cmdCheckStep(t, s, h, dir, "cmd:exit 3", "cmd:exit 0")
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		if len(res) != 3 {
			t.Fatalf("results = %+v", res)
		}
		wantCommandResult(t, s, r, res[1], "failed", "cmd:exit 3 exited 3")
		if res[2].Verdict != "not_run" || res[2].Summary != "Earlier required check did not pass" {
			t.Fatalf("check after a failed cmd: ran: %+v", res[2])
		}
		if s.Verified(r, *lastRun(t, r)) {
			t.Fatal("a failed cmd: check still verified")
		}
	})

	t.Run("longer than a file name", func(t *testing.T) {
		s, h, dir := cmdCheckCheckout(t)
		long := "cmd:true " + strings.Repeat("x", 300)
		c := cmdCheckStep(t, s, h, dir, long+"1", long+"2")
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		wantCommandResult(t, s, r, res[1], "passed", long+"1 passed")
		wantCommandResult(t, s, r, res[2], "passed", long+"2 passed")
		if !s.Verified(r, *lastRun(t, r)) {
			t.Fatal("long cmd: checks that passed did not verify")
		}
	})

	t.Run("inconclusive at the deadline", func(t *testing.T) {
		if os.Getenv("MISSION_SLOW_CHECK") == "" {
			t.Skip("set MISSION_SLOW_CHECK=1 to wait out the two-minute deadline")
		}
		s, h, dir := cmdCheckCheckout(t)
		c := cmdCheckStep(t, s, h, dir, "cmd:sleep 130")
		start := time.Now()
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		if d := time.Since(start); d < 2*time.Minute {
			t.Fatalf("cmd:sleep 130 returned after %s, before the deadline", d)
		}
		res := lastVerification(t, r).Results
		wantCommandResult(t, s, r, res[1], "inconclusive", "cmd:sleep 130 exceeded the two-minute deadline")
		if s.Verified(r, *lastRun(t, r)) {
			t.Fatal("a timed-out cmd: check verified")
		}
	})
}

func wantCommandResult(t *testing.T, s *testApp, r mission.Record, res mission.CheckResult, verdict, summary string) {
	t.Helper()
	if string(res.Verdict) != verdict || res.Summary != summary {
		t.Fatalf("%s result = %s %q, want %s %q", res.Check, res.Verdict, res.Summary, verdict, summary)
	}
	rel, log := checkLog(t, s, r, res)
	a, v := lastRun(t, r), lastVerification(t, r)
	want := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "checks", v.ID, checkLogName(res.Check)))
	if rel != want {
		t.Fatalf("%s log path = %s, want %s", res.Check, rel, want)
	}
	if base := filepath.Base(rel); strings.ContainsAny(base, `:/ `) {
		t.Fatalf("%s log name is not one safe path component: %s", res.Check, rel)
	}
	for _, want := range []string{"check: " + res.Check, "verdict: " + verdict, "summary: " + summary} {
		if !strings.Contains(log, want) {
			t.Fatalf("%s log %s lacks %q:\n%s", res.Check, rel, want, log)
		}
	}
}

func cmdCheckCheckout(t *testing.T) (*testApp, string, string) {
	t.Helper()
	s, h := fixture(t)
	dir := t.TempDir()
	gitFixture(t, dir, "init", "-b", "main")
	must(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.test/cmdcheck\n\ngo 1.26\n"), 0o600))
	return s, h, dir
}

func cmdCheckStep(t *testing.T, s *testApp, h, dir string, checks ...string) mission.Claim {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	view, e := s.step(h, "S01")
	must(t, e)
	st := view.Step
	st.Checks = checks
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c, e := s.Claim(h, "", claims.RunSpec{Actor: "scout", SessionID: "session-test", Cwd: dir})
	must(t, e)
	result(t, s, c, "# Evidence\n\nThe command check ran.\n")
	return c
}

func checkLog(t *testing.T, s *testApp, r mission.Record, res mission.CheckResult) (string, string) {
	t.Helper()
	if len(res.Evidence) == 0 {
		t.Fatalf("%s recorded no evidence", res.Check)
	}
	rel := res.Evidence[0].Path
	p, e := s.path(r.Mission.Repo, r.Mission.Slug, rel)
	must(t, e)
	b, e := ledger.BoundedFile(p, 1<<20)
	must(t, e)
	return rel, string(b)
}

func TestCmdCheckCapturesCombinedOutput(t *testing.T) {
	s, h, dir := cmdCheckCheckout(t)
	must(t, os.WriteFile(filepath.Join(dir, "probe.sh"), []byte("#!/bin/sh\necho probe-stdout\necho probe-stderr >&2\n"), 0o755))
	c := cmdCheckStep(t, s, h, dir, "cmd:./probe.sh")
	r, e := s.Verify(h, c.Attempt.ID)
	must(t, e)
	res := lastVerification(t, r).Results
	if res[1].Verdict != "passed" {
		t.Fatalf("cmd:./probe.sh verdict = %s (%s)", res[1].Verdict, res[1].Summary)
	}
	rel, log := checkLog(t, s, r, res[1])
	for _, want := range []string{"probe-stdout", "probe-stderr"} {
		if !strings.Contains(log, want) {
			t.Fatalf("log %s lacks %q:\n%s", rel, want, log)
		}
	}
	if base := filepath.Base(rel); strings.ContainsAny(base, ":/") {
		t.Fatalf("cmd log name is not one path component: %s", rel)
	}
}

func TestCmdCheckTruncatesOutputAtOneMiB(t *testing.T) {
	s, h, dir := cmdCheckCheckout(t)
	c := cmdCheckStep(t, s, h, dir, "cmd:head -c 3000000 /dev/zero | tr '\\000' x")
	r, e := s.Verify(h, c.Attempt.ID)
	must(t, e)
	res := lastVerification(t, r).Results
	if res[1].Verdict != "passed" || !strings.Contains(res[1].Summary, "log truncated at 1 MiB") {
		t.Fatalf("noisy cmd result = %+v", res[1])
	}
	p, e := s.path(r.Mission.Repo, r.Mission.Slug, res[1].Evidence[0].Path)
	must(t, e)
	st, e := os.Stat(p)
	must(t, e)
	if st.Size() > 1<<20+512 {
		t.Fatalf("evidence log holds %d bytes, above the 1 MiB cap", st.Size())
	}
}

func lastVerification(t *testing.T, r mission.Record) mission.Verification {
	t.Helper()
	a := lastRun(t, r)
	if len(a.Verifications) == 0 {
		t.Fatal("no verification recorded")
	}
	return a.Verifications[len(a.Verifications)-1]
}

func lastRun(t *testing.T, r mission.Record) *mission.Attempt {
	t.Helper()
	a, e := mission.FindAttempt(&r.State, r.State.Active)
	if e != nil {
		t.Fatal(e)
	}
	return a
}

type fakeChecker struct {
	hash     string
	moved    string
	repoErr  error
	fpErr    error
	verdicts map[string]string
	errs     map[string]error
	logs     map[string]string
	runs     []string
}

func (f *fakeChecker) Fingerprint(_ mission.Attempt, _ mission.Step, snap mission.Snapshot) (mission.Snapshot, error) {
	if f.fpErr != nil {
		return snap, f.fpErr
	}
	snap.RepoErr = f.repoErr
	snap.Hash = f.hash
	if f.moved != "" && len(f.runs) > 0 {
		snap.Hash = f.moved
	}
	return snap, nil
}

func (f *fakeChecker) Run(name, _ string, _ mission.Snapshot) (mission.CheckResult, []byte, error) {
	f.runs = append(f.runs, name)
	if e := f.errs[name]; e != nil {
		return mission.CheckResult{Check: name, Version: "1"}, nil, e
	}
	return mission.CheckResult{Check: name, Version: "1", Verdict: mission.Verdict(f.verdicts[name]), Summary: name + " ran"}, []byte(f.logs[name]), nil
}

func fakeStepCheckout(t *testing.T, checks ...string) (*testApp, string, mission.Claim) {
	t.Helper()
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	view, e := s.step(h, "S01")
	must(t, e)
	st := view.Step
	st.Checks = checks
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "# Evidence\n\nThe port decided this.\n")
	return s, h, c
}

func TestCheckerPortDecidesTheVerdicts(t *testing.T) {
	t.Run("a check that did not pass blocks the ones after it", func(t *testing.T) {
		s, h, c := fakeStepCheckout(t, mission.CmdCheckPrefix+"false", mission.CheckGoTest)
		f := &fakeChecker{hash: "sha256:input", verdicts: map[string]string{mission.CmdCheckPrefix + "false": "failed", mission.CheckGoTest: "passed"}}
		s.Checks = f
		s.wire()
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		if len(res) != 3 {
			t.Fatalf("results = %+v", res)
		}
		if res[1].Verdict != "failed" || res[1].Summary != mission.CmdCheckPrefix+"false ran" {
			t.Fatalf("failed check recorded %q %q", res[1].Verdict, res[1].Summary)
		}
		if res[2].Verdict != "not_run" || res[2].Summary != mission.BlockedSummary {
			t.Fatalf("check after a failure = %+v", res[2])
		}
		if strings.Join(f.runs, ",") != mission.CmdCheckPrefix+"false" {
			t.Fatalf("the loop ran %v, want only the first process check", f.runs)
		}
		if s.Verified(r, *lastRun(t, r)) {
			t.Fatal("a blocked run verified")
		}
	})

	t.Run("a passed check becomes inconclusive when the input moved", func(t *testing.T) {
		s, h, c := fakeStepCheckout(t, mission.CmdCheckPrefix+"ok", mission.CheckGoTest)
		f := &fakeChecker{hash: "sha256:input", moved: "sha256:moved", verdicts: map[string]string{mission.CmdCheckPrefix + "ok": "passed", mission.CheckGoTest: "passed"}, logs: map[string]string{mission.CmdCheckPrefix + "ok": "ok output\n"}}
		s.Checks = f
		s.wire()
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		for _, i := range []int{1, 2} {
			if res[i].Verdict != "inconclusive" || res[i].Summary != "Checked input changed during verification; rerun checks" {
				t.Fatalf("%s after a moved input = %q %q", res[i].Check, res[i].Verdict, res[i].Summary)
			}
		}
		if s.Verified(r, *lastRun(t, r)) {
			t.Fatal("evidence from a moved input verified")
		}
	})

	t.Run("an unmoved input keeps the run and its evidence", func(t *testing.T) {
		s, h, c := fakeStepCheckout(t, mission.CmdCheckPrefix+"ok", mission.CheckGoTest)
		f := &fakeChecker{hash: "sha256:input", verdicts: map[string]string{mission.CmdCheckPrefix + "ok": "passed", mission.CheckGoTest: "passed"}, logs: map[string]string{mission.CmdCheckPrefix + "ok": "ok output\n", mission.CheckGoTest: "go output\n"}}
		s.Checks = f
		s.wire()
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		if strings.Join(f.runs, ",") != mission.CmdCheckPrefix+"ok,"+mission.CheckGoTest {
			t.Fatalf("the loop ran %v, want the declared order", f.runs)
		}
		if res[1].Verdict != "passed" || res[2].Verdict != "passed" {
			t.Fatalf("results = %+v", res)
		}
		rel, log := checkLog(t, s, r, res[1])
		for _, want := range []string{"check: " + mission.CmdCheckPrefix + "ok", "version: 1", "verdict: passed", "summary: " + mission.CmdCheckPrefix + "ok ran", "ok output"} {
			if !strings.Contains(log, want) {
				t.Fatalf("evidence log %s lacks %q:\n%s", rel, want, log)
			}
		}
		if !s.Verified(r, *lastRun(t, r)) {
			t.Fatal("a passed run over an unmoved input did not verify")
		}
	})

	t.Run("a checker that refuses a check records why", func(t *testing.T) {
		s, h, c := fakeStepCheckout(t, mission.CmdCheckPrefix+"boom")
		f := &fakeChecker{hash: "sha256:input", errs: map[string]error{mission.CmdCheckPrefix + "boom": errors.New("cannot start the command")}}
		s.Checks = f
		s.wire()
		r, e := s.Verify(h, c.Attempt.ID)
		must(t, e)
		res := lastVerification(t, r).Results
		if res[1].Verdict != "inconclusive" || res[1].Summary != "cannot start the command" {
			t.Fatalf("refused check recorded %q %q", res[1].Verdict, res[1].Summary)
		}
		if s.Verified(r, *lastRun(t, r)) {
			t.Fatal("a refused check verified")
		}
	})
}
