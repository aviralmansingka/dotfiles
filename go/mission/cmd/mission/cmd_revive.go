package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/proc"
)

const (
	revivePresence = 30 * time.Second
	reviveBeat     = 10 * time.Second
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
		return nil, mission.Problem("usage", "revive needs a crew member and its folder: mission revive TROOPER --cwd DIR")
	}
	argv, env, e := s.agents().Revival(profile, cwd)
	if e != nil {
		return nil, e
	}
	actor, e := ledger.Actor(profile)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopPresence := holdPresence(ctx, actor)
	p, e := s.Procs.Start(ctx, proc.Spec{Argv: argv, Dir: cwd, Env: append(os.Environ(), env...), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
	if e != nil {
		stopPresence()
		return nil, mission.Problem("process_start_failed", "%v", e)
	}
	waitErr := p.Wait()
	stopPresence()
	out := map[string]any{"actor": profile, "cwd": cwd, "exited": waitErr == nil}
	if runs.IsReviveCopy(cwd) {
		dropped, e := s.Worktrees.DropIfClean(cwd)
		out["removed"] = dropped
		if !dropped {
			fmt.Fprintf(os.Stderr, "kept %s: it has changes%s\n", cwd, errSuffix(e))
		}
	}
	return out, nil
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
