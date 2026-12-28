package missionboard

import (
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func TestAParkedMissionIsRunningAndNamesItsTarget(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "parked", nil, func(r *mission.Record) {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "#1122", Note: "wait for the merge", Actor: "captain-parked", At: l.at(time.Minute)}
		r.State.Sortie = 1
		r.State.Sorties = []mission.Sortie{{Number: 1, Captain: "captain-parked", Started: l.at(0)}}
		l.attempt(r, "run-parked", "S01", "model-a", mission.AttemptRunning)
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-parked", Attempts: 1}
		r.State.Active = "run-parked"
	})
	c := cards(t, l)[h]
	if c.Lane != LaneRunning || c.Parked != "#1122" {
		t.Fatalf("card lane %q parked %q", c.Lane, c.Parked)
	}
	if got := laneOf(mission.Record{State: mission.State{Status: mission.StatusParked}}); got != LaneRunning {
		t.Fatalf("laneOf parked = %s", got)
	}
	conflict := mission.Record{State: mission.State{Status: mission.StatusParked, Ticket: &mission.Ticket{Tracker: "github", ID: "1", Conflict: &mission.SpecConflict{Changes: []mission.SpecChange{{Part: "Goal"}}}}}}
	if got := laneOf(conflict); got != LaneCall {
		t.Fatalf("laneOf parked with a spec conflict = %s", got)
	}
}

func TestAParkedMissionLightIsSteadyWithAFreshHeartbeat(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "parked-light", nil, func(r *mission.Record) {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "dotfiles/other", Actor: "captain", At: l.at(time.Minute)}
		l.attempt(r, "run-parked", "S01", "model-a", mission.AttemptRunning)
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-parked", Attempts: 1}
		r.State.Active = "run-parked"
	})
	run := l.mission(t, "running-light", nil, func(r *mission.Record) {
		r.State.Status = mission.StatusRunning
		l.attempt(r, "run-live", "S01", "model-a", mission.AttemptRunning)
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-live", Attempts: 1}
		r.State.Active = "run-live"
	})
	l.beats.set("run-parked", time.Now())
	l.beats.set("run-live", time.Now())
	got := cards(t, l)
	if got[h].Steps[0].Working {
		t.Fatalf("a parked mission's live step is working with a fresh heartbeat: %+v", got[h].Steps[0])
	}
	if !got[run].Steps[0].Working {
		t.Fatalf("the control running mission's live step is not working: %+v", got[run].Steps[0])
	}
}
