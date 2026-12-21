package define

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

func TestTitlesOnlyStepsAndCustomization(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	r.Mission.Slug = "titles-only"
	r.Mission.Steps = []mission.Step{{Title: "Map events"}, {Title: "Propose the adapter"}}
	r, e = s.Create(r.Mission)
	must(t, e)
	steps, e := s.steps(r.Handle)
	must(t, e)
	st := steps[0].Step
	if st.ID != "S01" || st.Agent != "any" || st.Output != "step-01.md" || strings.Join(st.Checks, ",") != "nonempty-artifact" {
		t.Fatalf("unexpected defaults: %+v", st)
	}
	st.Instructions = "Inspect session shutdown"
	st.Acceptance = "Cover all shutdown paths"
	st.Output = "events.json"
	st.Checks = []string{"json-valid"}
	updated, e := s.EditStep(r.Handle, st.ID, st, r.State.Revision, false)
	must(t, e)
	if len(updated.State.Edits) != 1 {
		t.Fatal("edit not preserved")
	}
	one, e := s.step(r.Handle, "S01")
	must(t, e)
	if one.Step.Instructions != st.Instructions || len(one.Step.Checks) != 2 {
		t.Fatal("customization not saved")
	}
	c, e := s.Claim(r.Handle, "", claims.RunSpec{Actor: "scout"})
	must(t, e)
	if c.Attempt.Definition.Acceptance != st.Acceptance || !strings.Contains(c.Attempt.Brief, st.Instructions) {
		t.Fatal("attempt did not snapshot the customized step")
	}
	current := load(t, s, r.Handle)
	_, e = s.EditStep(r.Handle, "S02", updated.Mission.Steps[1], current.State.Revision, false)
	must(t, e)
	r, e = s.Load(r.Handle)
	must(t, e)
	st.Instructions = "Changed while running"
	_, e = s.EditStep(r.Handle, "S01", st, r.State.Revision, false)
	wantCode(t, e, "busy")

	moved := r.Mission.Steps[0]
	moved.Labels = mission.Labels{}
	for k, v := range r.Mission.Steps[0].Labels {
		moved.Labels[k] = v
	}
	moved.Labels["model"] = "claude-opus-5-5"
	_, e = s.EditStep(r.Handle, "S01", moved, r.State.Revision, false)
	must(t, e)
	after := load(t, s, r.Handle)
	if after.Mission.Steps[0].Labels["model"] != "claude-opus-5-5" || after.State.Steps["S01"].Status != mission.StepRunning {
		t.Fatalf("a running step's new model: %+v %+v", after.Mission.Steps[0].Labels, after.State.Steps["S01"])
	}
	if a, _ := mission.FindAttempt(&after.State, c.Attempt.ID); a == nil || a.Definition.Labels["model"] == "claude-opus-5-5" {
		t.Fatal("the running attempt's definition took the new model")
	}
}

func TestCheckEvidenceAndCompletionGate(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	st := r.Mission.Steps[0]
	st.Checks = []string{"json-valid"}
	r, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	r, e = s.Verify(h, c.Attempt.ID)
	must(t, e)
	v := r.State.Attempts[0].Verifications[0]
	if v.Results[0].Verdict != "failed" || v.Results[1].Verdict != "not_run" {
		t.Fatal("missing result did not prevent dependent checks")
	}
	result(t, s, c, "not JSON")
	_, e = s.Finish(h, c.Attempt.ID, false, "")
	wantCode(t, e, "checks_failed")
	r, e = s.Load(h)
	must(t, e)
	if r.State.Active == "" || r.State.Steps["S01"].Status != "running" {
		t.Fatal("failed checks advanced the step")
	}
	result(t, s, c, `{"events":["session-start"]}`)
	r, e = s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	a := r.State.Attempts[0]
	if len(a.Verifications) != 3 || !s.Verified(r, a) {
		t.Fatal("verification history or proof missing")
	}
	latest := a.Verifications[2]
	if latest.Results[1].Verdict != "passed" || latest.SubjectHash == "" || latest.Runner == "" {
		t.Fatal("structured verification incomplete")
	}
	d, _ := s.dir(h)
	log := filepath.Join(d, latest.Results[1].Evidence[0].Path)
	original, e := os.ReadFile(log)
	must(t, e)
	must(t, os.WriteFile(log, []byte("altered log"), 0600))
	_, e = s.checkpoint(h, "C01", "accept", "Reviewed", "aviral", r.State.Revision)
	wantCode(t, e, "evidence_changed")
	must(t, os.WriteFile(log, original, 0600))
	_, e = s.checkpoint(h, "C01", "accept", "Reviewed", "aviral", r.State.Revision)
	must(t, e)
}

func TestMergedStepKeepsOldAttemptsAndDecisions(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "Original evidence")
	r, e := s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	r, e = s.checkpoint(h, "C01", "accept", "Accept", "aviral", r.State.Revision)
	must(t, e)
	next, e := s.Claim(h, "", claims.RunSpec{Actor: "scout"})
	must(t, e)
	result(t, s, next, "Final evidence")
	r, e = s.Finish(h, next.Attempt.ID, false, "")
	must(t, e)
	st := r.Mission.Steps[0]
	st.Acceptance = "Also cover cancelled sessions"
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	wantCode(t, e, "step_merged")
	_, e = s.EditStep(h, "S01", st, r.State.Revision, true)
	wantCode(t, e, "step_merged")
	r, e = s.Load(h)
	must(t, e)
	if r.State.Steps["S02"].Status != "passed" || r.State.Checkpoints["C01"].Status != "accepted" || len(r.State.Decisions) != 1 {
		t.Fatal("merged progress or history changed")
	}
	if r.State.Attempts[0].Definition.Acceptance == st.Acceptance {
		t.Fatal("old attempt definition was rewritten")
	}
	b, e := os.ReadFile(s.Artifacts(c))
	must(t, e)
	if string(b) != "Original evidence" {
		t.Fatal("old evidence changed")
	}
	if len(r.State.Attempts) != 2 || r.Mission.Steps[0].Acceptance == st.Acceptance {
		t.Fatal("merged definition or attempt history changed")
	}
}

func TestInterruptedStepEditIsRepairable(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	baseRev, baseHash := r.State.Revision, r.State.SpecHash
	r.Mission.Steps[0].Instructions = "Recovered customization"
	r.State.Revision++
	b, e := statefs.Markdown(r.Mission, r.Mission.Body)
	must(t, e)
	r.State.SpecHash = mission.Digest(b)
	tx := pendingEdit{Handle: h, Mission: r.Mission, Body: r.Mission.Body, State: r.State, BaseRevision: baseRev, BaseHash: baseHash}
	journal, e := yaml.Marshal(tx)
	must(t, e)
	p, e := s.editPath(h)
	must(t, e)
	must(t, statefs.AtomicWrite(p, journal))
	d, _ := s.dir(h)
	must(t, statefs.AtomicWrite(filepath.Join(d, "mission.md"), b))
	_, e = s.Load(h)
	wantCode(t, e, "edit_pending")
	r, e = s.Repair(h)
	must(t, e)
	if r.Mission.Steps[0].Instructions != "Recovered customization" {
		t.Fatal("edit not replayed")
	}
	_, e = s.Claim(h, "", claims.RunSpec{Actor: "scout"})
	must(t, e)
}

func TestInvalidChecksAndStaleEditsDoNotChangeNotes(t *testing.T) {
	s, h := fixture(t)
	r, e := s.Load(h)
	must(t, e)
	st := r.Mission.Steps[0]
	st.Checks = []string{"arbitrary-shell"}
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	wantCode(t, e, "invalid_check")
	st.Checks = []string{"json-valid"}
	_, e = s.EditStep(h, "S01", st, r.State.Revision+1, false)
	wantCode(t, e, "revision_conflict")
	same, e := s.Load(h)
	must(t, e)
	if len(same.State.Edits) != 0 || same.State.SpecHash != r.State.SpecHash {
		t.Fatal("invalid edit changed state")
	}
}

func TestGoCheckAllowsOtherMissionsAndDetectsChangedSource(t *testing.T) {
	s, h := fixture(t)
	checkout := t.TempDir()
	cgit := exec.Command("git", "-C", checkout, "init", "-q")
	if b, e := cgit.CombinedOutput(); e != nil {
		t.Fatalf("git init: %s %v", b, e)
	}
	_, e := s.addRepo("dotfiles", checkout, "")
	must(t, e)
	must(t, os.WriteFile(filepath.Join(checkout, "go.mod"), []byte("module example.test/checkfixture\n\ngo 1.26.0\n"), 0600))
	source := filepath.Join(checkout, "value.go")
	must(t, os.WriteFile(source, []byte("package sample\nfunc Value() int { return 42 }\n"), 0600))
	gate := t.TempDir()
	ready, release := filepath.Join(gate, "ready"), filepath.Join(gate, "release")
	test := fmt.Sprintf("package sample\nimport(\"testing\";\"os\";\"time\")\nfunc TestValue(t *testing.T){os.WriteFile(%q,[]byte(\"ready\"),0600);for {if _,e:=os.Stat(%q);e==nil{break};time.Sleep(10*time.Millisecond)};if Value()!=42{t.Fatal(\"wrong value\")}}\n", ready, release)
	must(t, os.WriteFile(filepath.Join(checkout, "value_test.go"), []byte(test), 0600))
	r, e := s.Load(h)
	must(t, e)
	st := r.Mission.Steps[0]
	st.Checks = []string{"go-test"}
	_, e = s.EditStep(h, "S01", st, r.State.Revision, false)
	must(t, e)
	c := claimTest(t, s, h)
	result(t, s, c, "Implementation ready")
	type answer struct {
		r mission.Record
		e error
	}
	done := make(chan answer, 1)
	go func() { r, e := s.Verify(h, c.Attempt.ID); done <- answer{r, e} }()
	defer func() { _ = os.WriteFile(release, []byte("release"), 0600) }()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, e := os.Stat(ready); e == nil {
			break
		}
		select {
		case result := <-done:
			t.Fatalf("checker stopped before reaching its gate: %v %+v", result.e, result.r.State)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("Go check did not start within 20 seconds")
		}
		time.Sleep(10 * time.Millisecond)
	}
	other := make(chan error, 1)
	go func() {
		_, e := s.Create(mission.Mission{Repo: "dotfiles", Slug: "other-mission", Title: "Other work", Goal: "Proceed during tests", Kind: "research", Steps: []mission.Step{{Title: "Inspect"}}})
		other <- e
	}()
	select {
	case e := <-other:
		must(t, e)
	case <-time.After(time.Second):
		t.Fatal("Go check held the vault lock")
	}
	must(t, os.WriteFile(source, []byte("package sample\nfunc Value() int { return 42 } // source changed during test\n"), 0600))
	must(t, os.WriteFile(release, []byte("release"), 0600))
	out := <-done
	must(t, out.e)
	v := out.r.State.Attempts[0].Verifications[0]
	if v.Results[1].Verdict != "inconclusive" {
		t.Fatalf("changed source got verdict %s", v.Results[1].Verdict)
	}
	r, e = s.Verify(h, c.Attempt.ID)
	must(t, e)
	a := r.State.Attempts[0]
	if !s.Verified(r, a) {
		t.Fatalf("unchanged source didn't pass: %+v", a.Verifications)
	}
	d, _ := s.dir(h)
	log := a.Verifications[len(a.Verifications)-1].Results[1].Evidence[0].Path
	b, e := os.ReadFile(filepath.Join(d, log))
	must(t, e)
	if !strings.Contains(string(b), "ok ") {
		t.Fatal("actual Go test output was not preserved")
	}
	must(t, os.WriteFile(source, []byte("package sample\nfunc Value() int { return 0 }\n"), 0600))
	if s.Verified(r, a) {
		t.Fatal("changed untracked source retained passing proof")
	}
	_, e = s.Finish(h, c.Attempt.ID, false, "")
	wantCode(t, e, "checks_failed")
}

func TestFutureStepEditAllowedDuringReview(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "Accepted input")
	r, e := s.Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	st := r.Mission.Steps[1]
	st.Instructions = "Use the reviewed map"
	r, e = s.EditStep(h, "S02", st, r.State.Revision, false)
	must(t, e)
	if r.State.Pending != "C01" || r.Mission.Steps[1].Instructions != st.Instructions {
		t.Fatal("edit lost the pending checkpoint")
	}
	_, e = s.checkpoint(h, "C01", "accept", "Reviewed", "aviral", r.State.Revision)
	wantCode(t, e, "brief_changed")
	_, e = s.Hook(h, c.Attempt.ID, mission.Event{Type: "note", Summary: "late metadata on prior attempt"})
	must(t, e)
	r, e = s.Load(h)
	must(t, e)
	if r.State.Pending != "C01" || r.State.Checkpoints["C01"].Status != "pending" {
		t.Fatal("changed brief allowed acceptance")
	}
}
