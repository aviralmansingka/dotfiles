package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/app/spend"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/proc"
)

const (
	revivePresence = 30 * time.Second
	reviveBeat     = 10 * time.Second

	recordRevivedEvery = 5 * time.Minute
)

func cmdOpenActor(a Args, s *app) (any, error) {
	acting, e := ledger.Actor(busProfile(a))
	if e != nil {
		return nil, e
	}
	return s.agents().OpenActor(a.Get("actor"), acting, harness.SeatFromEnv())
}

func cmdRevive(a Args, s *app) (any, error) {
	profile, cwd := runs.Profile(a.At(1)), a.Get("cwd")
	if profile == "" || cwd == "" {
		return nil, mission.Problem("usage", "revive needs a crew member and its folder: mission revive NAME --cwd DIR")
	}
	agents, tagged := s.agents(), a.Has("tagged")
	commander := profile == bus.CommanderProfile
	woken, e := runs.Revived{}, error(nil)
	if commander {
		woken, e = runs.Waker{Agents: agents}.Commander(cwd, a.Get("project"))
		if e == nil {
			leave, err := seat.AttendCommander(seat.Spool(s.Store.Root(), a.Get("project")))
			if err != nil {
				return nil, err
			}
			defer leave()
		}
	} else {
		woken, e = agents.Revival(profile, cwd)
	}
	if e != nil {
		return nil, e
	}
	actor, e := ledger.Actor(profile)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopPresence, env := func() {}, append(os.Environ(), woken.Env...)
	if tagged {
		env = append(env, harness.QuietExit())
	} else if !commander {
		stopPresence = holdPresence(ctx, actor)
	}
	p, e := s.Procs.Start(ctx, proc.Spec{Argv: woken.Argv, Dir: cwd, Env: env, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
	if e != nil {
		stopPresence()
		return nil, mission.Problem("process_start_failed", "%v", e)
	}
	record := func() { recordRevived(ctx, actor, s.Git.Machine(), cwd, woken) }
	go every(ctx, recordRevivedEvery, record)
	waitErr := p.Wait()
	stopPresence()
	out := map[string]any{"actor": profile, "cwd": cwd, "exited": waitErr == nil}
	record()
	if runs.IsReviveCopy(cwd) && !(runs.Waker{Agents: agents}).CopyInUse(profile) {
		dropped, e := s.Worktrees.DropIfClean(cwd)
		out["removed"] = dropped
		if !dropped {
			fmt.Fprintf(os.Stderr, "kept %s: it has changes%s\n", cwd, errSuffix(e))
		}
	}
	return out, nil
}

func every(ctx context.Context, d time.Duration, do func()) {
	tick := time.NewTicker(d)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			do()
		}
	}
}

func recordRevived(ctx context.Context, actor, machine, cwd string, w runs.Revived) {
	b, e := openBus(ctx)
	if e != nil {
		return
	}
	defer b.Close()
	src := spend.Source{Actor: actor, Harness: w.Harness, Session: w.Session, Machine: machine,
		Mission: w.Mission, Step: w.Step, Attempt: w.Attempt, File: transcriptFile(w.Harness, cwd, w.Session)}
	if _, e := collector(b).Collect(ctx, src); e != nil && !errors.Is(e, spend.ErrNoTranscript) {
		fmt.Fprintf(os.Stderr, "usage of %s: %v\n", actor, e)
	}
}

func errSuffix(e error) string {
	if e == nil {
		return ""
	}
	return " (" + e.Error() + ")"
}

func holdPresence(ctx context.Context, actor string) func() {
	b, e := openBus(ctx)
	if e != nil {
		return func() {}
	}
	beat := func(ttl time.Duration) { _ = b.SetPresence(context.Background(), actor, ttl) }
	beat(revivePresence)
	done := make(chan struct{})
	go func() {
		tick := time.NewTicker(reviveBeat)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				beat(revivePresence)
			}
		}
	}()
	return func() {
		close(done)
		beat(0)
		b.Close()
	}
}
