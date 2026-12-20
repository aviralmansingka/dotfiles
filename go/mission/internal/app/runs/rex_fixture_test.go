package runs

import (
	"fmt"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/rex"
	"mission.local/prototype/internal/app/seat"
)

var rexAPI = rex.CLI{}.Call

type rexSeam struct{}

func (rexSeam) Call(method string, args map[string]any) (map[string]any, error) {
	return rexAPI(method, args)
}

type rexFake struct {
	sessions []string
	windows  map[string][]string
	calls    []string
	log      [][2]any
	next     int
	blocks   map[string]string
	ids      map[string]string
	floats   []fakeFloat
	spawn    func(block string, options map[string]any)
}

type fakeFloat struct {
	session, window, layer, block, state string
	bounds                               any
}

func (f *rexFake) floatsIn(window string) []any {
	out := []any{}
	for _, l := range f.floats {
		if l.window == window {
			out = append(out, map[string]any{"layer_id": l.layer, "kind": "floating", "state": l.state, "bounds": l.bounds, "blocks": []any{map[string]any{"block_id": l.block}}})
		}
	}
	return out
}

func (f *rexFake) started(block string, a map[string]any) {
	if f.spawn == nil {
		return
	}
	layout, _ := a["layout"].(map[string]any)
	b, _ := layout["block"].(map[string]any)
	options, _ := b["options"].(map[string]any)
	f.spawn(block, options)
}

func newRexFake() *rexFake {
	return &rexFake{windows: map[string][]string{}, blocks: map[string]string{}, ids: map[string]string{}}
}

func (f *rexFake) id(kind string) string {
	f.next++
	return fmt.Sprintf("%s:%02d", kind, f.next)
}

func (f *rexFake) call(method string, a map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, method)
	f.log = append(f.log, [2]any{method, a})
	switch method {
	case "session.list":
		out := []any{}
		for _, label := range f.sessions {
			out = append(out, map[string]any{"label": label, "session_id": f.sessionID(label)})
		}
		return map[string]any{"sessions": out}, nil
	case "session.view":
		label := f.labelOf(text(a["session_id"]))
		out := []any{}
		for _, win := range f.windows[label] {
			id := f.windowID(label, win)
			out = append(out, map[string]any{
				"label":     win,
				"window_id": id,
				"layers": append([]any{map[string]any{
					"kind":   "tiled",
					"blocks": []any{map[string]any{"block_id": f.rootBlock(label, win)}},
				}}, f.floatsIn(id)...),
			})
		}
		return map[string]any{"label": label, "windows": out}, nil
	case "session.new_window":
		label := f.labelOf(text(a["session_id"]))
		win := text(a["window_label"])
		delete(f.ids, label+"/"+win)
		delete(f.blocks, label+"/"+win)
		f.windows[label] = append(f.windows[label], win)
		block := f.rootBlock(label, win)
		f.started(block, a)
		return map[string]any{"window_id": f.windowID(label, win), "block_ids": []any{block}}, nil
	case "session.new_layer":
		label, window := f.labelOf(text(a["session_id"])), text(a["window_id"])
		known := false
		for _, win := range f.windows[label] {
			known = known || f.windowID(label, win) == window
		}
		if !known {
			return nil, fmt.Errorf("window not found: %s (code=not_found)", window)
		}
		l := fakeFloat{session: label, window: window, layer: f.id("layer"), block: f.id("block"), state: "normal", bounds: a["bounds"]}
		f.floats = append(f.floats, l)
		f.started(l.block, a)
		return map[string]any{"layer_id": l.layer, "block_ids": []any{l.block}}, nil
	case "session.set_layer_state":
		for i := range f.floats {
			if f.floats[i].layer == text(a["layer_id"]) {
				f.floats[i].state = text(a["state"])
				return map[string]any{"layer_id": f.floats[i].layer, "state": f.floats[i].state}, nil
			}
		}
		return nil, fmt.Errorf("layer not found: %v (code=not_found)", a["layer_id"])
	case "session.focus_window":
		return map[string]any{"window_id": text(a["window_id"])}, nil
	case "session.focus_block":
		return map[string]any{"block_id": text(a["block_id"])}, nil
	case "target.resolve":
		q, _ := a["queries"].([]any)
		for _, l := range f.floats {
			if l.block == text(q[0]) {
				return map[string]any{"results": []any{map[string]any{"status": "resolved", "target": map[string]any{"kind": "session", "session_id": f.sessionID(l.session)}}}}, nil
			}
		}
		for label, wins := range f.windows {
			for _, win := range wins {
				if f.rootBlock(label, win) == text(q[0]) {
					return map[string]any{"results": []any{map[string]any{"status": "resolved", "target": map[string]any{"kind": "session", "session_id": f.sessionID(label)}}}}, nil
				}
			}
		}
		return map[string]any{"results": []any{map[string]any{"status": "not_found"}}}, nil
	}
	return nil, fmt.Errorf("unexpected Rex method %q", method)
}

func (f *rexFake) sessionID(label string) string { return "session:" + label }

func (f *rexFake) labelOf(sessionID string) string { return strings.TrimPrefix(sessionID, "session:") }

func (f *rexFake) windowID(label, win string) string {
	key := label + "/" + win
	if id, ok := f.ids[key]; ok {
		return id
	}
	f.next++
	id := fmt.Sprintf("window:%02d", f.next)
	f.ids[key] = id
	return id
}

func (f *rexFake) rootBlock(label, win string) string {
	key := label + "/" + win
	if id, ok := f.blocks[key]; ok {
		return id
	}
	f.next++
	id := fmt.Sprintf("block:%02d", f.next)
	f.blocks[key] = id
	return id
}

func (f *rexFake) argsFor(method string) []map[string]any {
	out := []map[string]any{}
	for _, c := range f.log {
		if c[0] == method {
			out = append(out, c[1].(map[string]any))
		}
	}
	return out
}

func fakeRex(t *testing.T) *rexFake {
	t.Helper()
	f := newRexFake()
	swap := rexAPI
	rexAPI = f.call
	t.Cleanup(func() { rexAPI = swap })
	return f
}

func TestLoginShellFollowsTheUsersShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	if got := seat.LoginShell(); got != "/bin/sh" {
		t.Fatalf("loginShell() = %q with SHELL=/bin/sh", got)
	}
	for _, bad := range []string{"", "zsh", "/nonexistent/zsh", "/tmp"} {
		t.Setenv("SHELL", bad)
		if got := seat.LoginShell(); got != "/bin/sh" {
			t.Fatalf("loginShell() = %q with SHELL=%q, want /bin/sh", got, bad)
		}
	}
}
