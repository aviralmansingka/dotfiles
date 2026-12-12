package main

import (
	"strconv"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func cmdClaim(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	ready := a.Has("ready") || a.Has("wait")
	if ready && step != "" || a.Has("timeout") && !a.Has("wait") {
		return nil, mission.Problem("usage", "claim REPO/SLUG STEP or claim REPO/SLUG --ready [--wait [--timeout DURATION]]")
	}
	rs := runSpec{Actor: platform.Fallback(a.Get("agent"), defaultActor()), SessionID: a.Get("session-id"), Cwd: a.Get("cwd"), Take: a.Has("take"), Ready: ready}
	if !a.Has("wait") {
		return s.claim(h, step, rs)
	}
	timeout := defaultWaitTimeout
	if a.Has("timeout") {
		var err error
		timeout, err = positiveDuration(a, "timeout")
		if err != nil {
			return nil, err
		}
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r, err := s.load(h)
		if err != nil {
			return nil, err
		}
		if err = claimable(r); err != nil {
			return nil, err
		}
		_, err = mission.NextStep(r.Mission, r.State)
		if err == nil || r.State.Status == closedStatus {
			c, claimErr := s.claim(h, "", rs)
			if claimErr == nil {
				return c, nil
			}
			err = claimErr
		}
		if p, ok := err.(*mission.DomainError); !ok || p.Code != "step_blocked" && p.Code != "review_pending" {
			return nil, err
		}
		time.Sleep(min(200*time.Millisecond, time.Until(deadline)))
	}
	return nil, mission.Problem("timeout", "no step became ready in %s", timeout)
}

func cmdWorkspace(a platform.Args, s *App) (any, error) {
	return s.workspace(a.At(1), a.Get("cwd"), a.Get("base"), a.Get("root"))
}

func cmdAttach(a platform.Args, s *App) (any, error) {
	if a.Has("harness") {
		h, step, _ := stepArgs(a)
		pid, _ := strconv.Atoi(a.Get("pid"))
		return s.attachHarness(h, step, harnessAttach{Harness: a.Get("harness"), SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), PID: pid, Actor: a.Get("agent"), Run: runArg(a), Take: a.Has("take")})
	}
	return s.attach(a.At(1), mission.PiAttachment{SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), Cwd: a.Get("cwd"), Workspace: a.Get("workspace"), Pane: a.Get("pane"), Agent: a.Get("agent"), Run: runArg(a)})
}
