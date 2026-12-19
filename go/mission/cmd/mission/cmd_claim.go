package main

import (
	"cmp"
	"strconv"

	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

func cmdClaim(a Args, s *missions.App) (any, error) {
	h, step, _ := stepArgs(a)
	return s.Claim(h, step, missions.RunSpec{Actor: cmp.Or(a.Get("agent"), missions.DefaultActor()), SessionID: a.Get("session-id"), Cwd: a.Get("cwd"), Take: a.Has("take")})
}

func cmdWorkspace(a Args, s *missions.App) (any, error) {
	return s.Workspace(a.At(1), a.Get("cwd"), a.Get("base"), a.Get("root"))
}

func cmdAttach(a Args, s *missions.App) (any, error) {
	if a.Has("harness") {
		h, step, _ := stepArgs(a)
		pid, _ := strconv.Atoi(a.Get("pid"))
		return s.AttachHarness(h, step, missions.HarnessAttach{Harness: a.Get("harness"), SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), PID: pid, Actor: a.Get("agent"), Run: runArg(a), Take: a.Has("take")})
	}
	return s.Attach(a.At(1), mission.PiAttachment{SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), Cwd: a.Get("cwd"), Workspace: a.Get("workspace"), Pane: a.Get("pane"), Agent: a.Get("agent"), Run: runArg(a)})
}
