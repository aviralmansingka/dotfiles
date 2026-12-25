package tasks

import (
	"slices"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func TestTasksCarryTheMovesTheirMissionAllows(t *testing.T) {
	l := newLab(t)
	l.seed(t)
	must(t, l.beats.Beat("run-3", time.Now()))
	l.mission(t, "tried", []string{"Again", "After"}, nil, func(r *mission.Record) {
		r.State.Status, r.State.Sortie = mission.StatusRunning, 1
		l.attempt(r, "run-1", "S01", "trooper-tried-1", mission.AttemptFailed, time.Minute, 2*time.Minute, "red")
		r.State.Attempts[0].Sortie = 1
	})
	l.mission(t, "paused", []string{"Hold", "After"}, nil, func(r *mission.Record) {
		r.State.Status, r.State.Stopped, r.State.Sortie = mission.StatusStopped, mission.StatusRunning, 1
		l.attempt(r, "run-1", "S01", "trooper-paused-1", mission.AttemptStopped, time.Minute, 0, "")
		r.State.Steps["S01"] = mission.StepState{Status: mission.StepRunning, Attempt: "run-1", Attempts: 1}
		r.State.Active = "run-1"
	})
	all, e := l.src.List()
	must(t, e)
	got := byID(t, all)
	for id, want := range map[string][]mission.Action{
		"sandbox/harness-smoke/S01": {"cancel"},
		"sandbox/harness-smoke/S03": {"claim", "cancel"},
		"sandbox/review-gate/S01":   {"accept", "cancel"},
		"sandbox/review-gate/S02":   {"cancel"},
		"sandbox/fresh/S01":         {"claim", "cancel"},
		"sandbox/fresh/S02":         {"cancel"},
		"sandbox/tried/S01":         {"claim", "retry", "cancel"},
		"sandbox/tried/S02":         {"cancel"},
		"sandbox/paused/S01":        {"resume", "cancel"},
		"sandbox/paused/S02":        {"resume", "cancel"},
		"sandbox/broken/S01":        {"reopen"},
		"sandbox/dropped/S01":       {"reopen"},
	} {
		if !slices.Equal(got[id].Allows, want) {
			t.Errorf("%s allows %v, want %v", id, got[id].Allows, want)
		}
	}
	if got["sandbox/harness-smoke/S03"].Run != "run-3" || got["sandbox/harness-smoke/S01"].Run != "" {
		t.Errorf("runs: S03 %q, S01 %q", got["sandbox/harness-smoke/S03"].Run, got["sandbox/harness-smoke/S01"].Run)
	}
	if got["sandbox/review-gate/S01"].Checkpoint != "C01" || got["sandbox/harness-smoke/S02"].Checkpoint != "" {
		t.Errorf("checkpoints: gate %q, accepted %q", got["sandbox/review-gate/S01"].Checkpoint, got["sandbox/harness-smoke/S02"].Checkpoint)
	}
}
