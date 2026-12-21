package runrail

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fakeShell struct {
	layer, label, state string
	bounds              map[string]any
	command             []any
	cwd                 string
	typed               []string
	busy                int
	exit                *int
	closed              bool
}

type fakeRex struct {
	t       *testing.T
	shells  map[string]*fakeShell
	order   []string
	next    int
	busyFor map[string]int
	exits   map[string]int
	calls   []string
	focused string
}

func newFakeRex(t *testing.T) *fakeRex {
	return &fakeRex{t: t, shells: map[string]*fakeShell{}, busyFor: map[string]int{}, exits: map[string]int{}}
}

func (f *fakeRex) Call(method string, a map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, method)
	switch method {
	case "session.new_layer":
		if a["session_id"] != "session:1" || a["window_id"] != "window:1" {
			return nil, fmt.Errorf("new_layer in the wrong place: %v %v", a["session_id"], a["window_id"])
		}
		f.next++
		block := fmt.Sprintf("block:%02d", f.next)
		layout := a["layout"].(map[string]any)["block"].(map[string]any)
		options := layout["options"].(map[string]any)
		cwd, _ := options["cwd"].(string)
		f.shells[block] = &fakeShell{layer: fmt.Sprintf("layer:%02d", f.next), label: layout["label"].(string), state: "normal",
			bounds: a["bounds"].(map[string]any), command: options["command"].([]any), cwd: cwd}
		f.order = append(f.order, block)
		if a["focus"] == true {
			f.focused = block
		}
		return map[string]any{"layer_id": f.shells[block].layer, "block_ids": []any{block}}, nil
	case "session.set_layer_state":
		for _, s := range f.shells {
			if s.layer == a["layer_id"] {
				s.state = a["state"].(string)
				return map[string]any{}, nil
			}
		}
		return nil, fmt.Errorf("layer not found: %v", a["layer_id"])
	case "session.focus_block":
		f.focused = a["block_id"].(string)
		return map[string]any{}, nil
	case "session.view":
		var layers []any
		for _, b := range f.order {
			s := f.shells[b]
			if s.closed {
				continue
			}
			layers = append(layers, map[string]any{"layer_id": s.layer, "kind": "floating", "state": s.state,
				"blocks": []any{map[string]any{"block_id": b, "label": s.label}}})
		}
		layers = append(layers, map[string]any{"layer_id": "layer:root", "kind": "tiled", "blocks": []any{map[string]any{"block_id": "block:holo"}}})
		return map[string]any{"windows": []any{map[string]any{"window_id": "window:1", "layers": layers}}}, nil
	case "target.resolve":
		return map[string]any{"results": []any{map[string]any{"target": map[string]any{"session_id": "session:1"}}}}, nil
	}
	return nil, fmt.Errorf("unexpected rex method %s", method)
}

func (f *fakeRex) Run(args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(args[:min(2, len(args))], " "))
	block := ""
	for i, a := range args {
		if a == "-b" && i+1 < len(args) {
			block = args[i+1]
		}
	}
	switch {
	case args[0] == "send":
		s := f.shells[block]
		text := args[len(args)-1]
		if text == "\x03" {
			s.busy, s.exit = 0, ptr(130)
			return nil, nil
		}
		s.typed = append(s.typed, text)
		return nil, nil
	case args[0] == "send-key":
		s := f.shells[block]
		script := s.typed[len(s.typed)-1]
		s.busy = f.busyFor[script]
		if code, ok := f.exits[script]; ok {
			s.exit = ptr(code)
		} else {
			s.exit = ptr(0)
		}
		return nil, nil
	case args[0] == "block" && args[1] == "call":
		s := f.shells[block]
		if s.busy > 0 {
			s.busy--
			return []byte(`{"foreground":{"name":"go"},"last_exit":null}`), nil
		}
		b, _ := json.Marshal(map[string]any{"foreground": map[string]any{"name": "-zsh"}, "last_exit": s.exit})
		return b, nil
	case args[0] == "block" && args[1] == "close":
		f.shells[args[len(args)-1]].closed = true
		return nil, nil
	case args[0] == "capture":
		return []byte(strings.Join(f.shells[block].typed, "\n") + "\nok\n"), nil
	}
	return nil, fmt.Errorf("unexpected rex %v", args)
}

func ptr(n int) *int { return &n }

func shells(f *fakeRex) Shells {
	return Shells{Rex: f, Place: Place{Session: "session:1", Window: "window:1"}, Shell: "/bin/zsh"}
}

type rail struct {
	*Model
	t     *testing.T
	posts []string
}

func newRail(t *testing.T, f *fakeRex, scripts ...string) *rail {
	t.Helper()
	spec := Spec{Label: "run #7", Message: 7, Channel: "general", Cwd: "/work", Shell: "/bin/zsh", Scripts: scripts,
		Place: Place{Session: "session:1", Window: "window:1"}, Float: DefaultFloat, Rail: DefaultRail}
	clock := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	r := &rail{t: t}
	r.Model = New(spec, shells(f), func(channel string, re int64, text string) error {
		r.posts = append(r.posts, fmt.Sprintf("%s re #%d\n%s", channel, re, text))
		return nil
	}, func() time.Time { clock = clock.Add(time.Second); return clock })
	r.ticker = func() tea.Cmd { return nil }
	r.sleep = func(time.Duration) {}
	r.Update(tea.WindowSizeMsg{Width: 34, Height: 20})
	r.deliver(r.Init())
	return r
}

func (r *rail) deliver(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch v := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range v {
			r.deliver(c)
		}
	case nil:
	default:
		if _, ok := v.(doneMsg); ok || isRailMsg(v) {
			_, next := r.Update(v)
			r.deliver(next)
		}
	}
}

func isRailMsg(v tea.Msg) bool {
	switch v.(type) {
	case openedMsg, typedMsg, statusMsg, floatsMsg, tickMsg:
		return true
	}
	return false
}

func (r *rail) ticks(n int) {
	for range n {
		_, cmd := r.Update(tickMsg{})
		r.deliver(cmd)
	}
}

func (r *rail) press(keys ...string) {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		_, cmd := r.Update(msg)
		r.deliver(cmd)
	}
}

func (r *rail) screen() string { return ansi.Strip(r.Render()) }

func (r *rail) states() []rowState {
	var out []rowState
	for _, row := range r.rows {
		out = append(out, row.state)
	}
	return out
}

func TestRailOpensAShellPerCommandBesideItself(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	newRail(t, f, "go build ./...", "go test ./...", "make lint")
	if len(f.order) != 3 {
		t.Fatalf("opened %d shells, want 3", len(f.order))
	}
	for i, b := range f.order {
		s := f.shells[b]
		if want := fmt.Sprintf("run #7 %d/3", i+1); s.label != want {
			t.Errorf("shell %d label %q, want %q", i, s.label, want)
		}
		if !reflect.DeepEqual(s.command, []any{"/bin/zsh", "-l", "-i"}) || s.cwd != "/work" {
			t.Errorf("shell %d runs %v in %q, want a login shell in /work", i, s.command, s.cwd)
		}
		if x := s.bounds["x"].(float64); x < DefaultFloat.X+DefaultFloat.W*DefaultRail-1e-9 {
			t.Errorf("shell %d at x=%v overlaps the rail", i, x)
		}
		if want := map[bool]string{true: "normal", false: "minimized"}[i == 0]; s.state != want {
			t.Errorf("shell %d is %s, want %s", i, s.state, want)
		}
		if f.focused == b {
			t.Errorf("shell %d took the focus from the rail", i)
		}
	}
	if got := f.shells[f.order[0]].typed; !reflect.DeepEqual(got, []string{"go build ./..."}) {
		t.Fatalf("the first shell got %q typed", got)
	}
}

func TestRailRunsInOrderAndStopsAtAFailure(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	f.busyFor["go test ./..."] = 3
	f.exits["make lint"] = 2
	r := newRail(t, f, "go build ./...", "go test ./...", "make lint", "git push")
	r.ticks(1)
	if got := r.states(); !reflect.DeepEqual(got, []rowState{running, queued, queued, queued}) {
		t.Fatalf("one idle poll ends nothing, since a builtin may still be running: %v", got)
	}
	r.ticks(4)
	if got := r.states(); got[0] != succeeded || got[1] != running {
		t.Fatalf("after the first finished: %v", got)
	}
	if r.hover != 1 || f.shells[f.order[1]].state != "normal" || f.shells[f.order[0]].state != "minimized" {
		t.Fatalf("the hover did not follow the running command: hover %d", r.hover)
	}
	if s := r.screen(); !strings.Contains(s, "✓ go build ./...") || !strings.Contains(s, "1/4") {
		t.Fatalf("rail:\n%s", s)
	}
	r.ticks(12)
	if got := r.states(); !reflect.DeepEqual(got, []rowState{succeeded, succeeded, failed, skipped}) {
		t.Fatalf("states %v", got)
	}
	if typed := f.shells[f.order[3]].typed; len(typed) != 0 {
		t.Fatalf("a command after the failure was typed: %q", typed)
	}
	s := r.screen()
	for _, want := range []string{"✗ make lint", "exit 2", "⊘ git push", "stopped at 3/4: exit 2"} {
		if !strings.Contains(s, want) {
			t.Fatalf("rail lacks %q:\n%s", want, s)
		}
	}
}

func TestRailHoverShowsOneShellAndFocusesIt(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	r := newRail(t, f, "a", "b", "c")
	r.press("j", "j")
	if got := []string{f.shells[f.order[0]].state, f.shells[f.order[1]].state, f.shells[f.order[2]].state}; !reflect.DeepEqual(got, []string{"minimized", "minimized", "normal"}) {
		t.Fatalf("after jj the shells are %v", got)
	}
	r.press("k")
	if f.shells[f.order[1]].state != "normal" || f.shells[f.order[2]].state != "minimized" {
		t.Fatal("k did not show the second shell")
	}
	r.press("l")
	if f.focused != f.order[1] {
		t.Fatalf("l focused %q, want the hovered shell %q", f.focused, f.order[1])
	}
}

func TestRailStopRerunAndPost(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	f.busyFor["sleep 60"] = 100
	r := newRail(t, f, "sleep 60", "echo done")
	r.ticks(2)
	r.press("p")
	if len(r.posts) != 0 || !strings.Contains(r.note, "once nothing runs") {
		t.Fatalf("p while running: %q", r.note)
	}
	r.press("x")
	r.ticks(5)
	if got := r.states(); !reflect.DeepEqual(got, []rowState{failed, skipped}) || r.rows[0].exit != 130 {
		t.Fatalf("x: %v exit %d", got, r.rows[0].exit)
	}
	f.busyFor["sleep 60"] = 0
	r.press("R")
	r.ticks(10)
	if got := r.states(); !reflect.DeepEqual(got, []rowState{succeeded, succeeded}) {
		t.Fatalf("R reran from the hover: %v", got)
	}
	if typed := f.shells[f.order[0]].typed; !reflect.DeepEqual(typed, []string{"sleep 60", "sleep 60"}) {
		t.Fatalf("R must retype in the same shell: %q", typed)
	}
	r.press("p")
	if len(r.posts) != 1 {
		t.Fatalf("p posted %d times: %q", len(r.posts), r.note)
	}
	for _, want := range []string{"general re #7", "Ran 2 commands from #7 in `/work`", "✓ `sleep 60` exit 0", "✓ `echo done` exit 0", "```console\nsleep 60\nsleep 60\nok\n```"} {
		if !strings.Contains(r.posts[0], want) {
			t.Fatalf("the post lacks %q:\n%s", want, r.posts[0])
		}
	}
}

func TestRailQMinimizesWhileRunningAndClosesWhenDone(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	if _, err := shells(f).Open(railLabel("run #7"), "/work", Bounds{}, true, []string{"mission"}); err != nil {
		t.Fatal(err)
	}
	f.busyFor["make"] = 6
	r := newRail(t, f, "make", "make test")
	r.ticks(2)
	r.press("q")
	for _, b := range f.order {
		if s := f.shells[b]; s.state != "minimized" {
			t.Fatalf("q while running left %s %s", s.label, s.state)
		}
	}
	if r.CloseOwn {
		t.Fatal("q while running must not close the rail")
	}
	f.shells[f.order[0]].state = "normal"
	r.ticks(5)
	if s := f.shells[f.order[1]]; s.state != "normal" {
		t.Fatalf("restoring the rail did not bring back its shown shell: %s", s.state)
	}
	r.ticks(10)
	r.press("q")
	if !r.CloseOwn || !f.shells[f.order[1]].closed || !f.shells[f.order[2]].closed {
		t.Fatal("q when done must close the shells and the rail")
	}
}

func TestLaunchOneCommandTypesItInAShellFloat(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	l := Launcher{Terms: shells(f), Sleep: func(time.Duration) {}}
	got, err := l.Launch(Spec{Label: "run #3", Message: 3, Cwd: "/work", Scripts: []string{"uname -a"}})
	if err != nil || got != "run #3: typed in a shell float" {
		t.Fatalf("Launch: %q %v", got, err)
	}
	s := f.shells[f.order[0]]
	if s.label != "run #3" || f.focused != f.order[0] || !reflect.DeepEqual(s.typed, []string{"uname -a"}) || s.bounds["w"] != DefaultFloat.W {
		t.Fatalf("single run: %+v", s)
	}
	got, err = l.Launch(Spec{Label: "run #3", Scripts: []string{"uname -a"}})
	if err != nil || !strings.Contains(got, "open again") || len(f.order) != 1 {
		t.Fatalf("e again must reopen the float, not open a second: %q %v", got, err)
	}
}

func TestLaunchSeveralCommandsOpensTheRail(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	dir := t.TempDir()
	l := Launcher{Terms: shells(f), SpecDir: dir, Sleep: func(time.Duration) {}, Now: func() time.Time { return time.Unix(1, 0) },
		RailCommand: func(path string) []string { return []string{"mission", "holotable", "rail", path} }}
	got, err := l.Launch(Spec{Label: "run #4", Message: 4, Channel: "general", Cwd: "/work", Shell: "/bin/zsh", Scripts: []string{"a", "b\nc"}})
	if err != nil || got != "run #4: 2 commands in a float" {
		t.Fatalf("Launch: %q %v", got, err)
	}
	s := f.shells[f.order[0]]
	path := filepath.Join(dir, "run-4-1000000000.json")
	if s.label != "run #4 rail" || !reflect.DeepEqual(s.command, []any{"mission", "holotable", "rail", path}) || s.bounds["w"].(float64) > 0.2 {
		t.Fatalf("rail float: %+v", s)
	}
	spec, err := ReadSpec(path)
	if err != nil || !reflect.DeepEqual(spec.Scripts, []string{"a", "b\nc"}) || spec.Rail != DefaultRail || spec.Float != DefaultFloat {
		t.Fatalf("spec: %+v %v", spec, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the spec must be private: %v", err)
	}
}

func TestShellsTypeAMultiLineScriptAsOnePaste(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	sh := shells(f)
	l, _ := sh.Open("x", "", Bounds{}, false, nil)
	if err := sh.Type(l, "cat <<EOF\nhi\nEOF"); err != nil {
		t.Fatal(err)
	}
	if got := f.shells[l.Block].typed[0]; got != "\x1b[200~cat <<EOF\nhi\nEOF\x1b[201~" {
		t.Fatalf("typed %q", got)
	}
	if !slices.Contains(f.calls, "send-key -s") {
		t.Fatalf("no enter after the paste: %v", f.calls)
	}
}

func TestLocateFindsTheWindowHoldingTheBlock(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	if _, err := Locate(f, "", ""); err == nil || !strings.Contains(err.Error(), "REX_BLOCK is unset") {
		t.Fatalf("outside Rex: %v", err)
	}
	p, err := Locate(f, "block:holo", "")
	if err != nil || p != (Place{Session: "session:1", Window: "window:1"}) {
		t.Fatalf("Locate: %+v %v", p, err)
	}
}

func TestRailWrapsAnErrorItCannotFit(t *testing.T) {
	t.Parallel()
	f := newFakeRex(t)
	r := newRail(t, f, "a", "b")
	r.note = "rex float did not open: the window this rail was opened in is gone"
	s := r.screen()
	if !strings.Contains(s, "window this rail") || !strings.Contains(s, "gone") {
		t.Fatalf("the error was cut, not wrapped:\n%s", s)
	}
	for _, line := range strings.Split(s, "\n") {
		if w := ansi.StringWidth(line); w > 34 {
			t.Fatalf("a %d-column line in a 34-column rail: %q", w, line)
		}
	}
}
