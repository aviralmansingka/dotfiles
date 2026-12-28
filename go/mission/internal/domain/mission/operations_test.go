package mission_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func claimed(t *testing.T, r mission.Record, step string) (mission.Record, *mission.Attempt) {
	t.Helper()
	i, e := r.Mission.StepIndex(step)
	must(t, e)
	st := r.Mission.Steps[i]
	draft, e := r.DraftAttempt(st, mission.Attempt{Agent: trooper, Cwd: "/work"}, "box")
	must(t, e)
	a := r.StartAttempt(st, draft, "v1")
	return r, a
}

func begun(t *testing.T, m mission.Mission) mission.Record {
	t.Helper()
	return apply(t, fresh(m), mv("start"))
}

func TestStatusPredicates(t *testing.T) {
	for _, s := range mission.Statuses {
		want := s == mission.StatusSucceeded || s == mission.StatusFailed || s == mission.StatusCanceled
		if s.Finished() != want {
			t.Errorf("%s finished = %v", s, !want)
		}
	}
	for s, active := range map[mission.AttemptStatus]bool{mission.AttemptRunning: true, mission.AttemptReported: true, mission.AttemptStopped: true, mission.AttemptSucceeded: false, mission.AttemptFailed: false, mission.AttemptReleased: false, mission.AttemptTakenOver: false, mission.AttemptInterrupted: false} {
		if s.Active() != active || mission.Active(mission.Attempt{Status: s}) != active {
			t.Errorf("%s active = %v", s, !active)
		}
		if s.Ended() != (s == mission.AttemptSucceeded || s == mission.AttemptFailed) {
			t.Errorf("%s ended is wrong", s)
		}
	}
	for _, p := range []mission.ProgressStatus{mission.ProgressWorking, mission.ProgressBlocked, mission.ProgressNeedsInput, mission.ProgressReady} {
		if !p.Valid() || p.Stuck() != (p == mission.ProgressBlocked || p == mission.ProgressNeedsInput) {
			t.Errorf("progress %s predicates are wrong", p)
		}
	}
	if mission.ProgressStatus("done").Valid() {
		t.Error("an unknown progress status is valid")
	}
}

func TestStatusesEncodeAsStrings(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil, "S01")), "S01")
	a.Progress = append(a.Progress, mission.Progress{ID: "p1", Status: mission.ProgressBlocked, Summary: "stuck"})
	r.State.Decisions = append(r.State.Decisions, mission.Decision{Checkpoint: "C01", Decision: mission.RulingRevise})
	r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointChangesRequested}
	a.Verifications = []mission.Verification{{Results: []mission.CheckResult{{Verdict: mission.VerdictNotRun}}}}
	got := snapshot(t, r)
	for _, want := range []string{`"status":"running"`, `"status":"blocked"`, `"decision":"revise"`, `"status":"changes_requested"`, `"verdict":"not_run"`} {
		if !strings.Contains(got, want) {
			t.Errorf("encoding lacks %s: %s", want, got)
		}
	}
}

func TestDraftAttemptRefusesSpentBudget(t *testing.T) {
	r := begun(t, shape(1, map[string]string{"attempts": "1"}))
	r, a := claimed(t, r, "S01")
	if a.Sequence != 1 || a.Status != mission.AttemptRunning || a.Artifact != "artifacts/001/step-01.md" || a.Machine != "box" || a.Brief == "" || a.Events[0].Type != "version" {
		t.Fatalf("started attempt: %+v", a)
	}
	if r.State.Active != a.ID || r.State.Current != "S01" || r.State.Status != mission.StatusRunning || r.State.Steps["S01"].Status != mission.StepRunning || r.State.Steps["S01"].Attempts != 1 {
		t.Fatalf("state after start: %+v", r.State)
	}
	_, e := r.DraftAttempt(r.Mission.Steps[0], mission.Attempt{}, "box")
	wantCode(t, e, "attempts_spent")
	wantCode(t, r.HasAttemptsLeft("S01"), "attempts_spent")
}

func TestStartAttemptKeepsRetryNote(t *testing.T) {
	r := begun(t, shape(1, nil))
	draft, e := r.DraftAttempt(r.Mission.Steps[0], mission.Attempt{RetryNote: "use the cache"}, "box")
	must(t, e)
	a := r.StartAttempt(r.Mission.Steps[0], draft, "v1")
	if !strings.HasSuffix(a.Brief, "## What to do differently\n\nuse the cache\n") {
		t.Fatalf("brief: %s", a.Brief)
	}
}

func TestHeldRunRefusesLostClaims(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	held, e := r.State.HeldRun(a.ID)
	must(t, e)
	if held.ID != a.ID {
		t.Fatal("held the wrong run")
	}
	_, e = r.State.HeldRun("attempt-missing")
	wantCode(t, e, "not_found")
	_, e = r.ClaimedRun("S02", a.ID)
	wantCode(t, e, "claim_lost")
	_, e = r.ClaimedRun("S02", "")
	wantCode(t, e, "not_claimed")
	r.State.TakeOver(a, "stale", "2026-12-09T00:00:00Z")
	r.State.HandOver(a.ID, "attempt-next")
	_, e = r.State.HeldRun(a.ID)
	if d := wantCode(t, e, "claim_lost"); !strings.Contains(d.Message, "attempt-next") {
		t.Fatalf("message: %s", d.Message)
	}
	_, e = r.ClaimedRun("", "")
	wantCode(t, e, "not_claimed")
}

func TestEndRunReleasesAndTakesOver(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	r.State.Release(a, "released", "2026-12-09T00:00:00Z")
	if a.Status != mission.AttemptReleased || a.Ended == "" || a.HeartbeatAt != "2026-12-09T00:00:00Z" || a.Events[len(a.Events)-1].Type != "run-released" {
		t.Fatalf("released attempt: %+v", a)
	}
	if r.State.Active != "" || r.State.Steps["S01"].Status != mission.StepPending || r.State.Steps["S01"].Attempt != a.ID || r.State.Status != mission.StatusRunning {
		t.Fatalf("state after release: %+v", r.State)
	}
	r, b := claimed(t, r, "S01")
	r.State.TakeOver(b, "stale", "")
	if b.Status != mission.AttemptTakenOver || b.Events[len(b.Events)-1].Type != "run-taken-over" || r.State.Steps["S01"].Status != mission.StepPending {
		t.Fatalf("taken over: %+v", b)
	}
	queued, c := claimed(t, fresh(shape(1, nil)), "S01")
	queued.State.EndRun(c, mission.AttemptReleased, "", "")
	if queued.State.Status != mission.StatusReady {
		t.Fatalf("an unstarted mission went %s", queued.State.Status)
	}
}

func TestCompleteRunOpensCheckpointOrAdvances(t *testing.T) {
	r, a := claimed(t, begun(t, shape(2, nil, "S01")), "S01")
	a.ArtifactWritten("sha256:art")
	must(t, r.CompleteRun(a, "done", ""))
	cs := r.State.Checkpoints["C01"]
	if a.Status != mission.AttemptSucceeded || r.State.Status != mission.StatusWaiting || r.State.Pending != "C01" || cs.Status != mission.CheckpointPending || cs.Hash != "sha256:art" || !r.State.Passed("S01") {
		t.Fatalf("checkpoint: %+v", r.State)
	}
	r, a = claimed(t, begun(t, shape(2, nil)), "S01")
	must(t, r.CompleteRun(a, "done", ""))
	if r.State.Current != "S02" || r.State.Status != mission.StatusRunning {
		t.Fatalf("next step: %+v", r.State)
	}
	r, a = claimed(t, r, "S02")
	must(t, r.CompleteRun(a, "done", ""))
	if r.State.Status != mission.StatusSucceeded || r.State.ClosedAt == "" || r.State.Current != "" || r.State.Sorties[0].Outcome != mission.StatusSucceeded {
		t.Fatalf("last step: %+v", r.State)
	}
}

func TestFailRunRetriesThenFails(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, map[string]string{"attempts": "2", "sorties": "2"})), "S01")
	must(t, r.FailRun(a, "broke", ""))
	if a.Status != mission.AttemptFailed || r.State.Status != mission.StatusRunning || r.State.Steps["S01"].Status != mission.StepPending {
		t.Fatalf("first failure: %+v", r.State)
	}
	r, a = claimed(t, r, "S01")
	must(t, r.FailRun(a, "broke", ""))
	if r.State.Status != mission.StatusRetrying || r.State.Steps["S01"].Status != mission.StepFailed {
		t.Fatalf("last failure: %+v", r.State)
	}
	r, a = claimed(t, begun(t, shape(1, map[string]string{"attempts": "1", "sorties": "1"})), "S01")
	must(t, r.FailRun(a, "broke", ""))
	if r.State.Status != mission.StatusFailed || r.State.ClosedAt == "" {
		t.Fatalf("no sorties left: %+v", r.State)
	}
	queued, c := claimed(t, fresh(shape(1, map[string]string{"attempts": "1"})), "S01")
	must(t, queued.FailRun(c, "broke", ""))
	if queued.State.Status != mission.StatusFailed {
		t.Fatalf("a failure outside a sortie went %s", queued.State.Status)
	}
}

func TestRetryTarget(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	old, e := r.RetryTarget("S01")
	must(t, e)
	if old.ID != a.ID {
		t.Fatal("retry targets the wrong attempt")
	}
	r.State.Release(a, "", "")
	_, e = r.RetryTarget("S01")
	wantCode(t, e, "not_retryable")
	queued := fresh(shape(1, nil))
	_, e = queued.RetryTarget("S01")
	wantCode(t, e, "not_retryable")
}

func TestRequireOpenAndClaimable(t *testing.T) {
	r := begun(t, shape(1, nil))
	must(t, r.RequireOpen())
	must(t, r.Claimable())
	for status, code := range map[mission.MissionStatus]string{mission.StatusStopped: "mission_stopped", mission.StatusRetrying: "invalid_move", mission.StatusFailed: "invalid_move"} {
		r.State.Status = status
		wantCode(t, r.Claimable(), code)
	}
	for _, status := range []mission.MissionStatus{mission.StatusCanceled, mission.StatusSucceeded} {
		r.State.Status = status
		wantCode(t, r.RequireOpen(), "closed")
	}
}

func TestCloseRefusesOpenWorkUnlessForced(t *testing.T) {
	r, _ := claimed(t, begun(t, shape(2, nil)), "S01")
	_, e := r.Close("", false)
	if d := wantCode(t, e, "unfinished"); !strings.Contains(d.Message, "steps not passed: S01, S02") || !strings.Contains(d.Message, "worktree retired by /cleanup") {
		t.Fatalf("message: %s", d.Message)
	}
	already, e := r.Close("retired", true)
	must(t, e)
	if already || r.State.Status != mission.StatusCanceled || r.State.CloseNote != "retired" || r.State.ClosedAt == "" {
		t.Fatalf("closed: %+v", r.State)
	}
	if already, e = r.Close("again", false); e != nil || !already || r.State.CloseNote != "retired" {
		t.Fatalf("closing twice: %v %v", already, e)
	}
}

func TestCancelReleasesTheActiveRun(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	must(t, r.Cancel("not needed", func(string) string { return "" }))
	a, _ = mission.FindAttempt(&r.State, a.ID)
	if r.State.Status != mission.StatusCanceled || r.State.CloseNote != "not needed" || a.Status != mission.AttemptReleased || r.State.Steps["S01"].Status != mission.StepPending {
		t.Fatalf("canceled: %+v", r.State)
	}
	wantCode(t, r.Cancel("twice", func(string) string { return "" }), "invalid_move")
}

func TestStopAndResumeRun(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	r.State.StopRuns("halt")
	if a.Status != mission.AttemptStopped || a.Events[len(a.Events)-1].Summary != "halt" {
		t.Fatalf("stopped: %+v", a)
	}
	n := len(a.Events)
	r.State.StopRuns("again")
	if len(a.Events) != n {
		t.Fatal("stopping a stopped run recorded another event")
	}
	if stopped := r.State.StoppedRuns(); len(stopped) != 1 || stopped[0].ID != a.ID {
		t.Fatalf("stopped runs: %+v", stopped)
	}
	r.State.ResumeRun(a.ID)
	if a.Status != mission.AttemptRunning || a.Events[len(a.Events)-1].Type != "run-resumed" {
		t.Fatalf("resumed: %+v", a)
	}
	idle := fresh(shape(1, nil))
	idle.State.StopRuns("nothing")
}

func reviewed(t *testing.T, m mission.Mission) mission.Record {
	t.Helper()
	r, a := claimed(t, begun(t, m), "S01")
	a.ArtifactWritten("sha256:art")
	must(t, r.CompleteRun(a, "done", ""))
	return r
}

func TestDecideAcceptAdvances(t *testing.T) {
	r := reviewed(t, shape(2, nil, "S01"))
	must(t, r.Decide("C01", mission.RulingAccept, "aviral", "ok"))
	cs := r.State.Checkpoints["C01"]
	if cs.Status != mission.CheckpointAccepted || cs.Actor != "aviral" || r.State.Pending != "" || r.State.Status != mission.StatusRunning || r.State.Current != "S02" {
		t.Fatalf("accepted: %+v", r.State)
	}
	if !r.State.Decided("C01", mission.RulingAccept, "aviral", "ok") || r.State.Decided("C01", mission.RulingRevise, "aviral", "ok") {
		t.Fatal("decision record is wrong")
	}
	last := reviewed(t, shape(1, nil, "S01"))
	must(t, last.Decide("C01", mission.RulingAccept, "aviral", "ok"))
	if last.State.Status != mission.StatusSucceeded || last.State.Sorties[0].Outcome != mission.StatusSucceeded {
		t.Fatalf("last accept: %+v", last.State)
	}
	asked := reviewed(t, shape(2, nil, "S01"))
	asked.State.Question = "which base?"
	must(t, asked.Decide("C01", mission.RulingAccept, "aviral", "ok"))
	if asked.State.Status != mission.StatusWaiting {
		t.Fatalf("an open question went %s", asked.State.Status)
	}
}

func TestDecideReviseInvalidatesLaterWork(t *testing.T) {
	r := reviewed(t, shape(2, nil, "S01", "S02"))
	r.State.Checkpoints["C02"] = mission.CheckState{Status: mission.CheckpointPending}
	must(t, r.Decide("C01", mission.RulingRevise, "aviral", "redo"))
	if r.State.Checkpoints["C01"].Status != mission.CheckpointChangesRequested || r.State.Checkpoints["C02"].Status != mission.CheckpointInvalidated {
		t.Fatalf("checkpoints: %+v", r.State.Checkpoints)
	}
	if r.State.Steps["S01"].Status != mission.StepPending || r.State.Steps["S01"].Evidence != "" || r.State.Status != mission.StatusRunning {
		t.Fatalf("steps: %+v", r.State.Steps)
	}
	if ids := r.State.PendingReviews(); len(ids) != 0 {
		t.Fatalf("pending after revise: %v", ids)
	}
}

func TestPendingReviewsAreSorted(t *testing.T) {
	r := fresh(shape(3, nil, "S01", "S02"))
	r.State.Checkpoints["C02"] = mission.CheckState{Status: mission.CheckpointPending}
	r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointPending}
	if got := r.State.PendingReviews(); !slices.Equal(got, []string{"C01", "C02"}) {
		t.Fatalf("pending: %v", got)
	}
	r.State.RefreshEvidence("C01", "sha256:new")
	if r.State.Checkpoints["C01"].Hash != "sha256:new" || r.State.Checkpoints["C01"].Status != mission.CheckpointPending {
		t.Fatal("refresh lost the checkpoint")
	}
}

func TestMissingBefore(t *testing.T) {
	r := fresh(shape(3, nil, "S01"))
	must(t, r.MissingBefore("S01"))
	if d := wantCode(t, r.MissingBefore("S03"), "step_blocked"); !strings.Contains(d.Message, "S01, C01, S02") || !strings.Contains(d.Message, "mission complete dotfiles/lifecycle S01") {
		t.Fatalf("message: %s", d.Message)
	}
	r.State.Steps["S01"] = mission.StepState{Status: mission.StepPassed}
	if d := wantCode(t, r.MissingBefore("S03"), "step_blocked"); !strings.Contains(d.Message, mission.AcceptCommand(r.Handle, "C01", "")) {
		t.Fatalf("message: %s", d.Message)
	}
}

func TestRebaseline(t *testing.T) {
	r := fresh(shape(1, nil))
	r.DefinitionHash = r.State.SpecHash
	if r.Rebaseline() {
		t.Fatal("rebaselined an unchanged brief")
	}
	r.DefinitionHash = "sha256:new"
	r.State.Revision = 4
	if !r.Rebaseline() || r.State.SpecHash != "sha256:new" || r.State.Revision != 4 {
		t.Fatalf("rebaselined: %+v", r.State)
	}
	r, _ = claimed(t, r, "S01")
	r.DefinitionHash = "sha256:newer"
	if r.Rebaseline() {
		t.Fatal("rebaselined a mission with attempts")
	}
}

func TestRedefine(t *testing.T) {
	r := reviewed(t, shape(2, nil, "S01"))
	next := shape(2, nil)
	next.Steps[1].Title = "Changed"
	must(t, r.Redefine(next, "sha256:edit"))
	if r.State.SpecHash != "sha256:edit" || r.State.Pending != "" || r.State.Status != mission.StatusRunning || r.State.Steps["S01"].Status != mission.StepPending {
		t.Fatalf("dropping the checkpoint: %+v", r.State)
	}
	if len(r.State.Edits) != 1 || r.State.Edits[0].Step != "S02" {
		t.Fatalf("edits: %+v", r.State.Edits)
	}
	if _, ok := r.State.Checkpoints["C01"]; ok {
		t.Fatal("the dropped checkpoint stayed")
	}

	merged, a := claimed(t, begun(t, shape(2, nil)), "S01")
	must(t, merged.CompleteRun(a, "done", ""))
	edited := shape(2, nil)
	edited.Steps[0].Title = "Changed"
	wantCode(t, merged.Redefine(edited, "sha256:edit"), "step_merged")

	busy, _ := claimed(t, begun(t, shape(2, nil)), "S01")
	wantCode(t, busy.Redefine(edited, "sha256:edit"), "busy")

	moved := shape(2, nil)
	moved.Steps[0].Labels = mission.Labels{"harness": "claude", "model": "claude-opus-5-5"}
	started := busy.State.SpecHash
	must(t, busy.Redefine(moved, "sha256:moved"))
	if a, _ := mission.FindAttempt(&busy.State, busy.State.Active); a == nil || a.SpecHash != "sha256:moved" || started == "sha256:moved" {
		t.Fatalf("the running attempt is still pinned to %q", a.SpecHash)
	}
	if busy.State.Steps["S01"].Status != mission.StepRunning || busy.State.Active == "" {
		t.Fatalf("a new model reset the running step: %+v", busy.State.Steps["S01"])
	}
	if n := len(busy.State.Edits); n == 0 || busy.State.Edits[n-1].Step != "S01" || busy.State.Edits[n-1].After.Labels["model"] != "claude-opus-5-5" {
		t.Fatalf("edits: %+v", busy.State.Edits)
	}
	movedAndRetitled := shape(2, nil)
	movedAndRetitled.Steps[0].Labels = mission.Labels{"harness": "codex"}
	movedAndRetitled.Steps[0].Title = "Changed"
	wantCode(t, busy.Redefine(movedAndRetitled, "sha256:both"), "busy")
	elsewhere := shape(2, nil)
	elsewhere.Steps[0].Labels = moved.Steps[0].Labels
	elsewhere.Steps[1].Title = "Changed"
	must(t, busy.Redefine(elsewhere, "sha256:elsewhere"))
	if a, _ := mission.FindAttempt(&busy.State, busy.State.Active); a.SpecHash != "sha256:moved" {
		t.Fatalf("a change beyond the models re-stamped the running attempt: %q", a.SpecHash)
	}

	judged := reviewed(t, shape(2, nil, "S01"))
	pinned := judged.State.Attempts[0].SpecHash
	rejudged := shape(2, nil, "S01")
	rejudged.Steps[0].Labels = mission.Labels{"judge_model": "claude-haiku-5-5"}
	must(t, judged.Redefine(rejudged, "sha256:judge"))
	if judged.State.Steps["S01"].Status != mission.StepPassed || judged.State.Pending != "C01" || judged.State.Attempts[0].SpecHash != "sha256:judge" || pinned == "sha256:judge" {
		t.Fatalf("a judge model disturbed the step under review: %+v", judged.State)
	}

	closed := fresh(shape(2, nil))
	closed.State.Status = mission.StatusCanceled
	wantCode(t, closed.Redefine(edited, "sha256:edit"), "closed")

	grown := fresh(shape(1, nil))
	must(t, grown.Redefine(shape(2, nil, "S02"), "sha256:grown"))
	if grown.State.Steps["S02"].Status != mission.StepPending || grown.State.Checkpoints["C01"].Status != mission.CheckpointNotReached {
		t.Fatalf("grown: %+v", grown.State)
	}
}

func TestAdoptAttempts(t *testing.T) {
	r := begun(t, shape(2, nil))
	if r.AdoptAttempts(nil) != 0 {
		t.Fatal("adopted nothing")
	}
	st := r.Mission.Steps[0]
	passed := mission.Verification{Ended: "now", DefinitionHash: mission.DefinitionHash(st), Results: []mission.CheckResult{{Check: mission.CheckNonemptyArtifact, Verdict: mission.VerdictPassed}}}
	found := []mission.Attempt{
		{ID: "attempt-c", Sequence: 3, Step: "S02", Status: mission.AttemptRunning},
		{ID: "attempt-a", Sequence: 1, Step: "S01", Status: mission.AttemptSucceeded, Definition: &st, Verifications: []mission.Verification{passed}},
		{ID: "attempt-b", Sequence: 2, Step: "S02", Status: mission.AttemptRunning},
	}
	if n := r.AdoptAttempts(found); n != 3 {
		t.Fatalf("adopted %d", n)
	}
	if r.State.Attempts[0].ID != "attempt-a" || !r.State.Passed("S01") || r.State.Active != "attempt-c" || r.State.Status != mission.StatusRunning {
		t.Fatalf("adopted state: %+v", r.State)
	}
	b, _ := mission.FindAttempt(&r.State, "attempt-b")
	if b.Status != mission.AttemptInterrupted || !strings.Contains(b.Events[0].Summary, "attempt-c owns the ledger") {
		t.Fatalf("orphan: %+v", b)
	}
	if r.State.Steps["S02"].Status != mission.StepRunning || r.State.Steps["S02"].Attempt != "attempt-c" {
		t.Fatalf("adopted step: %+v", r.State.Steps["S02"])
	}
}

func TestRecordHook(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	a.Execution = "pi"
	r.State.Bind(mission.RuntimeBinding{Workspace: "ws"})
	wantCode(t, mission.CheckHook(mission.Event{Type: "launch"}), "invalid_event")
	wantCode(t, mission.CheckHook(mission.Event{Type: "note", Summary: strings.Repeat("x", 4001)}), "too_large")
	_, e := r.State.RecordHook(a, mission.Event{ID: "e1", Type: "process-start"}, "f")
	wantCode(t, e, "reserved_event")
	_, e = r.State.RecordHook(a, mission.Event{ID: "e1", Type: "session-start", Workspace: "other", Pane: "p"}, "f")
	wantCode(t, e, "workspace_mismatch")
	ok, e := r.State.RecordHook(a, mission.Event{ID: "e1", Type: "session-start", Workspace: "ws", Pane: "p1", SessionID: "s1", SessionFile: "/s1"}, "f")
	must(t, e)
	if !ok || r.State.Runtime.Pane != "p1" || a.SessionID != "s1" || a.SessionFile != "/s1" || r.State.Status != mission.StatusRunning {
		t.Fatalf("session start: %+v %+v", a, r.State)
	}
	if ok, e = r.State.RecordHook(a, mission.Event{ID: "e1", Type: "session-start"}, "f"); ok || e != nil {
		t.Fatalf("replay recorded again: %v %v", ok, e)
	}
	_, e = r.State.RecordHook(a, mission.Event{ID: "e1", Type: "note"}, "g")
	wantCode(t, e, "event_conflict")
	_, e = r.State.RecordHook(a, mission.Event{ID: "e2", Type: "note", SessionID: "s2"}, "f")
	wantCode(t, e, "session_mismatch")
	_, e = r.State.RecordHook(a, mission.Event{ID: "e3", Type: "question"}, "f")
	must(t, e)
	if r.State.Status != mission.StatusWaiting {
		t.Fatalf("a question left the mission %s", r.State.Status)
	}
	if !(mission.Event{Type: "agent-end"}).Settles() || (mission.Event{Type: "note"}).Settles() {
		t.Fatal("settling events are wrong")
	}
	for len(a.Events) < 4096 {
		a.Events = append(a.Events, mission.Event{})
	}
	_, e = r.State.RecordHook(a, mission.Event{ID: "e4", Type: "note"}, "f")
	wantCode(t, e, "event_limit")
	wantCode(t, a.RoomForEvents(1), "event_limit")
}

func TestRecordProgress(t *testing.T) {
	ok := mission.Progress{ID: "p1", Status: mission.ProgressWorking, Summary: "going"}
	must(t, mission.CheckProgress(ok, 0, "trooper"))
	for name, c := range map[string]struct {
		p     mission.Progress
		paths int
		actor string
	}{
		"no id":      {mission.Progress{Status: mission.ProgressWorking, Summary: "x"}, 0, ""},
		"many paths": {ok, 17, ""},
		"long actor": {ok, 0, strings.Repeat("a", 65)},
		"bad status": {mission.Progress{ID: "p", Status: "done", Summary: "x"}, 0, ""},
		"no blocker": {mission.Progress{ID: "p", Status: mission.ProgressNeedsInput, Summary: "x"}, 0, ""},
	} {
		if e := mission.CheckProgress(c.p, c.paths, c.actor); e == nil {
			t.Errorf("%s passed", name)
		}
	}
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	ok.Fingerprint = "f"
	r.State.RecordProgress(a, ok, "trooper-x-1", &mission.JudgeRef{ID: "judge-session"})
	if len(a.Progress) != 1 || a.Progress[0].At == "" || len(a.Reports) != 1 || a.Reports[0].Status != mission.ProgressWorking || a.Events[len(a.Events)-1].Type != "judge" {
		t.Fatalf("progress: %+v", a)
	}
	if seen, e := a.ProgressSeen("p1", "f"); !seen || e != nil {
		t.Fatalf("replay: %v %v", seen, e)
	}
	_, e := a.ProgressSeen("p1", "g")
	wantCode(t, e, "event_conflict")
	blocked := mission.Progress{ID: "p2", Status: mission.ProgressBlocked, Summary: "stuck", Blocker: "keys"}
	r.State.RecordProgress(a, blocked, "trooper-x-1", nil)
	if r.State.Status != mission.StatusWaiting || len(a.Reports) != 1 || a.Reports[0].ID != "p2" {
		t.Fatalf("blocked: %+v", r.State)
	}
	for len(a.Progress) < 1024 {
		a.Progress = append(a.Progress, mission.Progress{})
	}
	wantCode(t, a.RoomForProgress(false), "event_limit")
}

func TestRecordPostAndAnswer(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	a.RecordPost("post-1", "judge-x-1", "looks right", "pass", "f", []mission.Evidence{{Path: "/e", Hash: "h1"}})
	a.RecordPost("post-2", "judge-x-1", "", "", "g", []mission.Evidence{{Path: "/e", Hash: "h2"}})
	if len(a.Evidence) != 1 || a.Evidence[0].Hash != "h2" {
		t.Fatalf("evidence: %+v", a.Evidence)
	}
	ids := []string{}
	for _, ev := range a.Events[1:] {
		ids = append(ids, ev.ID+" "+ev.Type)
	}
	if want := []string{"post-1 evidence", "post-1/1 verdict", "post-2 evidence"}; !slices.Equal(ids, want) {
		t.Fatalf("events %v, want %v", ids, want)
	}
	a.RecordAnswer("decision/1", "general", "yes", "h", "", "")
	if found, conflict := r.State.Replayed("decision/1", a.ID, "h"); !found || conflict {
		t.Fatal("answer not replayed")
	}
	if _, conflict := r.State.Replayed("decision/1", a.ID, "other"); !conflict {
		t.Fatal("changed answer not a conflict")
	}
	if found, _ := r.State.Replayed("decision/2", a.ID, "h"); found {
		t.Fatal("unknown event replayed")
	}
}

type stubChecker struct{ verdicts map[string]mission.Verdict }

func (c stubChecker) Fingerprint(mission.Attempt, mission.Step, mission.Snapshot) (mission.Snapshot, error) {
	return mission.Snapshot{}, nil
}

func (c stubChecker) Run(name, _ string, _ mission.Snapshot) (mission.CheckResult, []byte, error) {
	v, ok := c.verdicts[name]
	if !ok {
		return mission.CheckResult{}, nil, errors.New("no runner")
	}
	return mission.CheckResult{Verdict: v, Summary: name}, []byte("log " + name), nil
}

func TestVerificationLifecycle(t *testing.T) {
	r, a := claimed(t, begun(t, shape(1, nil)), "S01")
	st := mission.Step{ID: "S01", Checks: []string{"cmd:false", "advisory:cmd:lint", "cmd:true"}}
	v := mission.NewVerification("runner", st, "sha256:subject")
	if len(v.Results) != 4 || v.Results[0].Verdict != mission.VerdictNotRun || v.SubjectHash != "sha256:subject" {
		t.Fatalf("new verification: %+v", v)
	}
	a.BeginVerification(v)
	if a.Verifying != v.ID {
		t.Fatal("attempt is not verifying")
	}
	logs := v.Execute(stubChecker{map[string]mission.Verdict{"cmd:false": mission.VerdictFailed}}, "/work", mission.Snapshot{Artifact: []byte("result")})
	got := []mission.Verdict{}
	for _, res := range v.Results {
		got = append(got, res.Verdict)
	}
	if want := []mission.Verdict{mission.VerdictPassed, mission.VerdictFailed, mission.VerdictNotRun, mission.VerdictNotRun}; !slices.Equal(got, want) {
		t.Fatalf("verdicts %v, want %v", got, want)
	}
	if v.Results[2].Summary != mission.BlockedSummary || string(logs[1]) != "log cmd:false" {
		t.Fatalf("blocked results: %+v", v.Results)
	}
	advisory := mission.NewVerification("runner", mission.Step{Checks: []string{"advisory:cmd:lint", "cmd:true"}}, "")
	advisory.Execute(stubChecker{map[string]mission.Verdict{"cmd:true": mission.VerdictPassed}}, "/work", mission.Snapshot{Artifact: []byte("result")})
	if advisory.Results[1].Verdict != mission.VerdictInconclusive || advisory.Results[2].Verdict != mission.VerdictPassed {
		t.Fatalf("an advisory error blocked later checks: %+v", advisory.Results)
	}
	advisory.InputChanged()
	if advisory.Results[0].Verdict != mission.VerdictInconclusive || advisory.Results[2].Verdict != mission.VerdictInconclusive {
		t.Fatalf("changed input kept passes: %+v", advisory.Results)
	}
	v.Results[0].Attest(mission.Evidence{Path: "log", Hash: "h"})
	a.EndVerification(&v)
	if v.Ended == "" || a.Verifying != "" || a.Verifications[0].Ended != v.Ended || len(a.Verifications[0].Results[0].Evidence) != 1 || a.Events[len(a.Events)-1].Type != "checks-completed" {
		t.Fatalf("ended verification: %+v", a)
	}
	if r.State.Attempts[0].Verifying != "" {
		t.Fatal("the ledger still lists the attempt as verifying")
	}
}

func TestThreadsAndBindings(t *testing.T) {
	r := fresh(shape(2, nil))
	if id, opened := r.State.OpenThread("S01", 7); id != 7 || !opened {
		t.Fatal("thread not opened")
	}
	if id, opened := r.State.OpenThread("S01", 9); id != 7 || opened {
		t.Fatal("thread reopened")
	}
	before := map[string]mission.StepState{"S02": {ThreadID: 11}}
	r.State.KeepThreads(before)
	if r.State.Steps["S01"].ThreadID != 7 || r.State.Steps["S02"].ThreadID != 11 {
		t.Fatalf("threads: %+v", r.State.Steps)
	}
	r.State.Bind(mission.RuntimeBinding{Branch: "mission/lifecycle"})
	r.State.Runtime.Attach(mission.PiAttachment{SessionID: "s", Pane: "p"})
	r.State.MoveBranch("mission/lifecycle-sortie-2")
	r.State.CutStepBranch("S01", "abc")
	if r.State.Runtime.SessionID != "s" || r.State.Runtime.Branch != "mission/lifecycle-sortie-2" || r.State.Steps["S01"].Base != "abc" {
		t.Fatalf("binding: %+v", r.State)
	}
}

func TestAStoppedMissionIgnoresItsCrew(t *testing.T) {
	r, a := claimed(t, begun(t, shape(2, nil)), "S01")
	st, e := mission.Transition(r, mission.Move{Event: "stop"}, "general")
	must(t, e)
	r.State = st
	r.State.StopRuns("halt")
	a = r.State.Claim("S01")
	r.State.RecordProgress(a, mission.Progress{ID: "p1", Status: mission.ProgressBlocked, Summary: "late"}, "trooper", nil)
	_, e = r.State.RecordHook(a, mission.Event{ID: "e1", Type: "question"}, "f1")
	must(t, e)
	if r.State.Status != mission.StatusStopped || len(a.Progress) != 1 {
		t.Fatalf("a late report moved the mission to %s", r.State.Status)
	}
	must(t, r.CompleteRun(a, "landed as the stop arrived", ""))
	if r.State.Status != mission.StatusStopped || r.State.Stopped != mission.StatusRunning || !r.State.Passed("S01") {
		t.Fatalf("a landed step keeps the mission stopped: %s from %q", r.State.Status, r.State.Stopped)
	}
}
