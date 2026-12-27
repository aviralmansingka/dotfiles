package mission_test

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func parkedRecord(t *testing.T, m mission.Mission) (mission.Record, *mission.Attempt) {
	t.Helper()
	r, a := claimed(t, begun(t, m), "S01")
	a.SessionID, a.SessionFile = "session-parked", "/tmp/session-parked.jsonl"
	r.State.RecordProgress(a, mission.Progress{ID: "p1", Status: mission.ProgressBlocked, Summary: "waiting", Blocker: "waits for dotfiles/other"}, "trooper-lifecycle-1", nil)
	st, e := mission.Transition(r, mission.Move{Event: "park", Target: "dotfiles/other", Note: "wait for other"}, general)
	must(t, e)
	r.State = st
	return r, a
}

func TestParkRefusedFromSixStatuses(t *testing.T) {
	for _, status := range []mission.MissionStatus{mission.StatusReady, mission.StatusStopped, mission.StatusRetrying, mission.StatusSucceeded, mission.StatusFailed, mission.StatusCanceled} {
		r := fresh(shape(1, nil))
		r.State.Status = status
		_, e := mission.Transition(r, mission.Move{Event: "park", Target: "dotfiles/other"}, general)
		wantCode(t, e, "invalid_move")
	}
}

func TestParkPreconditionsAndAllowedBlockedRun(t *testing.T) {
	working, _ := claimed(t, begun(t, shape(1, nil)), "S01")
	if _, e := mission.Transition(working, mission.Move{Event: "park", Target: "dotfiles/other"}, general); e == nil || !strings.Contains(e.Error(), "still working") {
		t.Fatalf("working run parked: %v", e)
	}
	checkpoint := reviewed(t, shape(2, nil, "S01"))
	if _, e := mission.Transition(checkpoint, mission.Move{Event: "park", Target: "dotfiles/other"}, general); e == nil || !strings.Contains(e.Error(), "checkpoint") {
		t.Fatalf("pending checkpoint parked: %v", e)
	}
	asked := apply(t, begun(t, shape(1, nil)), mission.Move{Event: "question", Note: "Which base?"})
	if _, e := mission.Transition(asked, mission.Move{Event: "park", Target: "dotfiles/other"}, general); e == nil || !strings.Contains(e.Error(), "question") {
		t.Fatalf("open question parked: %v", e)
	}
	r, a := parkedRecord(t, shape(1, nil))
	if r.State.Status != mission.StatusParked || r.State.Parked == nil || r.State.Parked.Target != "dotfiles/other" || r.State.Parked.Note != "wait for other" || r.State.Parked.Actor != general || r.State.Parked.At == "" {
		t.Fatalf("parked state: %+v", r.State)
	}
	if r.State.Claim("S01") == nil || a.SessionID != "session-parked" || a.SessionFile == "" {
		t.Fatalf("parking dropped the blocked run's claim or session: %+v", a)
	}
}

func TestParkPermissionsAllowCaptainAndRefuseCommander(t *testing.T) {
	for _, actor := range []string{general, captain} {
		r := begun(t, shape(1, nil))
		if _, e := mission.Transition(r, mission.Move{Event: "park", Target: "dotfiles/other"}, actor); e != nil {
			t.Fatalf("%s may not park: %v", actor, e)
		}
	}
	r := begun(t, shape(1, nil))
	_, e := mission.Transition(r, mission.Move{Event: "park", Target: "dotfiles/other"}, commander)
	wantCode(t, e, "forbidden")
}

func TestLateCrewActivityLeavesMissionParked(t *testing.T) {
	r, a := parkedRecord(t, shape(2, nil))
	r.State.RecordProgress(a, mission.Progress{ID: "p2", Status: mission.ProgressWorking, Summary: "late"}, "trooper-lifecycle-1", nil)
	if r.State.Status != mission.StatusParked {
		t.Fatalf("late progress moved the mission to %s", r.State.Status)
	}
	_, e := r.State.RecordHook(a, mission.Event{ID: "e1", Type: "question", Summary: "late question"}, "f1")
	must(t, e)
	if r.State.Status != mission.StatusParked {
		t.Fatalf("late question moved the mission to %s", r.State.Status)
	}
	_, e = r.State.RecordHook(a, mission.Event{ID: "e2", Type: "session-end"}, "f2")
	must(t, e)
	if r.State.Status != mission.StatusParked {
		t.Fatalf("late session end moved the mission to %s", r.State.Status)
	}
	d := wantCode(t, r.Claimable(), "mission_parked")
	if !strings.Contains(d.Message, "dotfiles/other") || !strings.Contains(d.Message, "mission unpark "+r.Handle) {
		t.Fatalf("parked refusal lacks target or command: %s", d.Message)
	}
	wantCode(t, r.FailRun(a, "late failure", ""), "mission_parked")
}

func TestStopResumeKeepsParkedTarget(t *testing.T) {
	r, _ := parkedRecord(t, shape(1, nil))
	st, e := mission.Transition(r, mission.Move{Event: "stop"}, general)
	must(t, e)
	if st.Status != mission.StatusStopped || st.Parked == nil || st.Parked.Target != "dotfiles/other" {
		t.Fatalf("stop lost the park: %+v", st)
	}
	r.State = st
	res, e := mission.Transition(r, mission.Move{Event: "resume"}, general)
	must(t, e)
	if res.Status != mission.StatusParked || res.Parked == nil || res.Parked.Target != "dotfiles/other" || res.Parked.Actor != general {
		t.Fatalf("resume did not return to the same park: %+v", res)
	}
}

func TestUnparkClearsPark(t *testing.T) {
	r, _ := parkedRecord(t, shape(1, nil))
	res, e := mission.Transition(r, mission.Move{Event: "unpark", Note: "go on"}, captain)
	must(t, e)
	if res.Status != mission.StatusRunning || res.Parked != nil {
		t.Fatalf("unpark left %+v", res)
	}
}

func TestDirectWritesDoNotMoveParkedMission(t *testing.T) {
	r, _ := parkedRecord(t, shape(2, nil))
	st := r.Mission.Steps[1]
	draft, e := r.DraftAttempt(st, mission.Attempt{Agent: trooper, Cwd: "/work"}, "box")
	must(t, e)
	r.StartAttempt(st, draft, "v1")
	if r.State.Status != mission.StatusParked {
		t.Fatalf("StartAttempt moved a parked mission to %s", r.State.Status)
	}

	r2, _ := parkedRecord(t, shape(2, nil))
	_, e = r2.PassClosed([]string{"S01"})
	must(t, e)
	if r2.State.Status != mission.StatusParked {
		t.Fatalf("PassClosed moved a parked mission to %s", r2.State.Status)
	}

	r3, _ := parkedRecord(t, shape(2, nil))
	if n := r3.AdoptAttempts([]mission.Attempt{{ID: "attempt-adopted", Sequence: 9, Step: "S02", Status: mission.AttemptRunning}}); n != 1 {
		t.Fatalf("adopted %d", n)
	}
	if r3.State.Status != mission.StatusParked {
		t.Fatalf("AdoptAttempts moved a parked mission to %s", r3.State.Status)
	}

	r4, _ := parkedRecord(t, shape(2, nil))
	next := shape(2, nil)
	next.Steps[1].Title = "Edited"
	must(t, r4.Redefine(next, "sha256:edit"))
	if r4.State.Status != mission.StatusParked || r4.State.Parked == nil {
		t.Fatalf("Redefine moved a parked mission to %s: %+v", r4.State.Status, r4.State.Parked)
	}
}
