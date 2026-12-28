package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func TestAParkedMissionShowsReadyStepsWaitingAndHeldRunsBlocked(t *testing.T) {
	l := newLab(t)
	ready := l.mission(t, "parked-ready", []string{"Inspect"}, nil, func(r *mission.Record) {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "#1122", Note: "wait for the merge", Actor: "captain", At: l.at(time.Minute)}
		r.State.Sortie = 1
		r.State.Sorties = []mission.Sortie{{Number: 1, Captain: "captain-parked-ready", Started: l.at(time.Minute)}}
	})
	held := l.mission(t, "parked-held", []string{"Inspect"}, nil, func(r *mission.Record) {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "#1122", Note: "wait for the merge", Actor: "captain", At: l.at(time.Minute)}
		l.attempt(r, "run-1", "S01", "trooper-parked-held-1", mission.AttemptRunning, 2*time.Minute, 0, "")
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-1", Attempts: 1}
		r.State.Active = "run-1"
		r.State.Attempts[0].Progress = []mission.Progress{{ID: "p1", At: l.at(3 * time.Minute), Status: mission.ProgressBlocked, Summary: "blocked", Blocker: "waits for #1122"}}
	})
	got, e := l.src.List()
	must(t, e)
	by := byID(t, got)
	w := by[ready+"/S01"]
	if w.State != Waiting || !strings.Contains(w.Reason, "#1122") || !strings.Contains(w.Reason, "waits for") {
		t.Fatalf("ready step of a parked mission: %+v", w)
	}
	if slices.Contains(w.Allows, "claim") {
		t.Fatalf("a parked ready step allows a claim: %v", w.Allows)
	}
	if !slices.Contains(w.Allows, "cancel") {
		t.Fatalf("a parked step lost cancel: %v", w.Allows)
	}
	b := by[held+"/S01"]
	if b.State != Blocked || b.Blocked == nil || b.Blocked.Reason != "waits for #1122" {
		t.Fatalf("held run of a parked mission: %+v %+v", b, b.Blocked)
	}
	if slices.Contains(b.Allows, "claim") {
		t.Fatalf("a parked held run allows a claim: %v", b.Allows)
	}
}
