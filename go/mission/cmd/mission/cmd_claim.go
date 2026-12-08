package main

import (
	"strconv"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func cmdClaim(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	return s.claim(h, step, runSpec{Actor: platform.Fallback(a.Get("agent"), defaultActor()), SessionID: a.Get("session-id"), Cwd: a.Get("cwd"), Take: a.Has("take")})
}

func cmdPickup(a platform.Args, s *App) (any, error) {
	return s.pickup(a.Get("repo"), a.Get("agent"))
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
	return s.attach(a.At(1), mission.PiAttachment{SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), Cwd: a.Get("cwd"), Workspace: a.Get("workspace"), Pane: a.Get("pane"), Agent: a.Get("agent"), LaunchID: a.Get("launch-id"), Run: runArg(a)})
}

func cmdLaunch(a platform.Args, s *App) (any, error) {
	if a.Has("release") {
		return s.releaseLaunch(a.At(1), a.Get("launch-id"))
	}
	if a.Has("ack") {
		return s.ack(a.At(1))
	}
	return s.launch(a.At(1), a.Get("session-file"), a.Get("launch-id"))
}
