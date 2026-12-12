package claims

import (
	"os"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func TestOfUsesLocalProcessWhenBeatIsMissingOrStale(t *testing.T) {
	machine := platform.Machine()
	a := mission.Attempt{Status: "running", Machine: machine, PID: os.Getpid()}
	beat := time.Unix(0, 0)
	now := beat.Add(LiveWindow)
	stamp := beat.UTC().Format(time.RFC3339Nano)
	if got := Of(a, time.Time{}, machine, now); got != (View{State: Live}) {
		t.Fatalf("local process without heartbeat: %+v", got)
	}
	if got := Of(a, beat, machine, now); got != (View{State: Live, HeartbeatAt: stamp}) {
		t.Fatalf("local process at heartbeat cutoff: %+v", got)
	}
	a.Machine = "remote-" + machine
	if got := Of(a, time.Time{}, machine, now); got != (View{State: Unknown}) {
		t.Fatalf("remote process without heartbeat: %+v", got)
	}
	if got := Of(a, beat, machine, now); got != (View{State: Stale, HeartbeatAt: stamp, Since: "2m0s"}) {
		t.Fatalf("remote process at heartbeat cutoff: %+v", got)
	}
}
