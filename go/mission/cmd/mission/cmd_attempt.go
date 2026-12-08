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

func deprecated(old, replacement string) {
	fmt.Fprintf(os.Stderr, "mission: %s is deprecated and will be removed next release; use: %s\n", old, replacement)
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
	return s.complete(handleArg(a), a.At(2), completeReq{Run: runArg(a), Evidence: a.Flags["evidence"], Note: a.Get("note"), Actor: a.Get("actor"), Cwd: a.Get("cwd")})
}

func cmdFinish(cmd string, a platform.Args, s *App) (any, error) {
	if cmd == "fail" {
		ownerFlag(a, "mission fail REPO/SLUG STEP --note TEXT")
		return s.fail(handleArg(a), a.At(2), runArg(a), a.Get("note"))
	}
	return cmdComplete(a, s)
}

func cmdRelease(a platform.Args, s *App) (any, error) {
	return s.release(handleArg(a), a.At(2), runArg(a), a.Get("note"))
}

func cmdRetry(a platform.Args, s *App) (any, error) { return s.retry(a.At(1)) }

func cmdRepair(a platform.Args, s *App) (any, error) { return s.repair(a.At(1)) }

func cmdAbandon(a platform.Args, s *App) (any, error) {
	ownerFlag(a, "mission release REPO/SLUG STEP")
	return s.release(handleArg(a), "", runArg(a), a.Get("note"))
}

func cmdRun(a platform.Args, s *App) (any, error) {
	return runAgent(s, a.At(1), a.Get("agent"), a.Get("cwd"), a.Command)
}
