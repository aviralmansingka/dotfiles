package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

const terminalFlavor = "com.superlogical.terminal.shell"

var rexAPI = rexCall

func rexCall(method string, args map[string]any) (map[string]any, error) {
	b, e := json.Marshal(args)
	if e != nil {
		return nil, e
	}
	var out, errOut bytes.Buffer
	cmd := exec.Command("rex", "api", "call", method, string(b))
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if e := cmd.Run(); e != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = e.Error()
		}
		return nil, errors.New(msg)
	}
	var v map[string]any
	if e := json.Unmarshal(out.Bytes(), &v); e != nil {
		return nil, fmt.Errorf("rex answered %s with something that is not one JSON object: %w", method, e)
	}
	return v, nil
}

type rexSeat struct{}

func (rexSeat) mux() string { return "rex" }

func (rexSeat) sessions() (map[string]string, error) {
	v, e := rexAPI("session.list", map[string]any{})
	if e != nil {
		return nil, rexProblem("session.list", e)
	}
	out := map[string]string{}
	list, _ := v["sessions"].([]any)
	for _, s := range list {
		m, ok := s.(map[string]any)
		if !ok {
			continue
		}
		if label, id := text(m["label"]), text(m["session_id"]); label != "" && id != "" {
			out[label] = id
		}
	}
	return out, nil
}

func (rexSeat) ensureSession(label, window, _ string) (string, error) {
	args := map[string]any{"label": label}
	if window != "" {
		args["initial_windows"] = []any{map[string]any{"window_label": window, "layout": shellLayout("")}}
	}
	v, e := rexAPI("session.create", args)
	if e != nil {
		return "", rexProblem("session.create", e)
	}
	id := text(v["session_id"])
	if id == "" {
		return "", mission.Problem("rex_error", "rex created session %q without returning its id", label)
	}
	return id, nil
}

func (rexSeat) window(sessionID, label string) (seatWindow, error) {
	return captainSeat(sessionID, label)
}

func (rexSeat) focus(sessionID, windowID string) error {
	if _, e := rexAPI("session.focus_window", map[string]any{"session_id": sessionID, "window_id": windowID}); e != nil {
		return rexProblem("session.focus_window", e)
	}
	return nil
}

func (rexSeat) clear(sessionID, windowID string) error {
	if _, e := rexAPI("session.close_window", map[string]any{"session_id": sessionID, "window_id": windowID}); e != nil && !isRexNotFound(e) {
		return rexProblem("session.close_window", e)
	}
	return nil
}

func (rexSeat) place(p Plan, sessionID string) (seatIdentity, error) {
	window, block, e := seatCaptain(p, sessionID)
	if e != nil {
		return seatIdentity{}, e
	}
	return seatIdentity{Window: window, Pane: block}, nil
}

func captainSeat(sessionID, label string) (seatWindow, error) {
	v, e := rexAPI("session.view", map[string]any{"session_id": sessionID})
	if e != nil {
		return seatWindow{}, rexProblem("session.view", e)
	}
	windows, _ := v["windows"].([]any)
	for _, w := range windows {
		m, ok := w.(map[string]any)
		if !ok || text(m["label"]) != label {
			continue
		}
		s := seatWindow{Window: text(m["window_id"]), Block: rootBlock(m)}
		if s.Block == "" {
			return s, nil
		}
		if s.Live, e = captainRuns(sessionID, s.Block); e != nil {
			return seatWindow{}, e
		}
		return s, nil
	}
	return seatWindow{}, nil
}

func rootBlock(w map[string]any) string {
	layers, _ := w["layers"].([]any)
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

func captainRuns(sessionID, blockID string) (bool, error) {
	v, e := rexAPI("block.method", map[string]any{"session_id": sessionID, "block_id": blockID, "method": "process"})
	if e != nil {
		if isRexNotFound(e) {
			return false, nil
		}
		return false, rexProblem("block.method", e)
	}
	if v["last_exit"] != nil {
		return false, nil
	}
	return reportsPi(v), nil
}

func reportsPi(v map[string]any) bool {
	procs := []any{v["foreground"]}
	if a, ok := v["ancestors"].([]any); ok {
		procs = append(procs, a...)
	}
	for _, p := range procs {
		if m, ok := p.(map[string]any); ok && isPiProcess(m) {
			return true
		}
	}
	return false
}

func isRexNotFound(e error) bool {
	msg := strings.ToLower(e.Error())
	return strings.Contains(msg, "not_found") || strings.Contains(msg, "not found")
}

func shellLayout(cwd string) map[string]any {
	options := map[string]any{}
	if cwd != "" {
		options["cwd"] = cwd
	}
	return map[string]any{"block": map[string]any{"flavor": terminalFlavor, "options": options}}
}

func captainLayout(p Plan) map[string]any {
	return map[string]any{"block": map[string]any{
		"flavor":  terminalFlavor,
		"label":   p.CaptainWindow,
		"options": map[string]any{"command": captainCommand(p), "cwd": p.Cwd, "shell": filepath.Base(loginShell())},
	}}
}

func captainCommand(p Plan) []any {
	return []any{loginShell(), "-l", "-c", captainExecLine(p)}
}

func waitForCaptain(sessionID, blockID string) (map[string]any, bool, error) {
	deadline := time.Now().Add(seatStartWait)
	var last map[string]any
	for {
		v, e := rexAPI("block.method", map[string]any{
			"session_id": sessionID,
			"block_id":   blockID,
			"method":     "process",
		})
		if e != nil {
			return last, false, rexProblem("block.method", e)
		}
		last, _ = v["foreground"].(map[string]any)
		if reportsPi(v) {
			return last, true, nil
		}
		if !time.Now().Before(deadline) {
			return last, false, nil
		}
		time.Sleep(seatPoll)
	}
}

func seatFailure(block, window string, fg map[string]any) error {
	return mission.Problem("rex_error", "the captain never took the seat: block %s in window %s still runs %s after the window ran its command", block, window, foregroundName(fg))
}

const seatVerifyTries = 2

func seatCaptain(p Plan, sessionID string) (string, string, error) {
	v, e := rexAPI("session.new_window", map[string]any{
		"session_id":   sessionID,
		"window_label": p.CaptainWindow,
		"layout":       captainLayout(p),
	})
	if e != nil {
		return "", "", rexProblem("session.new_window", e)
	}
	window := text(v["window_id"])
	if window == "" {
		return "", "", mission.Problem("rex_error", "rex created window %q without returning its id", p.CaptainWindow)
	}
	block := seatedBlock(v)
	if block == "" {
		return "", "", mission.Problem("rex_error", "rex created window %q without returning its block id", p.CaptainWindow)
	}
	if e := verifyCaptain(sessionID, block, window); e != nil {
		return "", "", e
	}
	return window, block, nil
}

func verifyCaptain(sessionID, block, window string) error {
	var fg map[string]any
	for attempt := 0; attempt < seatVerifyTries; attempt++ {
		started := false
		var e error
		if fg, started, e = waitForCaptain(sessionID, block); e != nil {
			return e
		}
		if started {
			return nil
		}
	}
	return seatFailure(block, window, fg)
}

func seatedBlock(v map[string]any) string {
	if ids, ok := v["block_ids"].([]any); ok && len(ids) > 0 {
		if id := text(ids[0]); id != "" {
			return id
		}
	}
	return rootBlock(v)
}

func captainExecLine(p Plan) string {
	return seatExecLine(p, "REX_SESSION="+p.Session)
}

func rexProblem(method string, e error) error {
	return mission.Problem("rex_error", "rex %s failed: %v", method, e)
}
