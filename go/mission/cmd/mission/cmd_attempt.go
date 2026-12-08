package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func runArg(a platform.Args) string {
	return platform.Fallback(a.Get("attempt"), platform.Fallback(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT")))
}

func handleArg(a platform.Args) string {
	return platform.Fallback(a.At(1), os.Getenv("MISSION_HANDLE"))
}

var stderr io.Writer = os.Stderr

func deprecated(old, replacement string) {
	fmt.Fprintf(stderr, "mission: %s is deprecated and will be removed next release; use: %s\n", old, replacement)
}

func cmdProgress(a platform.Args, s *App) (any, error) {
	return s.progress(handleArg(a), runArg(a), a.Get("actor"), mission.Progress{ID: a.Get("event-id"), Status: a.Get("status"), Summary: a.Get("summary"), Next: a.Get("next"), Blocker: a.Get("blocker")}, a.Flags["evidence"], judgeRef{ID: a.Get("session-id"), File: a.Get("session-file")})
}

func cmdSettle(a platform.Args, s *App) (any, error) {
	deprecated("mission settle", "nothing: a run's claim is released when its process exits")
	return s.load(handleArg(a))
}

func cmdHeartbeat(a platform.Args, s *App) (any, error) {
	h, run := handleArg(a), runArg(a)
	if e := s.beat(h, run); e != nil {
		return nil, e
	}
	return map[string]string{"handle": h, "run": run, "claim": claimLive}, nil
}

func cmdHook(a platform.Args, s *App) (any, error) {
	ev := mission.Event{Type: a.At(1), ID: a.Get("event-id"), SessionID: a.Get("session-id"), SessionFile: a.Get("session-file"), Tool: a.Get("tool"), Summary: a.Get("message"), Model: a.Get("model"), Pane: a.Get("pane"), Workspace: a.Get("workspace"), Quiescent: a.Has("quiescent")}
	if a.Has("stdin") {
		b, e := io.ReadAll(io.LimitReader(os.Stdin, 65537))
		if e != nil {
			return nil, e
		}
		if len(b) > 65536 {
			return nil, mission.Problem("too_large", "hook input exceeds 64 KiB")
		}
		if e = json.Unmarshal(b, &ev); e != nil {
			return nil, e
		}
	}
	r, e := s.hook(platform.Fallback(a.Get("handle"), os.Getenv("MISSION_HANDLE")), runArg(a), ev)
	if e != nil {
		return nil, e
	}
	return map[string]any{"handle": r.Handle, "revision": r.State.Revision, "attempt": runArg(a), "event_type": ev.Type}, nil
}

func ownerFlag(a platform.Args, replacement string) {
	if a.Has("owner") {
		deprecated("--owner", replacement)
	}
}

func cmdComplete(a platform.Args, s *App) (any, error) {
	ownerFlag(a, "mission complete REPO/SLUG STEP")
	h, step, _ := stepArgs(a)
	return s.complete(h, step, completeReq{Run: runArg(a), Evidence: a.Flags["evidence"], Note: a.Get("note"), Actor: a.Get("actor"), Cwd: a.Get("cwd")})
}

func cmdFinish(cmd string, a platform.Args, s *App) (any, error) {
	if cmd == "fail" {
		ownerFlag(a, "mission fail REPO/SLUG STEP --note TEXT")
		h, step, _ := stepArgs(a)
		return s.fail(h, step, runArg(a), a.Get("note"))
	}
	return cmdComplete(a, s)
}

func cmdRelease(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	return s.release(h, step, runArg(a), a.Get("note"))
}

func cmdReopen(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	r, e := s.reopenStep(h, step)
	if e != nil {
		return nil, e
	}
	return viewOf(r), nil
}

func cmdCancel(a platform.Args, s *App) (any, error) { return s.cancel(a.At(1), a.Get("note")) }

func cmdRetry(a platform.Args, s *App) (any, error) { return s.retry(a.At(1)) }

func cmdRepair(a platform.Args, s *App) (any, error) { return s.repair(a.At(1)) }

func cmdAbandon(a platform.Args, s *App) (any, error) {
	ownerFlag(a, "mission release REPO/SLUG STEP")
	return s.release(handleArg(a), "", runArg(a), a.Get("note"))
}

func cmdRun(a platform.Args, s *App) (any, error) {
	if a.Has("harness") {
		h, step, _ := stepArgs(a)
		return s.runHarness(h, harnessRun{Step: step, Harness: a.Get("harness"), Agent: a.Get("agent"), Cwd: a.Get("cwd"), Headless: a.Has("headless"), Fresh: a.Has("fresh"), Take: a.Has("take"), Here: a.Has("here"), Extra: a.Command})
	}
	h, step, _ := stepArgs(a)
	if step != "" {
		h += "/" + step
	}
	return runAgent(s, h, a.Get("agent"), a.Get("cwd"), a.Command)
}
