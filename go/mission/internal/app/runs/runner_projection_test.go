package runs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type finishingProjectionBus struct {
	bus.Store
	finish func() error
}

func (b finishingProjectionBus) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	result, e := b.Store.Post(ctx, in)
	if e == nil && in.Labels["mission.event"] == "process-start" {
		e = b.finish()
	}
	return result, e
}

type gatedStartupBeat struct {
	bus.Heartbeats
	gate string
}

func (b gatedStartupBeat) Beat(_ string, _ time.Time) error {
	f, e := os.OpenFile(b.gate, os.O_WRONLY, 0)
	if e != nil {
		return e
	}
	defer f.Close()
	_, e = f.WriteString("ready\n")
	return e
}

func TestRunStartupDoesNotRecheckCompletedClaim(t *testing.T) {
	s, h, b := projectionFixture(t)
	dir := t.TempDir()
	gate, survived := filepath.Join(dir, "gate"), filepath.Join(dir, "survived")
	must(t, syscall.Mkfifo(gate, 0o600))
	a := mission.Attempt{ID: "run-1", Sequence: 1, Step: "S01", Status: "running", Cwd: dir, Artifact: "artifacts/001/result.md"}
	_, e := s.Records.Update(h, "fixture", func(r *mission.Record) error {
		r.State.Attempts, r.State.Active, r.State.Status = []mission.Attempt{a}, a.ID, mission.StatusRunning
		r.State.Steps[a.Step] = mission.StepState{Status: mission.StepRunning, Attempt: a.ID}
		return nil
	})
	must(t, e)
	s.Bus = func() (bus.Store, error) {
		return finishingProjectionBus{Store: b, finish: func() error {
			_, e := s.Records.Update(h, "child completed", func(r *mission.Record) error {
				r.State.Attempts[0].Status = "succeeded"
				r.State.Active, r.State.Status = "", mission.StatusSucceeded
				return nil
			})
			return e
		}}, nil
	}
	s.wire()
	s.Beats = gatedStartupBeat{gate: gate}
	s.wire()
	_, e = s.runProcess(mission.Claim{Handle: h, Attempt: a}, []string{"/bin/sh", "-c", "read ready < " + ledger.ShellQuote(gate) + "; printf survived > " + ledger.ShellQuote(survived)}, false, false)
	must(t, e)
	if text := fileText(t, survived); text != "survived" {
		t.Fatal("startup killed a child whose claim already completed")
	}
}

type unavailableOpenBeat struct{ bus.Heartbeats }

func (unavailableOpenBeat) LastBeat(string) (time.Time, bool, error) {
	return time.Time{}, false, errors.New("bus unavailable")
}

func TestOpenPrintsResumeCommandWhenHeartbeatUnavailable(t *testing.T) {
	s, h, _ := projectionFixture(t)
	bin := t.TempDir()
	called := filepath.Join(bin, "rex-called")
	must(t, os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\nprintf called > "+ledger.ShellQuote(called)+"\nexit 99\n"), 0o700))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("REX_SESSION", "test-session")
	t.Setenv("REX_BLOCK", "test-block")
	_, e := s.Records.Update(h, "fixture", func(r *mission.Record) error {
		r.State.Attempts = []mission.Attempt{{ID: "run-1", Sequence: 1, Step: "S01", Status: "running", Harness: "claude", SessionID: "session-1", Machine: s.Host.Machine()}}
		return nil
	})
	must(t, e)
	s.Beats = unavailableOpenBeat{}
	s.wire()
	out, e := s.Open(h, "S01", "", true)
	must(t, e)
	if out.Action != "print" || !strings.Contains(out.Command, "claude") || !strings.Contains(out.Command, "session-1") {
		t.Fatalf("expected a printed resume command, got %+v", out)
	}
	if _, e := os.Stat(called); !os.IsNotExist(e) {
		t.Fatalf("open consulted Rex without confirmed liveness: %v", e)
	}
}

func projectionFixture(t *testing.T) (*testApp, string, bus.Store) {
	t.Helper()
	t.Setenv("USER", "projection-test")
	s, h := fixture(t)
	b, e := openSQLite(context.Background(), filepath.Join(t.TempDir(), "bus.db"))
	must(t, e)
	t.Cleanup(func() { b.Close() })
	s.Bus = func() (bus.Store, error) { return b, nil }
	s.wire()
	return s, h, b
}
