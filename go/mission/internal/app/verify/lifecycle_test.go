package verify

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

func TestOwnershipAndIdempotentHooks(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	ev := mission.Event{ID: "stable-hook", Type: "agent-end", Summary: "Turn finished"}
	_, e := s.Hook(h, c.Attempt.ID, ev)
	must(t, e)
	_, e = s.Hook(h, c.Attempt.ID, ev)
	must(t, e)
	r, e := s.Load(h)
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
	_, e = s.Hook(h, c.Attempt.ID, ev)
	wantCode(t, e, "event_conflict")
	_, e = s.Hook(h, c.Attempt.ID, mission.Event{Type: "session-start", SessionID: "other"})
	wantCode(t, e, "session_mismatch")
}

func TestCheckpointBlocksAndBindsEvidence(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	_, e := s.Finish(h, c.Attempt.ID, false, "")
	wantCode(t, e, "missing_artifact")
	result(t, s, c, "Original result\n")
	r, e := s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	_, e = s.Claim(h, "", claims.RunSpec{Actor: "scout"})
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
	next, e := s.Claim(h, "", claims.RunSpec{Actor: "worker"})
	must(t, e)
	if next.Step.ID != "S02" {
		t.Fatal("wrong next step")
	}
	result(t, s, next, "Final result")
	r, e = s.Finish(h, next.Attempt.ID, false, "")
	must(t, e)
	if r.State.Status != "succeeded" {
		t.Fatal(r.State.Status)
	}
}

func TestRevisionPreservesAttempts(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "First evidence")
	r, e := s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	_, e = s.checkpoint(h, "C01", "revise", "Check shutdown too", "aviral", r.State.Revision)
	must(t, e)
	again, e := s.Claim(h, "", claims.RunSpec{Actor: "scout", SessionID: "next-session"})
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
	r, e = s.Finish(h, again.Attempt.ID, false, "")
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
	_, e := s.Hook(h, c.Attempt.ID, mission.Event{Type: "session-start", SessionFile: session})
	must(t, e)
	r, e := s.Hook(h, c.Attempt.ID, mission.Event{Type: "session-end"})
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
	_, e = s.Hook(h, c.Attempt.ID, mission.Event{Type: "process-exit"})
	wantCode(t, e, "reserved_event")
}

func TestPathTraversalAndSymlinks(t *testing.T) {
	s, h := fixture(t)
	_, e := s.dir("dotfiles/../outside")
	wantCode(t, e, "invalid_handle")
	d, _ := s.dir(h)
	must(t, os.MkdirAll(d, 0700))
	outside := t.TempDir()
	must(t, os.Symlink(outside, filepath.Join(d, "artifacts")))
	_, e = s.Claim(h, "", claims.RunSpec{Actor: "scout"})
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
	editOutside(t, s, h, "Changed scope")
	c, e := s.Claim(h, "", claims.RunSpec{Actor: "scout"})
	must(t, e)
	editOutside(t, s, h, "Changed again")
	_, e = s.Verify(h, c.Attempt.ID)
	wantCode(t, e, "brief_changed")
	r, e := s.Load(h)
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
	r, e := s.Load(h)
	must(t, e)
	r.Mission.Kind = "implementation"
	b, e := statefs.Markdown(r.Mission, r.Mission.Body)
	must(t, e)
	_, e = s.mutate(h, func(rec *mission.Record) error {
		rec.Mission.Kind = "implementation"
		rec.DefinitionHash, rec.State.SpecHash = mission.Digest(b), mission.Digest(b)
		return nil
	})
	must(t, e)
	_, e = s.Claim(h, "", claims.RunSpec{Actor: "worker", Cwd: root})
	wantCode(t, e, "isolated_worktree_required")
	git("checkout", "-b", "feature")
	_, e = s.Claim(h, "", claims.RunSpec{Actor: "worker", Cwd: root})
	wantCode(t, e, "isolated_worktree_required")
	wt := filepath.Join(t.TempDir(), "owned")
	git("worktree", "add", "-b", "mission-test", wt)
	_, e = s.Claim(h, "", claims.RunSpec{Actor: "worker", Cwd: wt})
	must(t, e)
	r.Mission.Slug = "second-writer"
	second, e := s.Create(r.Mission)
	must(t, e)
	sub := filepath.Join(wt, "nested")
	must(t, os.MkdirAll(sub, 0700))
	_, e = s.Claim(second.Handle, "", claims.RunSpec{Actor: "worker", Cwd: sub})
	wantCode(t, e, "worktree_busy")
}

func TestChangedBriefCannotCompleteSuccessfully(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "Original scope result")
	editOutside(t, s, h, "Different scope")
	_, e := s.Finish(h, c.Attempt.ID, false, "")
	wantCode(t, e, "brief_changed")
}

func TestAStoppedStepFinishesOnlyAfterResume(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "Finished during the stop\n")
	_, e := s.Sorties.Stop(h, "pause", "general")
	must(t, e)
	id := c.Attempt.ID
	_, e = s.Complete(h, "S01", CompleteReq{Run: id})
	wantCode(t, e, "mission_stopped")
	_, e = s.Finish(h, id, false, "")
	wantCode(t, e, "mission_stopped")
	_, e = s.Fail(h, "S01", id, "gave up", nil)
	wantCode(t, e, "mission_stopped")
	r, e := s.mutate(h, func(r *mission.Record) error {
		if r.State.Status != mission.StatusStopped || r.State.Claim("S01") == nil {
			t.Fatalf("the mission moved: %s", r.State.Status)
		}
		r.State.Status, r.State.Stopped = r.State.Stopped, ""
		r.State.ResumeRun(id)
		return nil
	})
	must(t, e)
	r, e = s.Finish(h, id, false, "")
	must(t, e)
	if !r.State.Passed("S01") {
		t.Fatalf("the resumed step completes: %+v", r.State.Steps["S01"])
	}
}
