package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

type openView struct {
	Handle  string    `json:"handle"`
	Step    string    `json:"step"`
	Run     string    `json:"run"`
	Action  string    `json:"action"`
	Command string    `json:"command,omitempty"`
	Machine string    `json:"machine"`
	Window  string    `json:"window,omitempty"`
	Steps   []stepRow `json:"steps"`
	Graph   stepGraph `json:"graph"`
}

func (s *App) open(h, stepID, runID string, run bool) (openView, error) {
	out := openView{Handle: h, Step: stepID}
	r, e := s.load(h)
	if e != nil {
		return out, e
	}
	out.Steps = s.rowsOf(r)
	out.Graph = graphOf(out.Steps)
	a, e := runToOpen(r, stepID, runID)
	if e != nil {
		return out, e
	}
	out.Step, out.Run, out.Machine = a.Step, a.ID, a.Machine
	if a.Machine != s.Catalog.Machine() {
		out.Action = "remote"
		out.Command = fmt.Sprintf("ssh %s mission open %s %s %s", a.Machine, h, a.Step, a.ID)
		return out, nil
	}
	v, e := s.claimOf(a)
	if e != nil {
		s.ledgerBusLog(r, a.ID, e)
	}
	if v.State == claimLive && a.Seat != nil && a.Seat.Mux == "rex" && a.Seat.Block != "" {
		session, e := rexSessionOf(a.Seat)
		if e != nil {
			return out, e
		}
		if _, e := rexAPI("session.focus_block", map[string]any{"session_id": session, "block_id": a.Seat.Block}); e != nil {
			return out, rexProblem("session.focus_block", e)
		}
		out.Action, out.Window = "focused", a.Seat.Window
		return out, nil
	}
	command, transcript := s.reopenCommand(r, a)
	if command == "" {
		return out, mission.Problem("not_found", "run %s has no session to resume and no transcript to read", a.ID)
	}
	out.Command, out.Action = command, "print"
	if e != nil && !transcript {
		return out, nil
	}
	seat := seatFromEnv()
	if seat == nil {
		return out, nil
	}
	shell := loginShell()
	line := "exec " + command
	if !run && !transcript {
		line = fmt.Sprintf("printf '%%s\\n' %s; exec %s -l", shellQuote("Resume with: "+command), shellQuote(shell))
	}
	session, e := rexSessionOf(seat)
	if e != nil {
		return out, e
	}
	label := fmt.Sprintf("%s %s %s", r.Mission.Slug, a.Step, a.Agent)
	w, e := rexAPI("session.new_window", map[string]any{
		"session_id":   session,
		"window_label": label,
		"layout": map[string]any{"block": map[string]any{"flavor": terminalFlavor, "label": label,
			"options": map[string]any{"command": []any{shell, "-l", "-c", line}, "cwd": a.Cwd, "shell": filepath.Base(shell)}}},
	})
	if e != nil {
		return out, rexProblem("session.new_window", e)
	}
	out.Action, out.Window = "window", text(w["window_id"])
	if transcript {
		out.Action = "transcript"
	}
	return out, nil
}

func runToOpen(r mission.Record, stepID, runID string) (mission.Attempt, error) {
	if runID != "" {
		a, e := mission.FindAttempt(&r.State, runID)
		if e != nil {
			return mission.Attempt{}, e
		}
		return *a, nil
	}
	if stepID == "" {
		stepID = r.State.Current
	}
	for i := len(r.State.Attempts) - 1; i >= 0; i-- {
		if a := r.State.Attempts[i]; a.Step == stepID {
			return a, nil
		}
	}
	return mission.Attempt{}, mission.Problem("not_found", "%s has no runs to open", platform.Fallback(stepID, r.Handle))
}

func (s *App) reopenCommand(r mission.Record, a mission.Attempt) (string, bool) {
	if hs, e := harnessNamed(a.Harness); e == nil && hs.canResume() && a.SessionID != "" {
		argv := []string{}
		for _, part := range expand(hs.Resume, map[string]string{"session": a.SessionID, "message": ""}) {
			if part != "" {
				argv = append(argv, shellWord(part))
			}
		}
		return strings.Join(argv, " "), false
	}
	for _, p := range []string{a.SessionFile, s.vaultFile(r, a.Transcript), s.vaultFile(r, filepath.Join(filepath.Dir(a.Artifact), "session.log"))} {
		if p == "" {
			continue
		}
		if _, e := os.Stat(p); e == nil {
			return "less " + shellWord(p), true
		}
	}
	return "", false
}

func (s *App) vaultFile(r mission.Record, rel string) string {
	if rel == "" || rel == "." {
		return ""
	}
	p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, rel)
	if e != nil {
		return ""
	}
	return p
}

func rexSessionOf(seat *mission.Seat) (string, error) {
	if seat.Block != "" {
		v, e := rexAPI("target.resolve", map[string]any{"kinds": []any{"session"}, "queries": []any{seat.Block}})
		if e != nil {
			return "", rexProblem("target.resolve", e)
		}
		results, _ := v["results"].([]any)
		if len(results) == 1 {
			r, _ := results[0].(map[string]any)
			t, _ := r["target"].(map[string]any)
			if id := text(t["session_id"]); id != "" {
				return id, nil
			}
		}
	}
	if seat.Session != "" {
		return rexSessionID(seat.Session), nil
	}
	return "", mission.Problem("rex_error", "rex has no session holding block %q, and REX_SESSION is unset", seat.Block)
}

func rexSessionID(label string) string {
	if ids, e := rexSessions(); e == nil && ids[label] != "" {
		return ids[label]
	}
	return label
}

func cmdOpen(a platform.Args, s *App) (any, error) {
	h, step, rest := stepArgs(a)
	run := ""
	if len(rest) > 0 {
		run = rest[0]
	}
	out, err := s.open(h, step, run, a.Has("go"))
	if problem, ok := err.(*mission.DomainError); ok && problem.Code == "not_found" && a.Has("json") && run == "" && !a.Has("go") {
		for _, row := range out.Steps {
			if step == "" || row.Step == step {
				out.Action = "steps"
				return out, nil
			}
		}
	}
	return out, err
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:@=+,-]+$`)

func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return shellQuote(s)
}
