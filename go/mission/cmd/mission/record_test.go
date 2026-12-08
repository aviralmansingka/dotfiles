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

	_, e := s.record(h, "S02", []string{pr}, "Shipped in the PR", "", "owner")
	wantCode(t, e, "step_blocked")
	if !strings.Contains(e.Error(), "S01") {
		t.Fatalf("refusal must name the missing step: %v", e)
	}

	out, e := s.record(h, "S01", []string{pr, "abc1234"}, "Built outside the runner", "", "owner")
	must(t, e)
	if out.Status != "succeeded" || out.Checks != "nonempty-artifact: passed, cmd:test -f built: passed" {
		t.Fatalf("recorded S01: %+v", out)
	}
	r, e := s.load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, out.Attempt)
	must(t, e)
	if a.Execution != recordExecution || a.PID != 0 || a.SessionID != "" || a.TokenHash != "" || a.Agent != "owner" || r.State.Steps["S01"].Status != "passed" || r.State.Active != "" {
		t.Fatalf("record attempt: %+v state %+v", a, r.State)
	}
	p, e := s.path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	must(t, e)
	b, e := os.ReadFile(p)
	must(t, e)
	if !strings.Contains(string(b), pr) || !strings.Contains(string(b), "abc1234") || !strings.Contains(string(b), "Built outside the runner") {
		t.Fatalf("artifact misses the evidence: %s", b)
	}

	again, e := s.record(h, "S01", []string{pr}, "Again", "", "owner")
	must(t, e)
	if !again.Already || again.Attempt != out.Attempt {
		t.Fatalf("a repeat record must report the earlier attempt: %+v", again)
	}

	out, e = s.record(h, "S02", []string{pr}, "Shipped in the PR", "", "owner")
	must(t, e)
	if out.Status != "succeeded" || out.PendingReview == nil || out.PendingReview.ID != "C01" {
		t.Fatalf("S02 must open C01: %+v", out)
	}
	_, e = s.record(h, "S03", []string{pr}, "Tidied", "", "owner")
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

func TestRecordFailingCheckFailsTheAttempt(t *testing.T) {
	s, h, checkout := recordFixture(t, "cmd:test -f built")
	out, e := s.record(h, "S01", []string{"abc1234"}, "Built", "", "owner")
	wantCode(t, e, "checks_failed")
	r, e := s.load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, out.Attempt)
	must(t, e)
	if a.Status != "failed" || r.State.Steps["S01"].Status != "failed" || r.State.Active != "" || len(a.Verifications) != 1 || a.Verifications[0].Results[1].Verdict != "failed" || len(a.Verifications[0].Results[1].Evidence) == 0 {
		t.Fatalf("failed record: %+v", a)
	}

	must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
	out, e = s.record(h, "S01", []string{"abc1234"}, "Built after the fix", "", "owner")
	must(t, e)
	if out.Status != "succeeded" {
		t.Fatalf("a failed step can be recorded again: %+v", out)
	}
}

func TestRecordRefusedWhileAnotherAttemptIsActive(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	_, e := s.record(h, "S01", []string{"abc1234"}, "Done elsewhere", "", "owner")
	wantCode(t, e, "busy")
	if !strings.Contains(e.Error(), c.Attempt.ID) || !strings.Contains(e.Error(), "mission abandon "+h+" --attempt "+c.Attempt.ID+" --owner") {
		t.Fatalf("refusal must name the attempt and its release: %v", e)
	}
}
