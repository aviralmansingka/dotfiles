package runrail

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const terminalFlavor = "com.superlogical.terminal.shell"

type Rex interface {
	Call(method string, args map[string]any) (map[string]any, error)
	Run(args ...string) ([]byte, error)
}

type Bounds struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func (b Bounds) args() map[string]any {
	return map[string]any{"x": b.X, "y": b.Y, "w": b.W, "h": b.H}
}

type Place struct {
	Session string `json:"session"`
	Window  string `json:"window"`
}

type Layer struct {
	ID    string
	Block string
	Label string
	State string
}

type Status struct {
	Idle bool
	Exit *int
}

type Shells struct {
	Rex   Rex
	Place Place
	Shell string
}

func (s Shells) Open(label, cwd string, at Bounds, focus bool, command []string) (Layer, error) {
	if command == nil {
		command = []string{s.Shell, "-l", "-i"}
	}
	options := map[string]any{"command": anys(command), "shell": filepath.Base(s.Shell)}
	if cwd != "" {
		options["cwd"] = cwd
	}
	v, err := s.Rex.Call("session.new_layer", map[string]any{
		"session_id": s.Place.Session,
		"window_id":  s.Place.Window,
		"bounds":     at.args(),
		"focus":      focus,
		"layout":     map[string]any{"block": map[string]any{"flavor": terminalFlavor, "label": label, "options": options}},
	})
	if err != nil {
		return Layer{}, fmt.Errorf("rex float did not open: %w", err)
	}
	l := Layer{ID: text(v["layer_id"]), Label: label, State: "normal"}
	if ids, ok := v["block_ids"].([]any); ok && len(ids) > 0 {
		l.Block = text(ids[0])
	}
	if l.Block == "" {
		return Layer{}, errors.New("rex opened the float without returning its block id")
	}
	return l, nil
}

func (s Shells) SetState(l Layer, state string, focus bool) error {
	if l.ID == "" {
		return nil
	}
	_, err := s.Rex.Call("session.set_layer_state", map[string]any{"session_id": s.Place.Session, "layer_id": l.ID, "state": state, "focus": focus})
	return err
}

func (s Shells) Focus(l Layer) error {
	_, err := s.Rex.Call("session.focus_block", map[string]any{"session_id": s.Place.Session, "block_id": l.Block})
	return err
}

func (s Shells) Type(l Layer, script string) error {
	if strings.Contains(script, "\n") {
		script = "\x1b[200~" + strings.ReplaceAll(script, "\x1b[201~", "") + "\x1b[201~"
	}
	if _, err := s.Rex.Run("send", "-s", s.Place.Session, "-b", l.Block, "--", script); err != nil {
		return err
	}
	_, err := s.Rex.Run("send-key", "-s", s.Place.Session, "-b", l.Block, "enter")
	return err
}

func (s Shells) Interrupt(l Layer) error {
	_, err := s.Rex.Run("send", "-s", s.Place.Session, "-b", l.Block, "--", "\x03")
	return err
}

func (s Shells) Status(l Layer) (Status, error) {
	out, err := s.Rex.Run("block", "call", "-s", s.Place.Session, "-b", l.Block, "process")
	if err != nil {
		return Status{}, err
	}
	var info struct {
		Foreground *struct {
			Name  string `json:"name"`
			Argv0 string `json:"argv0"`
			Path  string `json:"path"`
		} `json:"foreground"`
		LastExit *int `json:"last_exit"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return Status{}, fmt.Errorf("rex block call process answered %q: %w", strings.TrimSpace(string(out)), err)
	}
	idle := info.Foreground == nil
	if fg := info.Foreground; fg != nil {
		for _, name := range []string{fg.Name, fg.Argv0, fg.Path} {
			if name != "" {
				idle = strings.TrimPrefix(filepath.Base(name), "-") == filepath.Base(s.Shell)
				break
			}
		}
	}
	return Status{Idle: idle, Exit: info.LastExit}, nil
}

func (s Shells) Capture(l Layer) (string, error) {
	out, err := s.Rex.Run("capture", "-s", s.Place.Session, "-b", l.Block, "--trim", "--unwrap")
	return string(out), err
}

func (s Shells) Close(l Layer) error {
	_, err := s.Rex.Run("block", "close", "-s", s.Place.Session, l.Block)
	return err
}

func (s Shells) Floats() ([]Layer, error) {
	view, err := s.Rex.Call("session.view", map[string]any{"session_id": s.Place.Session})
	if err != nil {
		return nil, err
	}
	var out []Layer
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		if text(wm["window_id"]) != s.Place.Window {
			continue
		}
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			if text(lm["kind"]) != "floating" {
				continue
			}
			blocks, _ := lm["blocks"].([]any)
			for _, b := range blocks {
				bm, _ := b.(map[string]any)
				out = append(out, Layer{ID: text(lm["layer_id"]), Block: text(bm["block_id"]), Label: text(bm["label"]), State: text(lm["state"])})
			}
		}
	}
	return out, nil
}

func Locate(r Rex, block, session string) (Place, error) {
	if block == "" {
		return Place{}, errors.New("runs need Rex: REX_BLOCK is unset")
	}
	v, err := r.Call("target.resolve", map[string]any{"kinds": []any{"session"}, "queries": []any{block}})
	if err != nil {
		return Place{}, err
	}
	if results, _ := v["results"].([]any); len(results) == 1 {
		res, _ := results[0].(map[string]any)
		t, _ := res["target"].(map[string]any)
		if id := text(t["session_id"]); id != "" {
			session = id
		}
	}
	if session == "" {
		return Place{}, fmt.Errorf("rex has no session holding block %s", block)
	}
	view, err := r.Call("session.view", map[string]any{"session_id": session})
	if err != nil {
		return Place{}, err
	}
	windows, _ := view["windows"].([]any)
	for _, w := range windows {
		wm, _ := w.(map[string]any)
		layers, _ := wm["layers"].([]any)
		for _, l := range layers {
			lm, _ := l.(map[string]any)
			blocks, _ := lm["blocks"].([]any)
			for _, b := range blocks {
				bm, _ := b.(map[string]any)
				if text(bm["block_id"]) == block {
					return Place{Session: session, Window: text(wm["window_id"])}, nil
				}
			}
		}
	}
	return Place{}, fmt.Errorf("no rex window holds block %s", block)
}

func anys(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func text(v any) string {
	s, _ := v.(string)
	return s
}
