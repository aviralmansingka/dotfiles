package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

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
	Heartbeats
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
	_, e := s.Repo.Update(h, "fixture", func(r *mission.Record) error {
		r.State.Attempts, r.State.Active, r.State.Status = []mission.Attempt{a}, a.ID, mission.StatusRunning
		r.State.Steps[a.Step] = mission.StepState{Attempt: a.ID, Status: "running"}
		return nil
	})
	must(t, e)
	s.Bus = func() (bus.Store, error) {
		return finishingProjectionBus{Store: b, finish: func() error {
			_, e := s.Repo.Update(h, "child completed", func(r *mission.Record) error {
				r.State.Attempts[0].Status = "succeeded"
				r.State.Active, r.State.Status = "", mission.StatusSucceeded
				return nil
			})
			return e
		}}, nil
	}
	s.Beats = gatedStartupBeat{gate: gate}
	_, e = s.runProcess(mission.Claim{Handle: h, Attempt: a}, []string{"/bin/sh", "-c", "read ready < " + shellQuote(gate) + "; printf survived > " + shellQuote(survived)}, false, false)
	must(t, e)
	if text := fileText(t, survived); text != "survived" {
		t.Fatal("startup killed a child whose claim already completed")
	}
}

type unavailableOpenBeat struct{ Heartbeats }

func (unavailableOpenBeat) LastBeat(string) (time.Time, bool, error) {
	return time.Time{}, false, errors.New("bus unavailable")
}

func TestOpenPrintsResumeCommandWhenHeartbeatUnavailable(t *testing.T) {
	s, h, _ := projectionFixture(t)
	bin := t.TempDir()
	called := filepath.Join(bin, "rex-called")
	must(t, os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\nprintf called > "+shellQuote(called)+"\nexit 99\n"), 0o700))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("REX_SESSION", "test-session")
	t.Setenv("REX_BLOCK", "test-block")
	_, e := s.Repo.Update(h, "fixture", func(r *mission.Record) error {
		r.State.Attempts = []mission.Attempt{{ID: "run-1", Sequence: 1, Step: "S01", Status: "running", Harness: "claude", SessionID: "session-1", Machine: s.Catalog.Machine()}}
		return nil
	})
	must(t, e)
	s.Beats = unavailableOpenBeat{}
	out, e := s.open(h, "S01", "", true)
	must(t, e)
	if out.Action != "print" || !strings.Contains(out.Command, "claude") || !strings.Contains(out.Command, "session-1") {
		t.Fatalf("expected a printed resume command, got %+v", out)
	}
	if _, e := os.Stat(called); !os.IsNotExist(e) {
		t.Fatalf("open consulted Rex without confirmed liveness: %v", e)
	}
}
