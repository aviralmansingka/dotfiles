package main

import (
	"cmp"
	"strconv"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func cmdClaim(a Args, s *app) (any, error) {
	h, step, _ := stepArgs(a)
	return s.claims().Claim(h, step, claims.RunSpec{Actor: cmp.Or(a.Get("agent"), busProfile(a), ledger.DefaultActor(s.Git)), SessionID: a.Get("session-id"), Cwd: a.Get("cwd"), Take: a.Has("take")})
}

func cmdWorkspace(a Args, s *app) (any, error) {
	return s.worktree().Workspace(a.At(1), a.Get("cwd"), a.Get("base"), a.Get("root"))
}

func cmdAttach(a Args, s *app) (any, error) {
	if a.Has("harness") {
		h, step, _ := stepArgs(a)
		pid, _ := strconv.Atoi(a.Get("pid"))
		return s.claims().AttachHarness(h, step, claims.HarnessAttach{Harness: a.Get("harness"), SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), PID: pid, Actor: cmp.Or(a.Get("agent"), busProfile(a)), Run: runArg(a), Take: a.Has("take")})
	}
	return s.claims().Attach(a.At(1), mission.PiAttachment{SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), Cwd: a.Get("cwd"), Workspace: a.Get("workspace"), Pane: a.Get("pane"), Agent: cmp.Or(a.Get("agent"), busProfile(a)), Run: runArg(a)})
}
