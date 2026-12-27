package dispatch

import (
	"context"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type fakeOpen struct{ jobs []bus.DispatchJob }

func (f fakeOpen) OpenDispatch(context.Context) ([]bus.DispatchJob, error) { return f.jobs, nil }

func TestRunningListsOnlyActiveRunningTurns(t *testing.T) {
	jobs, err := Running(context.Background(), fakeOpen{jobs: []bus.DispatchJob{
		{ID: 1, Actor: "ana/trooper", Message: 10, State: "running"},
		{ID: 2, Actor: "ana/trooper", Message: 11, State: "running", Ready: true},
		{ID: 3, Actor: "ana/trooper", Message: 12, State: "queued"},
		{ID: 4, Actor: "ana/trooper", Message: 13, State: "done"},
	}})
	if err != nil {
		t.Fatalf("running: %v", err)
	}
	if len(jobs) != 1 || jobs[0].ID != 1 {
		t.Fatalf("running = %+v, want job 1 only", jobs)
	}
}
