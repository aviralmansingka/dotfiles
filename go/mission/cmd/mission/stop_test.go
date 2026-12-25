package main

import (
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func TestTheCrewLeavesWithinSecondsBetweenHeartbeats(t *testing.T) {
	for _, end := range []struct {
		event  string
		status mission.MissionStatus
	}{{"stop", mission.StatusStopped}, {"cancel", mission.StatusCanceled}} {
		for _, late := range append([]lateHarness{{name: "claude"}, {name: "pi"}}, lateHarnesses...) {
			t.Run(end.event+" "+late.name, func(t *testing.T) {
				c, s, h := lateCrew(t, late, `exec "$FAKE_TEST_SLEEP" 60`)
				t.Setenv(testBeat, beatInterval.String())
				general(t, s, "start", h)
				waitFor(t, "the captain and its trooper", func() bool {
					return len(c.pids()) == 2 && len(load(t, s, h).State.Attempts) == 1 && latestRun(t, s, h).PID != 0
				})
				trooper, crew := latestRun(t, s, h).PID, c.pids()
				asked := time.Now()
				general(t, s, end.event, h, "--note", "enough")
				waitFor(t, "the crew to exit", func() bool {
					for _, pid := range append(crew, trooper) {
						if alive(pid) {
							return false
						}
					}
					return true
				})
				if took := time.Since(asked); took > 10*time.Second {
					t.Fatalf("the crew worked for %s after %s", took, end.event)
				}
				if got := load(t, s, h).State.Status; got != end.status {
					t.Fatalf("%s ended %s", end.event, got)
				}
			})
		}
	}
}
