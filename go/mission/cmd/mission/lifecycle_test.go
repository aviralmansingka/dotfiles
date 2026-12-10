package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func TestOwnershipAndIdempotentHooks(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	ev := mission.Event{ID: "stable-hook", Type: "agent-end", Summary: "Turn finished"}
	_, e := s.hook(h, c.Attempt.ID, ev)
	must(t, e)
	_, e = s.hook(h, c.Attempt.ID, ev)
	must(t, e)
	r, e := s.load(h)
	must(t, e)
	replayed := 0
	for _, got := range r.State.Attempts[0].Events {
		if got.ID == "stable-hook" {
			replayed++
		}
	}
	if replayed != 1 || r.State.Active == "" {
		t.Fatal("agent-end completed attempt or duplicate event was appended")
	}
	ev.Summary = "different payload"
	_, e = s.hook(h, c.Attempt.ID, ev)
	wantCode(t, e, "event_conflict")
	_, e = s.hook(h, c.Attempt.ID, mission.Event{Type: "session-start", SessionID: "other"})
	wantCode(t, e, "session_mismatch")
}

func TestCheckpointBlocksAndBindsEvidence(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	_, e := s.finish(h, c.Attempt.ID, false, "")
	wantCode(t, e, "missing_artifact")
	result(t, s, c, "Original result\n")
	r, e := s.finish(h, c.Attempt.ID, false, "")
	must(t, e)
	_, e = s.claim(h, "", runSpec{Actor: "scout"})
	wantCode(t, e, "review_pending")
	_, e = s.checkpoint(h, "C01", "accept", "ok", "aviral", r.State.Revision-1)
	wantCode(t, e, "revision_conflict")
	result(t, s, c, "Mutated result\n")
	_, e = s.checkpoint(h, "C01", "accept", "ok", "aviral", r.State.Revision)
	wantCode(t, e, "evidence_changed")
	result(t, s, c, "Original result\n")
	r, e = s.checkpoint(h, "C01", "accept", "Reviewed artifact", "aviral", r.State.Revision)
	must(t, e)
	if r.State.Status != "running" || len(r.State.Decisions) != 1 {
		t.Fatal("decision not recorded")
	}
	next, e := s.claim(h, "", runSpec{Actor: "worker"})
	must(t, e)
	if next.Step.ID != "S02" {
		t.Fatal("wrong next step")
	}
	result(t, s, next, "Final result")
	r, e = s.finish(h, next.Attempt.ID, false, "")
	must(t, e)
	if r.State.Status != "succeeded" {
		t.Fatal(r.State.Status)
	}
}

func TestRevisionPreservesAttempts(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "First evidence")
	r, e := s.finish(h, c.Attempt.ID, false, "")
	must(t, e)
	_, e = s.checkpoint(h, "C01", "revise", "Check shutdown too", "aviral", r.State.Revision)
	must(t, e)
	again, e := s.claim(h, "", runSpec{Actor: "scout", SessionID: "next-session"})
	must(t, e)
	if again.Step.ID != "S01" || again.Attempt.ID == c.Attempt.ID || again.Attempt.Artifact == c.Attempt.Artifact {
		t.Fatal("retry reused evidence or identity")
	}
	b, e := os.ReadFile(s.Artifacts(c))
	must(t, e)
	if string(b) != "First evidence" {
		t.Fatal("old evidence changed")
	}
	result(t, s, again, "Improved evidence")
	r, e = s.finish(h, again.Attempt.ID, false, "")
	must(t, e)
	if len(r.State.Decisions) != 1 || r.State.Checkpoints["C01"].Attempt != again.Attempt.ID {
		t.Fatal("decision history or checkpoint binding lost")
	}
}

func TestShutdownPreservesTranscriptAndKeepsTheClaim(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	session := filepath.Join(t.TempDir(), "pi.jsonl")
	must(t, os.WriteFile(session, []byte("{\"id\":\"session-test\"}\n"), 0600))
	_, e := s.hook(h, c.Attempt.ID, mission.Event{Type: "session-start", SessionFile: session})
	must(t, e)
	r, e := s.hook(h, c.Attempt.ID, mission.Event{Type: "session-end"})
	must(t, e)
	must(t, os.Remove(session))
	a := r.State.Attempts[0]
	if a.Status != "running" || r.State.Active != c.Attempt.ID {
		t.Fatal("session end must not end the claim")
	}
	d, _ := s.dir(h)
	b, e := os.ReadFile(filepath.Join(d, a.Transcript))
	must(t, e)
	if !strings.Contains(string(b), "session-test") {
		t.Fatal("session evidence missing")
	}
	_, e = s.hook(h, c.Attempt.ID, mission.Event{Type: "process-exit"})
	wantCode(t, e, "reserved_event")
}

func TestRunWrapperSuccessAndMissingArtifact(t *testing.T) {
	s, h := fixture(t)
	r, e := runAgent(s, h, "worker", "", []string{"/bin/sh", "-c", `printf 'actual process output\n'; printf '%s' ` + shellQuote(successBrief) + ` > "$MISSION_ARTIFACT"`})
	must(t, e)
	a := r.State.Attempts[0]
	if !a.ProcessExited || a.PID == 0 || a.Status != "succeeded" || r.State.Pending != "C01" {
		t.Fatalf("wrong state: %+v", a)
	}
	s2, h2 := fixture(t)
	_, e = runAgent(s2, h2, "worker", "", []string{"/bin/sh", "-c", "exit 0"})
	wantCode(t, e, "missing_artifact")
	r, e = s2.load(h2)
	must(t, e)
	if r.State.Active != "" || !r.State.Attempts[0].ProcessExited || r.State.Attempts[0].Status != claimReleased || r.State.Steps["S01"].Status != "pending" {
		t.Fatalf("an exit without completing must keep exit facts and release the claim: %+v", r.State.Attempts[0])
	}
}

func TestRepairFromCanonicalState(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	d, _ := s.dir(h)
	p := filepath.Join(d, "attempts", "001.md")
	must(t, os.Remove(p))
	_, e := s.mutate(h, func(*mission.Record) error { return nil })
	must(t, e)
	b, e := os.ReadFile(p)
	must(t, e)
	if !strings.Contains(string(b), c.Attempt.ID) {
		t.Fatal("repair didn't restore attempt")
	}
}

func TestPathTraversalAndSymlinks(t *testing.T) {
	s, h := fixture(t)
	_, e := s.dir("dotfiles/../outside")
	wantCode(t, e, "invalid_handle")
	d, _ := s.dir(h)
	outside := t.TempDir()
	must(t, os.Symlink(outside, filepath.Join(d, "artifacts")))
	_, e = s.claim(h, "", runSpec{Actor: "scout"})
	wantCode(t, e, "invalid_path")
	if len(mustReadDir(t, outside)) != 0 {
		t.Fatal("wrote through symlink")
	}
}

func mustReadDir(t *testing.T, p string) []os.DirEntry {
	t.Helper()
	v, e := os.ReadDir(p)
	must(t, e)
	return v
}

func TestBriefEditsAndReservedOutputAreRejected(t *testing.T) {
	s, h := fixture(t)
	d, _ := s.dir(h)
	f := filepath.Join(d, "mission.md")
	b, e := os.ReadFile(f)
	must(t, e)
	must(t, os.WriteFile(f, append(b, []byte("\nChanged scope")...), 0600))
	c, e := s.claim(h, "", runSpec{Actor: "scout"})
	must(t, e)
	b, e = os.ReadFile(f)
	must(t, e)
	must(t, os.WriteFile(f, append(b, []byte("\nChanged again")...), 0600))
	_, e = s.verify(h, c.Attempt.ID)
	wantCode(t, e, "brief_changed")
	r, e := s.load(h)
	must(t, e)
	r.Mission.Steps[0].Output = "session.jsonl"
	wantCode(t, mission.Validate(r.Mission), "invalid_output")
}

func TestWriterRequiresLinkedWorktree(t *testing.T) {
	s, h := fixture(t)
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", root}, args...)...)
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("git: %s %v", b, e)
		}
	}
	git("init", "-b", "main")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "fixture")
	_, e := s.addRepo("dotfiles", root, "")
	must(t, e)
	d, _ := s.dir(h)
	p := filepath.Join(d, "mission.md")
	r, e := s.load(h)
	must(t, e)
	r.Mission.Kind = "implementation"
	b, e := platform.Markdown(r.Mission, r.Mission.Body)
	must(t, e)
	must(t, platform.AtomicWrite(p, b))
	_, e = s.mutate(h, func(r *mission.Record) error { r.State.SpecHash = mission.Digest(b); return nil })
	must(t, e)
	_, e = s.claim(h, "", runSpec{Actor: "worker", Cwd: root})
	wantCode(t, e, "isolated_worktree_required")
	git("checkout", "-b", "feature")
	_, e = s.claim(h, "", runSpec{Actor: "worker", Cwd: root})
	wantCode(t, e, "isolated_worktree_required")
	wt := filepath.Join(t.TempDir(), "owned")
	git("worktree", "add", "-b", "mission-test", wt)
	_, e = s.claim(h, "", runSpec{Actor: "worker", Cwd: wt})
	must(t, e)
	r.Mission.Slug = "second-writer"
	second, e := s.create(r.Mission)
	must(t, e)
	sub := filepath.Join(wt, "nested")
	must(t, os.MkdirAll(sub, 0700))
	_, e = s.claim(second.Handle, "", runSpec{Actor: "worker", Cwd: sub})
	wantCode(t, e, "worktree_busy")
}

func TestFailEndsTheRunAndCannotBeUpgraded(t *testing.T) {
	s, h := fixture(t)
	var c mission.Claim
	var r mission.Record
	for n := 1; n <= 3; n++ {
		var e error
		c, e = s.claim(h, "", runSpec{Actor: "worker"})
		must(t, e)
		r, e = s.fail(h, "S01", c.Attempt.ID, "Cannot satisfy the request", nil, false)
		must(t, e)
		if n < 3 && (r.State.Active != "" || r.State.Steps["S01"].Status != "pending" || r.State.Steps["S01"].Attempts != n || r.State.Status != mission.StatusRunning) {
			t.Fatalf("a failed attempt with attempts left returns the step: %+v", r.State)
		}
	}
	if r.State.Active != "" || r.State.Steps["S01"].Status != "failed" || r.State.Status != "failed" {
		t.Fatalf("fail on the last attempt must end the run and fail the step: %+v", r.State)
	}
	_, e := s.finish(h, c.Attempt.ID, false, "process exited zero")
	wantCode(t, e, "claim_lost")
	_, e = s.retryStep(h, "S01", "general", "try again", false)
	wantCode(t, e, "attempts_spent")
	_, e = s.claim(h, "S01", runSpec{Actor: "worker"})
	wantCode(t, e, "invalid_move")
	crew := stubCrew(t)
	general(t, s, "reopen", h)
	crew.waitCalls(t, "pi", 1)
	_, e = s.claim(h, "S01", runSpec{Actor: "worker"})
	must(t, e)
}

func TestChangedBriefCannotCompleteSuccessfully(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "Original scope result")
	d, _ := s.dir(h)
	p := filepath.Join(d, "mission.md")
	b, e := os.ReadFile(p)
	must(t, e)
	must(t, os.WriteFile(p, append(b, []byte("\nDifferent scope")...), 0600))
	_, e = s.finish(h, c.Attempt.ID, false, "")
	wantCode(t, e, "brief_changed")
}
