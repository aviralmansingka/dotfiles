package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

type rexFake struct {
	sessions        []string
	windows         map[string][]string
	calls           []string
	args            map[string]map[string]any
	log             [][2]any
	fail            map[string]error
	next            int
	blocks          map[string]string
	ids             map[string]string
	dead            map[string]bool
	shellForeground bool
	floats          []fakeFloat
	spawn           func(block string, options map[string]any)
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
	return &rexFake{windows: map[string][]string{}, args: map[string]map[string]any{}, fail: map[string]error{}, blocks: map[string]string{}, ids: map[string]string{}, dead: map[string]bool{}}
}

func (f *rexFake) id(kind string) string {
	f.next++
	return fmt.Sprintf("%s:%02d", kind, f.next)
}

func (f *rexFake) call(method string, a map[string]any) (map[string]any, error) {
	f.calls = append(f.calls, method)
	f.args[method] = a
	f.log = append(f.log, [2]any{method, a})
	if e := f.fail[method]; e != nil {
		return nil, e
	}
	switch method {
	case "session.list":
		out := []any{}
		for _, label := range f.sessions {
			out = append(out, map[string]any{"label": label, "session_id": f.sessionID(label)})
		}
		return map[string]any{"sessions": out}, nil
	case "session.create":
		label := text(a["label"])
		for k := range f.ids {
			if strings.HasPrefix(k, label+"/") {
				delete(f.ids, k)
			}
		}
		f.sessions = append(f.sessions, label)
		out := []any{}
		inits, _ := a["initial_windows"].([]any)
		for _, w := range inits {
			m, _ := w.(map[string]any)
			win := text(m["window_label"])
			f.windows[label] = append(f.windows[label], win)
			out = append(out, map[string]any{"window_id": f.windowID(label, win), "window_label": win})
		}
		return map[string]any{"session_id": f.sessionID(label), "initial_windows": out}, nil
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
	case "block.method":
		block := text(a["block_id"])
		if f.dead[block] || !f.holds(block) {
			return nil, fmt.Errorf("stream response \"control-2\" failed: block not found: %s (status=404 code=not_found)", block)
		}
		switch text(a["method"]) {
		case "process":
			if f.shellForeground {
				return map[string]any{
					"last_exit":  nil,
					"foreground": map[string]any{"name": filepath.Base(loginShell()), "argv0": loginShell()},
				}, nil
			}
			return map[string]any{
				"last_exit":  nil,
				"foreground": map[string]any{"name": "node", "argv0": "pi", "path": "/opt/homebrew/bin/pi"},
			}, nil
		}
		return nil, fmt.Errorf("deploy asked a block for %q", a["method"])
	case "session.close_window":
		label := f.labelOf(text(a["session_id"]))
		id, kept := text(a["window_id"]), []string{}
		for _, win := range f.windows[label] {
			if f.windowID(label, win) != id {
				kept = append(kept, win)
			}
		}
		f.windows[label] = kept
		return map[string]any{"revision": len(kept)}, nil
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
	return nil, fmt.Errorf("deploy called an unexpected method %q", method)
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

func (f *rexFake) holds(block string) bool {
	for label, wins := range f.windows {
		for _, win := range wins {
			if f.rootBlock(label, win) == block {
				return true
			}
		}
	}
	return false
}

func (f *rexFake) seats(session, label string) int {
	n := 0
	for _, win := range f.windows[session] {
		if win == label {
			n++
		}
	}
	return n
}

func (f *rexFake) killCaptain(session, label string) string {
	block := f.rootBlock(session, label)
	f.dead[block] = true
	return block
}

func (f *rexFake) execLine() string {
	argv := f.captainCommand()
	if len(argv) == 0 {
		return ""
	}
	return text(argv[len(argv)-1])
}

func (f *rexFake) captainCommand() []any {
	command, _ := f.captainOptions()["command"].([]any)
	return command
}

func (f *rexFake) captainOptions() map[string]any {
	layout, _ := f.args["session.new_window"]["layout"].(map[string]any)
	block, _ := layout["block"].(map[string]any)
	options, _ := block["options"].(map[string]any)
	return options
}

func (f *rexFake) writes() int {
	n := 0
	for _, a := range f.argsFor("block.method") {
		if text(a["method"]) == "write" {
			n++
		}
	}
	return n
}

func (f *rexFake) steps() []string {
	out := []string{}
	for _, c := range f.log {
		method := c[0].(string)
		if method != "block.method" {
			out = append(out, method)
			continue
		}
		args, _ := c[1].(map[string]any)
		out = append(out, text(args["method"]))
	}
	return out
}

func fastSeat(t *testing.T) {
	t.Helper()
	poll, start := seatPoll, seatStartWait
	seatPoll, seatStartWait = time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { seatPoll, seatStartWait = poll, start })
}

func onePollSeat(t *testing.T) {
	t.Helper()
	poll, start := seatPoll, seatStartWait
	seatPoll, seatStartWait = 0, 0
	t.Cleanup(func() { seatPoll, seatStartWait = poll, start })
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

func (f *rexFake) used(method string) bool {
	for _, c := range f.calls {
		if c == method {
			return true
		}
	}
	return false
}

func fakeRex(t *testing.T) *rexFake {
	t.Helper()
	f := newRexFake()
	swap := rexAPI
	rexAPI = f.call
	t.Cleanup(func() { rexAPI = swap })
	return f
}

func TestDeploySeatsTheArmy(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	p, e := s.plan(h, "rex", "")
	must(t, e)

	d, e := s.deploy(h, "rex")
	must(t, e)
	if !d.SessionCreated || d.Focused {
		t.Fatalf("deployment = %+v", d)
	}
	if d.Session != "army" || d.CaptainWindow != "captain-test-mission" {
		t.Fatalf("labels = %s %s", d.Session, d.CaptainWindow)
	}
	want := []string{"session.list", "session.create", "session.new_window", "process"}
	if got := f.steps(); strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("calls = %v", got)
	}
	if len(f.argsFor("session.create")) != 1 {
		t.Fatalf("deploy created %d sessions, want only army", len(f.argsFor("session.create")))
	}
	army := f.argsFor("session.create")[0]
	if army["label"] != "army" {
		t.Fatalf("first session = %v", army)
	}
	wins, _ := army["initial_windows"].([]any)
	if len(wins) != 1 {
		t.Fatalf("army windows = %v", wins)
	}
	if w, _ := wins[0].(map[string]any); w["window_label"] != "commander" {
		t.Fatalf("army window = %v", wins[0])
	}
	win := f.args["session.new_window"]
	if win["session_id"] != "session:army" || win["window_label"] != "captain-test-mission" {
		t.Fatalf("captain window = %v", win)
	}
	block, _ := win["layout"].(map[string]any)["block"].(map[string]any)
	opts, _ := block["options"].(map[string]any)
	argv, _ := opts["command"].([]any)
	if len(argv) != 4 || text(argv[0]) != loginShell() || text(argv[1]) != "-l" || text(argv[2]) != "-c" {
		t.Fatalf("captain window command = %v, want %s -l -c <exec line>", argv, loginShell())
	}
	line := f.execLine()
	if line == "" || !strings.HasPrefix(line, "exec env ") {
		t.Fatalf("the captain window does not run the exec line: %q", line)
	}
	if n := f.writes(); n != 0 {
		t.Fatalf("the seat typed %d times into the block instead of starting the captain as its command", n)
	}
	if d.Pane != f.rootBlock("army", p.CaptainWindow) {
		t.Fatalf("the deployment reports pane %q, want the seat's own block", d.Pane)
	}
	if !strings.HasPrefix(d.LaunchID, "launch-") || !strings.Contains(line, "launch_id="+d.LaunchID) {
		t.Fatalf("launch id %q, line = %q", d.LaunchID, line)
	}
	if opts["cwd"] != p.Cwd {
		t.Fatalf("captain cwd = %v, want the plan cwd %q", opts["cwd"], p.Cwd)
	}
	if want := filepath.Base(loginShell()); opts["shell"] != want {
		t.Fatalf("captain shell = %v, want the login shell %q: a named shell is the shape that reports a cwd", opts["shell"], want)
	}
	r, e := s.load(h)
	must(t, e)
	if !d.Acknowledged || d.Ack != p.Ack {
		t.Fatalf("acknowledged=%v ack=%q want %q", d.Acknowledged, d.Ack, p.Ack)
	}
	if r.State.Runtime.LaunchAck != p.Ack || r.State.Runtime.LaunchID != d.LaunchID {
		t.Fatalf("runtime launch ack=%q id=%q", r.State.Runtime.LaunchAck, r.State.Runtime.LaunchID)
	}
}

func TestDeployNamesTheReservedIntent(t *testing.T) {
	s, h, _ := piFixture(t)
	reserved, e := s.launch(h, "", "")
	must(t, e)
	want := reserved["runtime"].(*mission.RuntimeBinding).LaunchID
	f := fakeRex(t)
	d, e := s.deploy(h, "rex")
	must(t, e)
	if d.LaunchID != want || !strings.HasPrefix(want, "launch-") {
		t.Fatalf("deploy reserved %q, the record held %q", d.LaunchID, want)
	}
	line := f.execLine()
	if !strings.Contains(line, "launch_id="+want) {
		t.Fatalf("the exec line = %q", line)
	}
}

func TestDeployStartsTheCaptainAsTheWindowCommand(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	p, e := s.plan(h, "rex", "")
	must(t, e)
	if _, e = s.deploy(h, "rex"); e != nil {
		t.Fatal(e)
	}
	block := f.rootBlock("army", p.CaptainWindow)
	line := f.execLine()
	for _, want := range []string{
		"'REX_SESSION=army'",
		"'PI_SUBAGENT_CWD=" + p.Cwd + "'",
		shellQuote(p.CaptainArgv[0]),
		"'--tools'",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("the exec line does not carry %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "PI_SUBAGENT_SESSION") {
		t.Fatalf("the exec line routes troopers into a session of their own:\n%s", line)
	}
	if strings.Contains(line, "REX_BLOCK") {
		t.Fatalf("the exec line names a REX_BLOCK the seat cannot know yet:\n%s", line)
	}
	if d, e := s.deploy(h, "rex"); e != nil {
		t.Fatal(e)
	} else if d.Pane != block {
		t.Fatalf("the deployment reports pane %q, want the seat's block %q", d.Pane, block)
	}
	if strings.Contains(line, "PATH=") {
		t.Fatalf("the exec line hand-rolls a PATH:\n%s", line)
	}
	if !strings.HasSuffix(strings.TrimSpace(line), "keep this session and worktree for later steps.'") {
		t.Fatalf("the brief is not the last argument:\n%s", line)
	}
	if strings.Contains(line, "\n") {
		t.Fatalf("the exec line spans lines:\n%s", line)
	}
}

func TestDeploySeatsTheCaptainUnderTheLoginShell(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	p, e := s.plan(h, "rex", "")
	must(t, e)
	if _, e = s.deploy(h, "rex"); e != nil {
		t.Fatal(e)
	}
	opts := f.captainOptions()
	argv, _ := opts["command"].([]any)
	if len(argv) != 4 || text(argv[0]) != loginShell() || text(argv[1]) != "-l" || text(argv[2]) != "-c" {
		t.Fatalf("the captain's window runs %v, want the absolute login shell %s -l -c <exec line>: no profile, no PATH", argv, loginShell())
	}
	if !filepath.IsAbs(text(argv[0])) {
		t.Fatalf("the captain's window runs %q: a window resolves its command against rex's own PATH", text(argv[0]))
	}
	if opts["shell"] != filepath.Base(loginShell()) {
		t.Fatalf("the captain's block names shell %v, want %q: an unnamed shell starts a login wrapper over the seat: %v", opts["shell"], filepath.Base(loginShell()), opts)
	}
	if opts["cwd"] != p.Cwd {
		t.Fatalf("the captain's block starts in %v, want the plan cwd %q", opts["cwd"], p.Cwd)
	}
	if _, ok := opts["path_prepend"]; ok {
		t.Fatalf("the captain's block prepends a PATH of its own: %v", opts)
	}
	line := f.execLine()
	for _, want := range []string{
		"'REX_SESSION=army'",
		"'PI_SUBAGENT_CWD=" + p.Cwd + "'",
		shellQuote(p.CaptainArgv[0]),
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("the seat's exec line does not carry %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "PATH=") {
		t.Fatalf("the exec line hand-rolls a PATH:\n%s", line)
	}
	if pi, e := exec.LookPath("pi"); e == nil {
		abs, e := filepath.Abs(pi)
		must(t, e)
		if p.CaptainArgv[0] != abs {
			t.Fatalf("the exec line starts %q, want the absolute %q", p.CaptainArgv[0], abs)
		}
	}
}

func TestLoginShellFollowsTheUsersShell(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	if got := loginShell(); got != "/bin/sh" {
		t.Fatalf("loginShell() = %q with SHELL=/bin/sh", got)
	}
	for _, bad := range []string{"", "zsh", "/nonexistent/zsh", "/tmp"} {
		t.Setenv("SHELL", bad)
		if got := loginShell(); got != "/bin/sh" {
			t.Fatalf("loginShell() = %q with SHELL=%q, want /bin/sh", got, bad)
		}
	}
}

func TestDeployFocusesTheLiveCaptain(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	first, e := s.deploy(h, "rex")
	must(t, e)
	f.calls = nil

	second, e := s.deploy(h, "rex")
	must(t, e)
	if !second.Focused || second.CaptainWindowID != first.CaptainWindowID {
		t.Fatalf("second deployment = %+v", second)
	}
	want := "session.list session.view block.method session.focus_window"
	if strings.Join(f.calls, " ") != want {
		t.Fatalf("a repeat press called %v", f.calls)
	}
	if probe := f.args["block.method"]; probe["method"] != "process" || text(probe["block_id"]) != f.rootBlock("army", "captain-test-mission") {
		t.Fatalf("the liveness read = %v", probe)
	}
	if n := f.seats("army", "captain-test-mission"); n != 1 {
		t.Fatalf("a repeat press left %d captain windows", n)
	}
	if second.Acknowledged {
		t.Fatal("a repeat press wrote a second ack")
	}
}

func TestDeployDoesNotTreatADeadSeatAsASeat(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	_, e := s.deploy(h, "rex")
	must(t, e)
	stale := f.windowID("army", "captain-test-mission")
	dead := f.killCaptain("army", "captain-test-mission")
	f.calls = nil

	d, e := s.deploy(h, "rex")
	must(t, e)
	if d.Focused {
		t.Fatalf("a dead seat was focused: %+v", d)
	}
	if f.used("session.focus_window") {
		t.Fatalf("a dead seat was focused: %v", f.calls)
	}
	if !f.used("session.close_window") || !f.used("session.new_window") {
		t.Fatalf("a dead seat was not replaced: %v", f.calls)
	}
	if closed := text(f.args["session.close_window"]["window_id"]); closed != stale {
		t.Fatalf("deploy closed %q, the dead window was %q", closed, stale)
	}
	if fresh := f.rootBlock("army", "captain-test-mission"); f.dead[fresh] || fresh == dead {
		t.Fatalf("the fresh seat kept the dead block: %+v", d)
	}
	if n := f.seats("army", "captain-test-mission"); n != 1 {
		t.Fatalf("deploy left %d captain windows", n)
	}
}

func TestDeployReplacesADeadSeatAndAcks(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	first, e := s.deploy(h, "rex")
	must(t, e)
	f.killCaptain("army", "captain-test-mission")
	f.forget()

	d, e := s.deploy(h, "rex")
	must(t, e)
	if d.Ack == "" {
		t.Fatalf("a replaced seat was not acked: %+v", d)
	}
	want := "session.list session.view process session.close_window session.new_window process"
	if got := strings.Join(f.steps(), " "); got != want {
		t.Fatalf("the replace called %v", got)
	}
	if d.CaptainWindowID == first.CaptainWindowID || d.CaptainWindowID != f.windowID("army", "captain-test-mission") {
		t.Fatalf("the fresh seat = %q, the dead one was %q", d.CaptainWindowID, first.CaptainWindowID)
	}
	argv, _ := f.captainOptions()["command"].([]any)
	if len(argv) != 4 || text(argv[0]) != loginShell() || text(argv[1]) != "-l" || text(argv[2]) != "-c" {
		t.Fatalf("the fresh window runs %v, want the login shell reading the exec line", argv)
	}
	line := f.execLine()
	if !strings.Contains(line, "launch_id="+d.LaunchID) {
		t.Fatalf("the fresh seat's exec line = %q", line)
	}
	if n := f.writes(); n != 0 {
		t.Fatalf("the fresh seat typed %d times into the block", n)
	}
	if d.Pane != f.rootBlock("army", "captain-test-mission") {
		t.Fatalf("the fresh seat reports pane %q, want its own block", d.Pane)
	}
	r, e := s.load(h)
	must(t, e)
	if r.State.Runtime.LaunchAck != d.Ack {
		t.Fatalf("the record holds ack %q, deploy reported %q", r.State.Runtime.LaunchAck, d.Ack)
	}
}

func TestDeployStopsBeforeTheAckWhenTheSeatCannotBeRead(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	first, e := s.deploy(h, "rex")
	must(t, e)
	f.calls = nil
	f.fail["block.method"] = fmt.Errorf("connection reset by peer")

	_, e = s.deploy(h, "rex")
	wantCode(t, e, "rex_error")
	if !strings.Contains(e.Error(), "connection reset by peer") {
		t.Fatalf("the error lost rex's message: %v", e)
	}
	if f.used("session.new_window") || f.used("session.focus_window") {
		t.Fatalf("a failed liveness read still seated or focused: %v", f.calls)
	}
	r, e := s.load(h)
	must(t, e)
	if r.State.Runtime.LaunchAck != first.Ack {
		t.Fatalf("a failed liveness read changed the ack: %+v", r.State.Runtime)
	}
}

func TestDeployStopsBeforeTheAckWhenRexFails(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	f.fail["session.new_window"] = fmt.Errorf("session_not_found")
	_, e := s.deploy(h, "rex")
	wantCode(t, e, "rex_error")
	if !strings.Contains(e.Error(), "session_not_found") {
		t.Fatalf("the error lost rex's message: %v", e)
	}
	r, e := s.load(h)
	must(t, e)
	if r.State.Runtime.LaunchAck != "" {
		t.Fatalf("a failed deploy acknowledged the launch: %+v", r.State.Runtime)
	}
	reserved := r.State.Runtime.LaunchID
	if !strings.HasPrefix(reserved, "launch-") {
		t.Fatalf("a failed deploy reserved no intent: %+v", r.State.Runtime)
	}
	delete(f.fail, "session.new_window")
	d, e := s.deploy(h, "rex")
	must(t, e)
	if d.LaunchID != reserved || !d.Acknowledged {
		t.Fatalf("the retry = %+v, want the intent %s", d, reserved)
	}
	argv, _ := f.captainOptions()["command"].([]any)
	if out := f.execLine(); len(argv) != 4 || !strings.Contains(out, "launch_id="+reserved) {
		t.Fatalf("the retried seat runs %v with %q", argv, out)
	}
}

func TestDeployNeedsAWorktree(t *testing.T) {
	s, h := fixture(t)
	f := fakeRex(t)
	_, e := s.deploy(h, "rex")
	wantCode(t, e, "worktree_required")
	if len(f.calls) != 0 {
		t.Fatalf("deploy touched rex without a worktree: %v", f.calls)
	}
}

func TestDeployRefusesAnUnknownMux(t *testing.T) {
	s, h := fixture(t)
	_, e := s.deploy(h, "tmux")
	wantCode(t, e, "mux_unsupported")
	for _, want := range []string{"rex", `"tmux"`} {
		if !strings.Contains(e.Error(), want) {
			t.Fatalf("the refusal does not name %q: %v", want, e)
		}
	}
}

func TestDeployRefusesAClosedMission(t *testing.T) {
	s, h, _ := piFixture(t)
	_, e := s.close(h, "retired for the deploy test", true)
	must(t, e)
	fakeRex(t)
	_, e = s.deploy(h, "rex")
	wantCode(t, e, "closed")
}

func TestDeployCommandUsesRexByDefault(t *testing.T) {
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	a, e := platform.ParseArgs([]string{"deploy", h, "--json"})
	must(t, e)
	v, e := cmdDeploy(a, s)
	must(t, e)
	if d := v.(Deployment); d.Mux != "rex" || !d.SessionCreated {
		t.Fatalf("deployment = %+v", d)
	}
	if !f.used("session.new_window") {
		t.Fatal("the command seated no captain")
	}
}

func (f *rexFake) forget() {
	f.calls, f.log = nil, nil
}

func countSteps(f *rexFake, want string) int {
	n := 0
	for _, got := range f.steps() {
		if got == want {
			n++
		}
	}
	return n
}

func TestDeployFailsWhenPiNeverTakesTheSeat(t *testing.T) {
	onePollSeat(t)
	s, h, _ := piFixture(t)
	f := fakeRex(t)
	f.shellForeground = true
	p, e := s.plan(h, "rex", "")
	must(t, e)
	if _, e = (rexSeat{}).place(p, "session:army"); e == nil {
		t.Fatal("a seat whose shell never became pi was reported as seated")
	}
	wantCode(t, e, "rex_error")
	block := f.rootBlock("army", p.CaptainWindow)
	for _, want := range []string{block, f.windowID("army", p.CaptainWindow), filepath.Base(loginShell())} {
		if !strings.Contains(e.Error(), want) {
			t.Fatalf("the failure does not report %q: %v", want, e)
		}
	}
	if n := countSteps(f, "process"); n != seatVerifyTries {
		t.Fatalf("the seat checked the captain %d times, want one check and one retry: %v", n, f.steps())
	}
	if n := countSteps(f, "session.new_window"); n != 1 {
		t.Fatalf("the failed seat opened %d windows", n)
	}
	if n := f.seats("army", p.CaptainWindow); n != 1 {
		t.Fatalf("the failed seat left %d captain windows", n)
	}
	if n := f.writes(); n != 0 {
		t.Fatalf("the failed seat typed %d times into the block", n)
	}
}
