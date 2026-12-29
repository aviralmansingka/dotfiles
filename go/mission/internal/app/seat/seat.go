package seat

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/proc"
)

const TerminalFlavor = "com.superlogical.terminal.shell"

const (
	floatBase  = 0.1
	floatStep  = 0.03
	floatSteps = 6
	floatSize  = 0.7
)

type Rex interface {
	Call(method string, args map[string]any) (map[string]any, error)
}

type Seats struct {
	Homes
	Procs proc.Starter
	Files artifacts.Files
	Exe   string
}

func (s *Seats) SessionOf(seat *mission.Seat) (string, error) {
	if seat.Block != "" {
		if id, e := s.holding(seat.Block); e != nil || id != "" {
			return id, e
		}
	}
	if seat.Session != "" {
		return s.sessionID(seat.Session), nil
	}
	return "", mission.Problem("rex_error", "rex has no session holding block %q, and REX_SESSION is unset", seat.Block)
}

func (s *Seats) sessionID(label string) string {
	if ids, e := s.sessions(); e == nil && ids[label] != "" {
		return ids[label]
	}
	return label
}

func (s *Seats) sessions() (map[string]string, error) {
	v, e := s.Rex.Call("session.list", map[string]any{})
	if e != nil {
		return nil, rexProblem("session.list", e)
	}
	out := map[string]string{}
	list, _ := v["sessions"].([]any)
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if label, id := text(m["label"]), text(m["session_id"]); label != "" && id != "" {
			out[label] = id
		}
	}
	return out, nil
}

func (s *Seats) Window(session, label, name, cwd, line string) (window, block string, err error) {
	shell := LoginShell()
	v, e := s.Rex.Call("session.new_window", map[string]any{
		"session_id":   session,
		"window_label": label,
		"layout": map[string]any{"block": map[string]any{"flavor": TerminalFlavor, "label": name,
			"options": map[string]any{"command": []any{shell, "-l", "-c", line}, "cwd": cwd, "shell": filepath.Base(shell)}}},
	})
	if e != nil {
		return "", "", rexProblem("session.new_window", e)
	}
	return text(v["window_id"]), seatedBlock(v), nil
}

func (s *Seats) Tab(session, label, name, cwd, line string) (window, block string, err error) {
	view, e := s.Rex.Call("session.view", map[string]any{"session_id": session})
	if e != nil {
		return "", "", rexProblem("session.view", e)
	}
	window, anchor := tiledWindow(view, label)
	if anchor == "" {
		window, block, e = s.Window(session, label, name, cwd, line)
		if e == nil {
			s.adopt(session, block, floatsLeftIn(view, label))
		}
		return window, block, e
	}
	shell := LoginShell()
	v, e := s.Rex.Call("session.new_split", map[string]any{
		"session_id": session,
		"anchor_id":  anchor,
		"direction":  "horizontal",
		"side":       "before",
		"focus":      true,
		"layout": map[string]any{"block": map[string]any{"flavor": TerminalFlavor, "label": name,
			"options": map[string]any{"command": []any{shell, "-l", "-c", line}, "cwd": cwd, "shell": filepath.Base(shell)}}},
	})
	if e != nil {
		return "", "", rexProblem("session.new_split", e)
	}
	return window, seatedBlock(v), nil
}

func tiledWindow(view map[string]any, label string) (window, block string) {
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		if text(wm["label"]) != label {
			continue
		}
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			if text(lm["kind"]) != "tiled" {
				continue
			}
			blocks, _ := lm["blocks"].([]any)
			for _, b := range blocks {
				bm, _ := b.(map[string]any)
				if id := text(bm["block_id"]); id != "" {
					return text(wm["window_id"]), id
				}
			}
		}
	}
	return "", ""
}

func (s *Seats) Find(session, kind, query string) (string, bool) {
	v, e := s.Rex.Call("target.resolve", map[string]any{"kinds": []any{kind}, "queries": []any{query}, "scope": map[string]any{"session": session}})
	if e != nil {
		return "", false
	}
	results, _ := v["results"].([]any)
	if len(results) != 1 {
		return "", false
	}
	r, _ := results[0].(map[string]any)
	t, _ := r["target"].(map[string]any)
	if text(r["status"]) != "resolved" {
		return "", false
	}
	id := cmp.Or(text(t[kind+"_id"]), query)
	if kind == "block" && abandoned(s.Rex, session, id) {
		_, e = s.Rex.Call("block.close", map[string]any{"session_id": session, "block_id": id})
		return id, e != nil
	}
	return id, true
}

func abandoned(r Rex, session, block string) bool {
	restored, idle := shellIn(r, session, block)
	return restored && idle
}

func restored(r Rex, session, block string) bool {
	restored, _ := shellIn(r, session, block)
	return restored
}

func shellIn(r Rex, session, block string) (restored, idle bool) {
	v, e := r.Call("block.method", map[string]any{"session_id": session, "block_id": block, "method": "process"})
	if e != nil {
		return false, false
	}
	child, _ := v["child"].(map[string]any)
	front, _ := v["foreground"].(map[string]any)
	return strings.HasPrefix(text(child["argv0"]), "-"), child["pid"] == front["pid"]
}

func (s *Seats) Layout(session string) (map[string]any, error) {
	v, e := s.Rex.Call("session.view", map[string]any{"session_id": session})
	if e != nil {
		return nil, rexProblem("session.view", e)
	}
	return v, nil
}

func (s *Seats) Maximize(session string, at mission.Seat) error {
	if at.Layer != "" {
		if _, e := s.Rex.Call("session.set_layer_state", map[string]any{"session_id": session, "layer_id": at.Layer, "state": "normal", "focus": true}); e != nil {
			return rexProblem("session.set_layer_state", e)
		}
	}
	if _, e := s.Rex.Call("session.zoom_block", map[string]any{"session_id": session, "block_id": at.Block, "zoom": true}); e != nil {
		return rexProblem("session.zoom_block", e)
	}
	return nil
}

func (s *Seats) Overlay(session, window, label, cwd, line string) (mission.Seat, error) {
	shell := LoginShell()
	v, e := s.Rex.Call("session.new_layer", map[string]any{
		"session_id": session,
		"window_id":  window,
		"bounds":     map[string]any{"x": floatBase, "y": floatBase, "w": floatSize, "h": floatSize},
		"focus":      true,
		"layout": map[string]any{"block": map[string]any{"flavor": TerminalFlavor, "label": label,
			"options": map[string]any{"command": []any{shell, "-l", "-c", line}, "cwd": cwd, "shell": filepath.Base(shell)}}},
	})
	if e != nil {
		return mission.Seat{}, rexProblem("session.new_layer", e)
	}
	at := mission.Seat{Mux: "rex", Session: session, Window: window, Block: seatedBlock(v), Layer: text(v["layer_id"])}
	if at.Block == "" {
		return at, mission.Problem("rex_error", "rex opened %s without returning its block", label)
	}
	return at, s.Maximize(session, at)
}

func WindowLabelled(view map[string]any, label string) (window, block string) {
	return tiledWindow(view, label)
}

func Holding(view map[string]any, block string) (window, layer string) {
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			blocks, _ := lm["blocks"].([]any)
			for _, b := range blocks {
				bm, _ := b.(map[string]any)
				if text(bm["block_id"]) != block {
					continue
				}
				if text(lm["kind"]) == "floating" {
					return text(wm["window_id"]), text(lm["layer_id"])
				}
				return text(wm["window_id"]), ""
			}
		}
	}
	return "", ""
}

func (s *Seats) Focus(session, block string) error {
	if _, e := s.Rex.Call("session.focus_block", map[string]any{"session_id": session, "block_id": block}); e != nil {
		return rexProblem("session.focus_block", e)
	}
	return nil
}

func (s *Seats) Float(h string, a mission.Attempt, req harness.Run, anchor *mission.Seat) (mission.Seat, error) {
	session, e := s.SessionOf(anchor)
	if e != nil {
		return mission.Seat{}, e
	}
	view, e := s.Layout(session)
	if e != nil {
		return mission.Seat{}, e
	}
	window, _ := Holding(view, anchor.Block)
	if window = cmp.Or(window, anchor.Window); window == "" {
		return mission.Seat{}, mission.Problem("rex_error", "no rex window holds block %q", anchor.Block)
	}
	label := fmt.Sprintf("%s %s %s", strings.SplitN(h, "/", 2)[1], a.Step, a.Agent)
	at, e := s.Minimized(view, session, window, label, a.Cwd, s.RunLine(s.Exe, h, a, req))
	at.Session = cmp.Or(anchor.Session, session)
	return at, e
}

func (s *Seats) Minimized(view map[string]any, session, window, label, cwd, line string) (mission.Seat, error) {
	offset := floatBase + floatStep*float64(floatsIn(view, window)%floatSteps)
	shell := LoginShell()
	v, e := s.Rex.Call("session.new_layer", map[string]any{
		"session_id": session,
		"window_id":  window,
		"bounds":     map[string]any{"x": offset, "y": offset, "w": floatSize, "h": floatSize},
		"focus":      false,
		"layout": map[string]any{"block": map[string]any{"flavor": TerminalFlavor, "label": label,
			"options": map[string]any{"command": []any{shell, "-l", "-c", line}, "cwd": cwd, "shell": filepath.Base(shell)}}},
	})
	if e != nil {
		return mission.Seat{}, rexProblem("session.new_layer", e)
	}
	block, layer := seatedBlock(v), text(v["layer_id"])
	if block == "" {
		return mission.Seat{}, mission.Problem("rex_error", "rex created the float %q without returning its block id", label)
	}
	if layer != "" {
		if _, e := s.Rex.Call("session.set_layer_state", map[string]any{"session_id": session, "layer_id": layer, "state": "minimized"}); e != nil {
			return mission.Seat{}, rexProblem("session.set_layer_state", e)
		}
	}
	return mission.Seat{Mux: "rex", Session: session, Window: window, Block: block, Layer: layer}, nil
}

func (s *Seats) RunLine(exe, h string, a mission.Attempt, req harness.Run) string {
	parts := append([]string{"exec", "env", ledger.ShellQuote("MISSION_RUN=" + a.ID)}, ledger.ShellWords(ledger.StateEnv(s.Files.Root()))...)
	if actor := RunActor(a); actor != "" {
		parts = append(parts, ledger.ShellQuote("MISSION_ACTOR="+actor))
	}
	parts = append(parts, ledger.ShellQuote(exe), "run", ledger.ShellQuote(h), ledger.ShellQuote(a.Step), "--harness", ledger.ShellQuote(req.Harness), "--here")
	if req.Model != "" {
		parts = append(parts, "--model", ledger.ShellQuote(req.Model))
	}
	if req.Resume {
		parts = append(parts, "--resume")
	}
	if len(req.Extra) > 0 {
		parts = append(parts, "--")
		for _, x := range req.Extra {
			parts = append(parts, ledger.ShellQuote(x))
		}
	}
	return strings.Join(parts, " ")
}

func (s *Seats) Detach(r mission.Record, logPath string, env []string, args ...string) error {
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, filepath.ToSlash(logPath))
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(p), 0o700); e != nil {
		return e
	}
	log, e := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if e != nil {
		return e
	}
	defer log.Close()
	child, e := s.Procs.Start(context.Background(), proc.Spec{Argv: append([]string{s.Exe}, args...), Env: append(os.Environ(), env...), Stdout: log, Stderr: log, OwnSession: true})
	if e != nil {
		return e
	}
	go child.Wait()
	return nil
}

func RunActor(a mission.Attempt) string {
	if role, e := mission.RoleOf(a.Agent); e == nil && role != mission.RoleGeneral && role != mission.RoleCommander {
		return a.Agent
	}
	return os.Getenv("MISSION_ACTOR")
}

func LoginShell() string {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		if st, e := os.Stat(sh); e == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return sh
		}
	}
	return "/bin/sh"
}

func floatsIn(view map[string]any, window string) int {
	floating := 0
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		if text(wm["window_id"]) != window {
			continue
		}
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			if lm, _ := l.(map[string]any); text(lm["kind"]) == "floating" {
				floating++
			}
		}
	}
	return floating
}

func seatedBlock(v map[string]any) string {
	if ids, ok := v["block_ids"].([]any); ok && len(ids) > 0 {
		if id := text(ids[0]); id != "" {
			return id
		}
	}
	layers, _ := v["layers"].([]any)
	for _, l := range layers {
		lm, _ := l.(map[string]any)
		blocks, _ := lm["blocks"].([]any)
		for _, b := range blocks {
			bm, _ := b.(map[string]any)
			if id := text(bm["block_id"]); id != "" {
				return id
			}
		}
	}
	return ""
}

func rexProblem(method string, e error) error {
	return mission.Problem("rex_error", "rex %s failed: %v", method, e)
}

func text(v any) string {
	s, _ := v.(string)
	return s
}
