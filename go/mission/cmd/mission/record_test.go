package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func recordFixture(t *testing.T, checks ...string) (*App, string, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	checkout := t.TempDir()
	_, e = s.addRepo("dotfiles", checkout, "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: "outside-work", Title: "Outside work", Goal: "Record what happened", Kind: "implementation",
		Steps:       []mission.Step{{Title: "Build", Checks: checks}, {Title: "Ship", Checks: checks}, {Title: "Tidy"}},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S02", Kind: "human", Question: "Merge?"}}}
	r, e := s.create(m)
	must(t, e)
	return s, r.Handle, checkout
}

func TestRecordStepsFromEvidenceThenAcceptCheckpoint(t *testing.T) {
	s, h, checkout := recordFixture(t, "cmd:test -f built")
	must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
	pr := "https://github.com/aviralmansingka/dotfiles/pull/647"

	_, e := s.complete(h, "S02", completeReq{Evidence: []string{pr}, Note: "Shipped in the PR", Cwd: "", Actor: "owner"})
	wantCode(t, e, "step_blocked")
	if !strings.Contains(e.Error(), "S01") {
		t.Fatalf("refusal must name the missing step: %v", e)
	}

	out, e := s.complete(h, "S01", completeReq{Evidence: []string{pr, "abc1234"}, Note: "Built outside the runner", Cwd: "", Actor: "owner"})
	must(t, e)
	if out.Status != "succeeded" || out.Checks != "nonempty-artifact: passed, cmd:test -f built: passed" {
		t.Fatalf("recorded S01: %+v", out)
	}
	r, e := s.load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, out.Attempt)
	must(t, e)
	if a.Execution != recordExecution || a.PID != 0 || a.SessionID != "" || a.Agent != "owner" || r.State.Steps["S01"].Status != "passed" || r.State.Active != "" {
		t.Fatalf("record attempt: %+v state %+v", a, r.State)
	}
	p, e := s.path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	must(t, e)
	b, e := os.ReadFile(p)
	must(t, e)
	if !strings.Contains(string(b), pr) || !strings.Contains(string(b), "abc1234") || !strings.Contains(string(b), "Built outside the runner") {
		t.Fatalf("artifact misses the evidence: %s", b)
	}

	again, e := s.complete(h, "S01", completeReq{Evidence: []string{pr}, Note: "Again", Cwd: "", Actor: "owner"})
	must(t, e)
	if !again.Already || again.Attempt != out.Attempt {
		t.Fatalf("a repeat record must report the earlier attempt: %+v", again)
	}

	out, e = s.complete(h, "S02", completeReq{Evidence: []string{pr}, Note: "Shipped in the PR", Cwd: "", Actor: "owner"})
	must(t, e)
	if out.Status != "succeeded" || out.PendingReview == nil || out.PendingReview.ID != "C01" {
		t.Fatalf("S02 must open C01: %+v", out)
	}
	_, e = s.complete(h, "S03", completeReq{Evidence: []string{pr}, Note: "Tidied", Cwd: "", Actor: "owner"})
	wantCode(t, e, "step_blocked")
	if !strings.Contains(e.Error(), "C01") {
		t.Fatalf("refusal must name the pending review: %v", e)
	}
	d, e := s.decide(decisionRequest{Handle: h, Decision: "accept", Note: "Merged", Actor: "owner"})
	must(t, e)
	if d.Record.State.Checkpoints["C01"].Status != "accepted" || d.Record.State.Status != "ready" {
		t.Fatalf("C01 not accepted: %+v", d.Record.State)
	}
}

func TestOwnerCompleteFailingCheckKeepsTheClaim(t *testing.T) {
	s, h, checkout := recordFixture(t, "cmd:test -f built")
	out, e := s.complete(h, "S01", completeReq{Evidence: []string{"abc1234"}, Note: "Built", Cwd: "", Actor: "owner"})
	wantCode(t, e, "checks_failed")
	r, e := s.load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, out.Attempt)
	must(t, e)
	if a.Status != "running" || r.State.Active != a.ID || len(a.Verifications) != 1 || a.Verifications[0].Results[1].Verdict != "failed" || len(a.Verifications[0].Results[1].Evidence) == 0 {
		t.Fatalf("failed record: %+v", a)
	}

	must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
	again, e := s.complete(h, "S01", completeReq{Evidence: []string{"def5678"}, Note: "Built after the fix", Actor: "owner"})
	must(t, e)
	if again.Status != "succeeded" || again.Attempt != out.Attempt {
		t.Fatalf("the kept claim completes once its checks pass: %+v", again)
	}
}

func TestCompleteOnAHeldStepCompletesTheHoldingRun(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	_, e := s.complete(h, "S01", completeReq{Run: "attempt-someone-else"})
	wantCode(t, e, "not_found")
	out, e := s.complete(h, "S01", completeReq{Evidence: []string{"abc1234"}, Note: "Done elsewhere", Actor: "owner"})
	must(t, e)
	if out.Attempt != c.Attempt.ID || out.Status != "succeeded" {
		t.Fatalf("complete must close the holding run: %+v", out)
	}
	b, e := os.ReadFile(s.Artifacts(c))
	must(t, e)
	if !strings.Contains(string(b), "- abc1234") {
		t.Fatalf("evidence missing from the artifact: %s", b)
	}
}

// A step recorded in a checkout that is gone (another machine, a removed
// worktree) does not block claiming the next step: its checks decided when
// it completed, and the next step is claimed in a checkout of its own.
func TestClaimAfterAStepRecordedInAGoneCheckout(t *testing.T) {
	s, h, checkout := recordFixture(t, "cmd:test -f built")
	gone := t.TempDir()
	gitFixture(t, gone, "init", "-b", "main")
	must(t, os.WriteFile(filepath.Join(gone, "go.mod"), []byte("module gone\n"), 0600))
	must(t, os.WriteFile(filepath.Join(gone, "built"), []byte("ok"), 0600))
	commitAll(t, gone)
	gone, e0 := filepath.EvalSymlinks(gone)
	must(t, e0)
	_, e := s.complete(h, "S01", completeReq{Evidence: []string{"abc1234"}, Note: "Built elsewhere", Cwd: gone, Actor: "owner"})
	must(t, e)
	must(t, os.RemoveAll(gone))
	_, e = s.claim(h, "S02", runSpec{Actor: "pi", Cwd: worktreeFor(t, s, checkout)})
	must(t, e)
}
