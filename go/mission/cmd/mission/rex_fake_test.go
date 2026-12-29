package main

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
)

type rexFake struct {
	sessions []string
	windows  map[string][]string
	calls    []string
	log      [][2]any
	next     int
	down     bool
	blocks   map[string]string
	ids      map[string]string
	labels   map[string]string
	floats   []fakeFloat
	splits   map[string][]string
	zoomed   string
	active   string
	shells   map[string]bool
	inUse    map[string]string
	argv0    map[string]string
	asked    func(times int)
	spawn    func(block string, options map[string]any)
}

const leftover = "\x00"

type fakeFloat struct {
	session, window, layer, block, state, label string
	bounds                                      any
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
	return &rexFake{windows: map[string][]string{}, blocks: map[string]string{}, ids: map[string]string{}, labels: map[string]string{}, splits: map[string][]string{}}
}

func (f *rexFake) id(kind string) string {
	f.next++
	return fmt.Sprintf("%s:%02d", kind, f.next)
}

func (f *rexFake) call(method string, a map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, method)
	if f.down {
		return nil, fmt.Errorf("no Rex server")
	}
	f.log = append(f.log, [2]any{method, a})
	switch method {
	case "session.list":
		out := []any{}
		for _, label := range f.sessions {
			out = append(out, map[string]any{"label": label, "session_id": f.sessionID(label)})
		}
		return map[string]any{"sessions": out}, nil
	case "session.create":
		label := text(a["label"])
		f.sessions = append(f.sessions, label)
		return map[string]any{"session_id": f.sessionID(label)}, nil
	case "session.view":
		label := f.labelOf(text(a["session_id"]))
		out := []any{}
		for _, win := range f.windows[label] {
			id := f.windowID(label, win)
			out = append(out, map[string]any{
				"label":     strings.TrimSuffix(win, leftover),
				"window_id": id,
				"layers": append([]any{map[string]any{
					"kind":   "tiled",
					"blocks": f.tiled(label, win, id),
				}}, f.floatsIn(id)...),
			})
		}
		return map[string]any{"label": label, "windows": out, "active_window_id": f.active}, nil
	case "session.new_window":
		label := f.labelOf(text(a["session_id"]))
		win := text(a["window_label"])
		delete(f.ids, label+"/"+win)
		delete(f.blocks, label+"/"+win)
		f.windows[label] = append(f.windows[label], win)
		block := f.rootBlock(label, win)
		f.active = f.windowID(label, win)
		f.named(block, a)
		f.started(block, a)
		return map[string]any{"window_id": f.windowID(label, win), "block_ids": []any{block}}, nil
	case "session.new_split":
		anchor := text(a["anchor_id"])
		for label, wins := range f.windows {
			for _, win := range wins {
				id := f.windowID(label, win)
				if f.rootBlock(label, win) == anchor || slices.Contains(f.splits[id], anchor) {
					block := f.id("block")
					f.splits[id] = append(f.splits[id], block)
					f.active = id
					f.named(block, a)
					f.started(block, a)
					return map[string]any{"block_ids": []any{block}}, nil
				}
			}
		}
		return nil, fmt.Errorf("block not found: %s (code=not_found)", anchor)
	case "session.new_layer":
		label, window := f.labelOf(text(a["session_id"])), text(a["window_id"])
		known := false
		for _, win := range f.windows[label] {
			known = known || f.windowID(label, win) == window
		}
		if !known {
			return nil, fmt.Errorf("window not found: %s (code=not_found)", window)
		}
		layout, _ := a["layout"].(map[string]any)
		spec, _ := layout["block"].(map[string]any)
		l := fakeFloat{session: label, window: window, layer: f.id("layer"), block: f.id("block"), state: "normal", bounds: a["bounds"], label: text(spec["label"])}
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
	case "session.zoom_block":
		f.zoomed = text(a["block_id"])
		return map[string]any{"block_id": f.zoomed, "zoomed": a["zoom"] != false}, nil
	case "session.focus_window":
		f.active = text(a["window_id"])
		return map[string]any{"window_id": text(a["window_id"])}, nil
	case "session.focus_block":
		return map[string]any{"block_id": text(a["block_id"])}, nil
	case "session.move_block":
		for label, wins := range f.windows {
			for _, win := range wins {
				if f.rootBlock(label, win) != text(a["anchor_block_id"]) {
					continue
				}
				id, moved := f.windowID(label, win), text(a["block_id"])
				f.floats = slices.DeleteFunc(f.floats, func(l fakeFloat) bool { return l.block == moved })
				f.splits[id] = append(f.splits[id], moved)
				f.windows[label] = slices.DeleteFunc(f.windows[label], func(win string) bool {
					return strings.HasSuffix(win, leftover) && len(f.floatsIn(f.windowID(label, win))) == 0
				})
				return map[string]any{"created_split_id": f.id("split")}, nil
			}
		}
		return nil, fmt.Errorf("block not found: %v (code=not_found)", a["anchor_block_id"])
	case "session.float_block":
		for id, blocks := range f.splits {
			if i := slices.Index(blocks, text(a["block_id"])); i >= 0 {
				f.splits[id] = slices.Delete(blocks, i, i+1)
				l := fakeFloat{session: f.labelOf(text(a["session_id"])), window: id, layer: f.id("layer"), block: text(a["block_id"]), state: "normal", bounds: a["bounds"]}
				f.floats = append(f.floats, l)
				return map[string]any{"layer_id": l.layer}, nil
			}
		}
		return nil, fmt.Errorf("block not found: %v (code=not_found)", a["block_id"])
	case "block.method":
		if f.asked != nil {
			f.asked(len(f.args(method)))
		}
		self, _ := os.Executable()
		child := map[string]any{"pid": 7.0, "argv0": self}
		if f.shells[text(a["block_id"])] {
			child["argv0"] = "-zsh"
		}
		if argv0 := f.argv0[text(a["block_id"])]; argv0 != "" {
			child["argv0"] = argv0
		}
		if program := f.inUse[text(a["block_id"])]; program != "" {
			return map[string]any{"child": child, "foreground": map[string]any{"pid": 8.0, "argv0": program}}, nil
		}
		return map[string]any{"child": child, "foreground": child}, nil
	case "block.close":
		f.close(text(a["block_id"]))
		return map[string]any{"block_id": a["block_id"]}, nil
	case "target.resolve":
		q, _ := a["queries"].([]any)
		if kinds, _ := a["kinds"].([]any); len(kinds) == 1 && kinds[0] != "session" {
			return f.resolve(text(kinds[0]), text(q[0])), nil
		}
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

func (f *rexFake) restart() {
	f.shells = map[string]bool{}
	for label, wins := range f.windows {
		for _, win := range wins {
			f.shells[f.rootBlock(label, win)] = true
			for _, b := range f.splits[f.windowID(label, win)] {
				f.shells[b] = true
			}
		}
	}
	for _, l := range f.floats {
		f.shells[l.block] = true
	}
}

func (f *rexFake) rename(kind, session, id, label string) error {
	home := f.labelOf(session)
	for i, win := range f.windows[home] {
		if kind == "window" && f.windowID(home, win) == id {
			root := f.rootBlock(home, win)
			delete(f.ids, home+"/"+win)
			delete(f.blocks, home+"/"+win)
			f.windows[home][i], f.ids[home+"/"+label], f.blocks[home+"/"+label] = label, id, root
			return nil
		}
	}
	if kind != "block" {
		return fmt.Errorf("%s not found: %s", kind, id)
	}
	maps.DeleteFunc(f.labels, func(_, b string) bool { return b == id })
	f.labels[label] = id
	return nil
}

func (f *rexFake) close(block string) {
	f.floats = slices.DeleteFunc(f.floats, func(l fakeFloat) bool { return l.block == block })
	for label, wins := range f.windows {
		for i, win := range wins {
			id := f.windowID(label, win)
			if f.rootBlock(label, win) != block || len(f.splits[id]) > 0 || len(f.floatsIn(id)) == 0 {
				continue
			}
			for j := range f.floats {
				if f.floats[j].window == id {
					f.floats[j].state = "normal"
				}
			}
			wins[i] = win + leftover
			f.ids[label+"/"+wins[i]], f.blocks[label+"/"+wins[i]] = id, ""
			return
		}
		f.windows[label] = slices.DeleteFunc(wins, func(win string) bool { return f.rootBlock(label, win) == block })
	}
	maps.DeleteFunc(f.labels, func(_, b string) bool { return b == block })
}

func (f *rexFake) named(block string, a map[string]any) {
	layout, _ := a["layout"].(map[string]any)
	spec, _ := layout["block"].(map[string]any)
	if label := text(spec["label"]); label != "" {
		f.labels[label] = block
	}
}

func (f *rexFake) resolve(kind, query string) map[string]any {
	if block := f.labels[query]; kind == "block" && block != "" {
		query = block
	}
	found := func(target map[string]any) map[string]any {
		target["kind"] = kind
		return map[string]any{"results": []any{map[string]any{"status": "resolved", "target": target}}}
	}
	for _, l := range f.floats {
		if kind == "block" && (l.block == query || l.label == query) {
			return found(map[string]any{"block_id": l.block, "window_id": l.window, "session_id": f.sessionID(l.session)})
		}
	}
	for label, wins := range f.windows {
		for _, win := range wins {
			id := f.windowID(label, win)
			if kind == "window" && (id == query || win == query) {
				return found(map[string]any{"window_id": id, "session_id": f.sessionID(label)})
			}
			if kind == "block" && (f.rootBlock(label, win) == query || slices.Contains(f.splits[id], query)) {
				return found(map[string]any{"block_id": query, "window_id": id, "session_id": f.sessionID(label)})
			}
		}
	}
	return map[string]any{"results": []any{map[string]any{"status": "not_found"}}}
}

type rexAdapter struct{ f *rexFake }

func (r rexAdapter) Call(method string, args map[string]any) (map[string]any, error) {
	return r.f.call(method, args)
}

func (f *rexFake) args(method string) []map[string]any {
	out := []map[string]any{}
	for _, l := range f.log {
		if l[0] == method {
			out = append(out, l[1].(map[string]any))
		}
	}
	return out
}

func (f *rexFake) tiled(label, win, id string) []any {
	out := []any{}
	if root := f.rootBlock(label, win); root != "" {
		out = append(out, map[string]any{"block_id": root})
	}
	for _, b := range f.splits[id] {
		out = append(out, map[string]any{"block_id": b})
	}
	return out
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
