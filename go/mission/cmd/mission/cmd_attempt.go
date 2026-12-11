package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func runArg(a platform.Args) string {
	return platform.Fallback(a.Get("attempt"), platform.Fallback(os.Getenv("MISSION_RUN"), os.Getenv("MISSION_ATTEMPT")))
}

func handleArg(a platform.Args) string {
	return platform.Fallback(a.At(1), os.Getenv("MISSION_HANDLE"))
}

func cmdProgress(a platform.Args, s *App) (any, error) {
	return s.progress(handleArg(a), runArg(a), a.Get("actor"), mission.Progress{ID: a.Get("event-id"), Status: a.Get("status"), Summary: a.Get("summary"), Next: a.Get("next"), Blocker: a.Get("blocker")}, a.Flags["evidence"], judgeRef{ID: a.Get("session-id"), File: a.Get("session-file")})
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

func cmdComplete(a platform.Args, s *App) (any, error) {
	b, e := readBriefing(a.Get("brief"), "complete")
	if e != nil {
		return nil, e
	}
	h, step, _ := stepArgs(a)
	return s.complete(h, step, completeReq{Run: runArg(a), Evidence: a.Flags["evidence"], Note: a.Get("note"), Actor: a.Get("actor"), Cwd: a.Get("cwd"), Briefing: b})
}

func cmdFail(a platform.Args, s *App) (any, error) {
	b, e := readBriefing(a.Get("brief"), "fail")
	if e != nil {
		return nil, e
	}
	h, step, _ := stepArgs(a)
	return s.fail(h, step, runArg(a), a.Get("note"), b)
}

func cmdRelease(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	return s.release(h, step, runArg(a), a.Get("note"))
}

func cmdReopen(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	if step == "" {
		return s.reopenMission(a.At(1), a.Get("from"), busProfile(a))
	}
	return nil, mission.Problem("usage", "reopen takes a mission; retry a step with mission retry %s %s --note TEXT", h, step)
}

func cmdRetry(a platform.Args, s *App) (any, error) {
	h, step, rest := stepArgs(a)
	if h == "" || step == "" || len(rest) != 0 || trimNote(a.Get("note")) == "" {
		return nil, mission.Problem("usage", "retry needs a step and a note: mission retry STEP --note TEXT")
	}
	return s.retryStep(h, step, busProfile(a), trimNote(a.Get("note")))
}

func cmdCancel(a platform.Args, s *App) (any, error) { return s.cancel(a.At(1), a.Get("note")) }

func cmdStart(a platform.Args, s *App) (any, error) { return s.start(a.At(1), busProfile(a)) }

func cmdStop(a platform.Args, s *App) (any, error) {
	return s.stop(a.At(1), a.Get("note"), busProfile(a))
}

func cmdResume(a platform.Args, s *App) (any, error) { return s.resume(a.At(1), busProfile(a)) }

func cmdCaptain(a platform.Args, s *App) (any, error) {
	n, e := strconv.Atoi(a.Get("sortie"))
	if e != nil {
		return nil, mission.Problem("usage", "captain needs --sortie N")
	}
	return s.superviseCaptain(a.At(1), n, a.Has("headless"), a.Has("resume"))
}

func cmdRun(a platform.Args, s *App) (any, error) {
	if !a.Has("harness") && len(a.Command) == 0 {
		return runFromLabels(a, s)
	}
	h, step, _ := stepArgs(a)
	r, e := s.load(h)
	if e != nil {
		return nil, e
	}
	agent := platform.Fallback(a.Get("agent"), labeledRun(r, step).Agent)
	if a.Has("harness") {
		return s.runHarness(h, harnessRun{Step: step, Harness: a.Get("harness"), Model: a.Get("model"), Agent: agent, Cwd: a.Get("cwd"), Headless: a.Has("headless"), Fresh: a.Has("fresh"), Take: a.Has("take"), Here: a.Has("here"), Resume: a.Has("resume"), Extra: a.Command})
	}
	if step != "" {
		h += "/" + step
	}
	return runAgent(s, h, agent, a.Get("cwd"), a.Command)
}

func runFromLabels(a platform.Args, s *App) (any, error) {
	h, step, _ := stepArgs(a)
	r, e := s.load(h)
	if e != nil {
		return nil, e
	}
	if step == "" {
		next, e := mission.NextStep(r.Mission, r.State)
		if e != nil {
			return nil, e
		}
		step = next.ID
	}
	if _, e = stepIndex(r.Mission, step); e != nil {
		return nil, e
	}
	req := labeledRun(r, step)
	req.Model, req.Agent, req.Cwd = platform.Fallback(a.Get("model"), req.Model), platform.Fallback(a.Get("agent"), req.Agent), a.Get("cwd")
	req.Headless, req.Fresh, req.Take = a.Has("headless") || seatFromEnv() == nil && !platform.Terminal(), a.Has("fresh"), a.Has("take")
	return s.runHarness(h, req)
}

func labeledRun(r mission.Record, step string) harnessRun {
	return harnessRun{Step: step, Harness: stepLabel(r, step, "harness", "pi"), Model: stepLabel(r, step, "model", ""), Agent: fmt.Sprintf("trooper-%s-%d", r.Mission.Slug, len(r.State.Attempts)+1)}
}
