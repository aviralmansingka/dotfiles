package main

import (
	"cmp"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/domain/mission"
)

func runArg(a Args) string {
	return cmp.Or(a.Get("attempt"), cmp.Or(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT")))
}

func handleArg(a Args) string {
	return cmp.Or(a.At(1), os.Getenv("MISSION_HANDLE"))
}

func cmdProgress(a Args, s *app) (any, error) {
	return s.reports().Progress(handleArg(a), runArg(a), a.Get("actor"), mission.Progress{ID: a.Get("event-id"), Status: mission.ProgressStatus(a.Get("status")), Summary: a.Get("summary"), Next: a.Get("next"), Blocker: a.Get("blocker")}, a.Flags["evidence"], claims.JudgeRef{ID: a.Get("session-id"), File: a.Get("session-file")})
}

func cmdHeartbeat(a Args, s *app) (any, error) {
	h, run := handleArg(a), runArg(a)
	if e := s.claims().Beat(h, run); e != nil {
		return nil, e
	}
	return map[string]string{"handle": h, "run": run, "claim": claims.ClaimLive}, nil
}

func cmdHook(a Args, s *app) (any, error) {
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
	r, e := s.reports().Hook(cmp.Or(a.Get("handle"), os.Getenv("MISSION_HANDLE")), runArg(a), ev)
	if e != nil {
		return nil, e
	}
	return map[string]any{"handle": r.Handle, "revision": r.State.Revision, "attempt": runArg(a), "event_type": ev.Type}, nil
}

func cmdComplete(a Args, s *app) (any, error) {
	b, e := ledger.ReadBriefing(a.Get("brief"), "complete")
	if e != nil {
		return nil, e
	}
	h, step, _ := stepArgs(a)
	return s.verifier().Complete(h, step, verify.CompleteReq{Run: runArg(a), Evidence: a.Flags["evidence"], Note: a.Get("note"), Actor: a.Get("actor"), Cwd: a.Get("cwd"), Briefing: b})
}

func cmdFail(a Args, s *app) (any, error) {
	b, e := ledger.ReadBriefing(a.Get("brief"), "fail")
	if e != nil {
		return nil, e
	}
	h, step, _ := stepArgs(a)
	return s.verifier().Fail(h, step, runArg(a), a.Get("note"), b)
}

func cmdRelease(a Args, s *app) (any, error) {
	h, step, _ := stepArgs(a)
	return s.claims().Release(h, step, runArg(a), a.Get("note"))
}

func cmdReopen(a Args, s *app) (any, error) {
	h, step, _ := stepArgs(a)
	if step == "" {
		return s.sorties().ReopenMission(a.At(1), a.Get("from"), busProfile(a))
	}
	return nil, mission.Problem("usage", "reopen takes a mission; retry a step with mission retry %s %s --note TEXT", h, step)
}

func cmdRetry(a Args, s *app) (any, error) {
	h, step, rest := stepArgs(a)
	if h == "" || step == "" || len(rest) != 0 || strings.TrimSpace(a.Get("note")) == "" {
		return nil, mission.Problem("usage", "retry needs a step and a note: mission retry STEP --note TEXT")
	}
	if e := ownRetry(a, s, h, step); e != nil {
		return nil, e
	}
	return s.runs().Retry(h, step, busProfile(a), a.Get("note"))
}

func cmdCancel(a Args, s *app) (any, error) { return s.sorties().Cancel(a.At(1), a.Get("note")) }

func cmdStop(a Args, s *app) (any, error) {
	return s.sorties().Stop(a.At(1), a.Get("note"), busProfile(a))
}

func cmdPark(a Args, s *app) (any, error) {
	h, target := a.At(1), a.Get("on")
	if h == "" || target == "" || len(a.Pos) > 2 {
		return nil, mission.Problem("usage", "park needs a mission and a target: mission park REPO/SLUG --on TARGET --note TEXT [--check-every 10m]")
	}
	return s.parking().Park(h, target, a.Get("note"), a.Get("check-every"), busProfile(a))
}

func cmdUnpark(a Args, s *app) (any, error) {
	h := a.At(1)
	if h == "" || len(a.Pos) > 2 {
		return nil, mission.Problem("usage", "unpark needs a mission: mission unpark REPO/SLUG --note TEXT")
	}
	return s.parking().Unpark(h, a.Get("note"), busProfile(a))
}

func cmdResume(a Args, s *app) (any, error) { return s.sorties().Resume(a.At(1), busProfile(a)) }

func cmdCaptain(a Args, s *app) (any, error) {
	n, e := strconv.Atoi(a.Get("sortie"))
	if e != nil {
		return nil, mission.Problem("usage", "captain needs --sortie N")
	}
	return s.captains().SuperviseCaptain(a.At(1), n, a.Has("headless"), a.Has("resume"))
}

func cmdRun(a Args, s *app) (any, error) {
	h, step, _ := stepArgs(a)
	return s.runs().Run(h, harness.Run{Step: step, Harness: a.Get("harness"), Model: a.Get("model"), Agent: a.Get("agent"), Cwd: a.Get("cwd"), Headless: a.Has("headless"), Fresh: a.Has("fresh"), Take: a.Has("take"), Here: a.Has("here"), Resume: a.Has("resume"), Extra: a.Command})
}
