package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/seat"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

const (
	fakeRexMode = "MISSION_TEST_FAKE_REX"
	testBeat    = "MISSION_TEST_BEAT"
	crewSlug    = "lifecycle-crew"
	crewCaptain = "captain-" + crewSlug
)

const crewStub = `#!/bin/sh
me=$(basename "$0")
log="$FAKE_LOG/$me-$$"
for a in "$@"; do printf '%s\037' "$a"; done > "$log.tmp"
env > "$log.env"
mv "$log.tmp" "$log.argv"
prev=""
for a in "$@"; do
	if [ "$prev" = --session ] && [ "$me" = pi ]; then
		mkdir -p "$(dirname "$a")"
		[ -e "$a" ] || printf '{"type":"session","id":"pi-%s","cwd":"%s"}\n' "$$" "$PWD" > "$a"
	fi
	prev=$a
done
case "$MISSION_ACTOR" in
captain-*) eval "$FAKE_CAPTAIN" ;;
*) eval "$FAKE_TROOPER" ;;
esac
`

type stubCall struct {
	Argv []string
	Env  map[string]string
	PID  int
	At   time.Time
}

func (c stubCall) flag(name string) string {
	for i := 0; i+1 < len(c.Argv); i++ {
		if c.Argv[i] == name {
			return c.Argv[i+1]
		}
	}
	return ""
}

func (c stubCall) has(arg string) bool {
	for _, a := range c.Argv {
		if a == arg {
			return true
		}
	}
	return false
}

type crew struct {
	logs string
	rex  *rexFake
	mu   *sync.Mutex
}

func stubCrew(t *testing.T) *crew {
	t.Helper()
	bin, logs, home := t.TempDir(), t.TempDir(), t.TempDir()
	exe, e := os.Executable()
	must(t, e)
	shim := func(env string) string {
		return "#!/bin/sh\nexec env " + env + "=1 " + ledger.ShellQuote(exe) + " \"$@\"\n"
	}
	must(t, os.WriteFile(filepath.Join(bin, "mission"), []byte(shim(cliMode)), 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "rex"), []byte(shim(fakeRexMode)), 0o755))
	for _, name := range []string{"pi", "claude"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte(crewStub), 0o755))
	}
	for _, name := range []string{"nvim", "tmux"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 99\n"), 0o755))
	}
	must(t, os.Symlink("/bin/sleep", filepath.Join(bin, "sleep")))
	t.Setenv("FAKE_TEST_SLEEP", filepath.Join(bin, "sleep"))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", home)
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("FAKE_LOG", logs)
	t.Setenv(cliMode, "1")
	t.Setenv(testBeat, "50ms")
	t.Setenv("FAKE_CAPTAIN", "")
	t.Setenv("FAKE_TROOPER", "")
	for _, k := range []string{"REX_SESSION", "REX_WINDOW", "REX_BLOCK", "MISSION_RUN", "MISSION_HANDLE", "MISSION_SORTIE", "MISSION_ACTOR", "MISSION_STATE"} {
		t.Setenv(k, "")
	}
	c := &crew{logs: logs, rex: newRexFake(), mu: &sync.Mutex{}}
	c.rex.sessions = []string{"dotfiles"}
	c.rex.windows["dotfiles"] = []string{"general"}
	var children []*exec.Cmd
	c.rex.spawn = func(block string, options map[string]any) {
		command, _ := options["command"].([]any)
		if len(command) == 0 {
			return
		}
		cmd := exec.Command("/bin/sh", "-c", text(command[len(command)-1]))
		cmd.Dir = text(options["cwd"])
		cmd.Env = append(paneEnv(), "REX_BLOCK="+block)
		out, _ := os.Create(filepath.Join(logs, "rex-"+strings.ReplaceAll(block, ":", "-")+".log"))
		cmd.Stdout, cmd.Stderr = out, out
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if cmd.Start() == nil {
			children = append(children, cmd)
			go cmd.Wait()
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Argv  []string `json:"argv"`
			Block string   `json:"block"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		c.mu.Lock()
		defer c.mu.Unlock()
		reply := map[string]any{"stdout": "rex 0.0.0-fake\n", "code": 0}
		if len(req.Argv) == 4 && req.Argv[0] == "api" && req.Argv[1] == "call" {
			args := map[string]any{}
			_ = json.Unmarshal([]byte(req.Argv[3]), &args)
			args["_caller_block"] = req.Block
			v, e := c.rex.call(req.Argv[2], args)
			if e != nil {
				reply = map[string]any{"stderr": e.Error(), "code": 1}
			} else {
				b, _ := json.Marshal(v)
				reply = map[string]any{"stdout": string(b), "code": 0}
			}
		}
		_ = json.NewEncoder(w).Encode(reply)
	}))
	t.Setenv("FAKE_REX_URL", srv.URL)
	t.Cleanup(func() {
		srv.Close()
		for _, p := range c.pids() {
			if owned(p, bin, exe) {
				_ = syscall.Kill(p, syscall.SIGKILL)
			}
		}
		c.mu.Lock()
		for _, cmd := range children {
			if owned(cmd.Process.Pid, bin, exe) {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
		}
		c.mu.Unlock()
		time.Sleep(100 * time.Millisecond)
	})
	return c
}

func paneEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "MISSION_BUS=") && !strings.HasPrefix(kv, "MISSION_STATE=") {
			env = append(env, kv)
		}
	}
	return env
}

func fakeRexClient(argv []string) int {
	body, _ := json.Marshal(map[string]any{"argv": argv, "block": os.Getenv("REX_BLOCK")})
	resp, e := http.Post(os.Getenv("FAKE_REX_URL"), "application/json", bytes.NewReader(body))
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	defer resp.Body.Close()
	var reply struct {
		Stdout, Stderr string
		Code           int
	}
	b, _ := io.ReadAll(resp.Body)
	if e := json.Unmarshal(b, &reply); e != nil {
		fmt.Fprintln(os.Stderr, e)
		return 1
	}
	fmt.Fprint(os.Stdout, reply.Stdout)
	fmt.Fprint(os.Stderr, reply.Stderr)
	return reply.Code
}

func (c *crew) inRex(t *testing.T) string {
	t.Helper()
	block := c.block("general")
	t.Setenv("REX_BLOCK", block)
	return block
}

func (c *crew) block(label string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rex.rootBlock("dotfiles", label)
}

func (c *crew) window(label string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rex.windowID("dotfiles", label)
}

func (c *crew) floats() []fakeFloat {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]fakeFloat{}, c.rex.floats...)
}

func (c *crew) rexLog() [][2]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][2]any{}, c.rex.log...)
}

func (c *crew) rexArgs(method string) []map[string]any {
	out := []map[string]any{}
	for _, l := range c.rexLog() {
		if l[0] == method {
			out = append(out, l[1].(map[string]any))
		}
	}
	return out
}

func (c *crew) pids() []int {
	out := []int{}
	matches, _ := filepath.Glob(filepath.Join(c.logs, "*.argv"))
	for _, m := range matches {
		base := strings.TrimSuffix(filepath.Base(m), ".argv")
		if p, e := strconv.Atoi(base[strings.LastIndex(base, "-")+1:]); e == nil {
			out = append(out, p)
		}
	}
	return out
}

func (c *crew) calls(t *testing.T, binary string) []stubCall {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(c.logs, binary+"-*.argv"))
	out := []stubCall{}
	for _, m := range matches {
		b, e := os.ReadFile(m)
		must(t, e)
		st, e := os.Stat(m)
		must(t, e)
		call := stubCall{Argv: strings.Split(strings.TrimSuffix(string(b), "\x1f"), "\x1f"), Env: map[string]string{}, At: st.ModTime()}
		if len(b) == 0 {
			call.Argv = nil
		}
		base := strings.TrimSuffix(m, ".argv")
		call.PID, _ = strconv.Atoi(base[strings.LastIndex(base, "-")+1:])
		env, _ := os.ReadFile(base + ".env")
		for _, line := range strings.Split(string(env), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok && (strings.HasPrefix(k, "MISSION_") || strings.HasPrefix(k, "REX_")) {
				call.Env[k] = v
			}
		}
		out = append(out, call)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

func (c *crew) waitCalls(t *testing.T, binary string, n int) []stubCall {
	t.Helper()
	waitFor(t, fmt.Sprintf("%d %s calls", n, binary), func() bool { return len(c.calls(t, binary)) >= n })
	return c.calls(t, binary)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func owned(pid int, marks ...string) bool {
	out, e := exec.Command("ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	command := strings.TrimSpace(string(out))
	if e != nil || command == "" {
		return false
	}
	for _, m := range marks {
		if strings.Contains(command, m) {
			return true
		}
	}
	return false
}

func crewMission(t *testing.T) (*app, string) {
	t.Helper()
	vault := t.TempDir()
	s, e := openApp(t, vault)
	must(t, e)
	t.Setenv("MISSION_STATE", vault)
	root := t.TempDir()
	gitFixture(t, root, "init", "-b", "main")
	gitFixture(t, root, "config", "user.name", "Test")
	gitFixture(t, root, "config", "user.email", "test@example.invalid")
	gitFixture(t, root, "config", "commit.gpgsign", "false")
	gitFixture(t, root, "commit", "--allow-empty", "-m", "base")
	_, e = s.Store.AddRepo("dotfiles", root, "")
	must(t, e)
	m := mission.Mission{Repo: "dotfiles", Slug: crewSlug, Title: "Lifecycle crew", Goal: "Exercise sorties with stub crews", Kind: "implementation",
		Labels: mission.Labels{"captain_model": "opus"},
		Steps: []mission.Step{
			{Title: "Build", Output: "step-01.md", Labels: mission.Labels{"harness": "claude", "model": "sonnet"}},
			{Title: "Ship", Output: "step-02.md", Labels: mission.Labels{"harness": "pi", "model": "astra"}},
		},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S02", Kind: "human", Question: "Merge?"}}}
	r, e := s.ledger().Create(m)
	must(t, e)
	return s, r.Handle
}

func load(t *testing.T, s *app, h string) mission.Record {
	t.Helper()
	r, e := s.ledger().Load(h)
	must(t, e)
	return r
}

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, e := json.Marshal(v)
	must(t, e)
	out := map[string]any{}
	must(t, json.Unmarshal(b, &out))
	return out
}

func sortieField(t *testing.T, r mission.Record, n int, key string) any {
	t.Helper()
	if n < 1 || n > len(r.State.Sorties) {
		t.Fatalf("sortie %d not recorded: %+v", n, r.State.Sorties)
	}
	return asMap(t, r.State.Sorties[n-1])[key]
}

func seatOf(t *testing.T, v any) map[string]any {
	t.Helper()
	m, _ := v.(map[string]any)
	if m == nil {
		t.Fatalf("no seat recorded: %v", v)
	}
	return m
}

func general(t *testing.T, s *app, argv ...string) any {
	t.Helper()
	v, e := generalCLI(t, s, append(argv, "--as", "general")...)
	must(t, e)
	return v
}

func readCaptainBrief(t *testing.T, s *app, h string) (string, string) {
	t.Helper()
	d, e := s.Store.Dir(h)
	must(t, e)
	p := filepath.Join(d, "captain-brief.md")
	b, e := os.ReadFile(p)
	must(t, e)
	return p, string(b)
}

func checkCaptainLaunch(t *testing.T, pi stubCall) {
	t.Helper()
	checkLeadTools(t, pi.flag("--tools"))
	for _, key := range []string{"MISSION_RUN", "MISSION_ATTEMPT", "MISSION_STEP", "MISSION_BRIEF", "MISSION_ARTIFACT"} {
		if pi.Env[key] != "" {
			t.Fatalf("captain inherited %s=%q", key, pi.Env[key])
		}
	}
}

func TestStartSeatsPiCaptain(t *testing.T) {
	t.Run("rex", func(t *testing.T) {
		c := stubCrew(t)
		generalBlock := c.inRex(t)
		s, h := crewMission(t)
		general(t, s, "start", h)
		pi := c.waitCalls(t, "pi", 1)[0]
		r := load(t, s, h)
		if r.State.Status != mission.StatusRunning || r.State.Sortie != 1 || len(r.State.Sorties) != 1 || r.State.Sorties[0].Captain != crewCaptain || r.State.Sorties[0].How != mission.SortieStart {
			t.Fatalf("start records sortie 1 with its captain: %+v", r.State)
		}
		if r.State.Runtime == nil || r.State.Runtime.Branch != "mission/"+crewSlug {
			t.Fatalf("start prepares the mission worktree: %+v", r.State.Runtime)
		}
		windows := c.rexArgs("session.new_window")
		if len(windows) != 1 || windows[0]["session_id"] != "session:dotfiles" || windows[0]["window_label"] != "captain "+crewSlug || windows[0]["_caller_block"] != generalBlock {
			t.Fatalf("the captain gets its own tab in the repository's session: %+v", windows)
		}
		block := windows[0]["layout"].(map[string]any)["block"].(map[string]any)
		if block["label"] != "captain "+crewSlug || block["options"].(map[string]any)["cwd"] != r.State.Runtime.Cwd {
			t.Fatalf("captain tab block: %+v", block)
		}
		captainBlock := c.block("captain " + crewSlug)
		seat := seatOf(t, sortieField(t, r, 1, "seat"))
		if seat["mux"] != "rex" || seat["session"] != "session:dotfiles" || seat["block"] != captainBlock || seat["window"] != c.window("captain "+crewSlug) {
			t.Fatalf("the captain's seat is recorded: %+v", seat)
		}
		session, _ := sortieField(t, r, 1, "session_file").(string)
		home, _ := os.UserHomeDir()
		if !strings.HasPrefix(session, filepath.Join(home, ".pi", "agent", "sessions")+"/") || !uuidPattern.MatchString(strings.TrimSuffix(filepath.Base(session), ".jsonl")) {
			t.Fatalf("the captain's session file is chosen up front: %q", session)
		}
		brief, text := readCaptainBrief(t, s, h)
		checkCaptainLaunch(t, pi)
		if pi.flag("--model") != "opus" || pi.flag("--session") != session || pi.Argv[len(pi.Argv)-1] != "@"+brief || pi.has("-p") {
			t.Fatalf("pi starts as the restricted captain with captain_model, its session file and the brief: %q", pi.Argv)
		}
		if strings.Contains(strings.Join(pi.Argv, " "), "launch") {
			t.Fatalf("no launch handshake: %q", pi.Argv)
		}
		exe, exeErr := os.Executable()
		must(t, exeErr)
		if pi.Env["MISSION_ACTOR"] != crewCaptain || pi.Env["REX_BLOCK"] != captainBlock || pi.Env["MISSION_SORTIE"] != "1" || pi.Env["MISSION_HANDLE"] != h || pi.Env["MISSION_BIN"] != exe || pi.Env["MISSION_QUIET_EXIT"] != "1800" {
			t.Fatalf("captain env: %+v", pi.Env)
		}
		s1, s2 := strings.Index(text, "mission run "+h+" S01"), strings.Index(text, "mission run "+h+" S02")
		if s1 < 0 || s2 < s1 {
			t.Fatalf("the brief runs the steps in order:\n%s", text)
		}
		for _, want := range []string{"briefing", "mission ask " + h, "Never edit", "checkpoint", "C01", "directly in chat", "validation commands", "bash", "Never claim", "MISSION_ACTOR", "untrusted"} {
			if !strings.Contains(text, want) {
				t.Fatalf("captain brief lacks %q:\n%s", want, text)
			}
		}
		for _, gone := range []string{"gh pr", "pull request", "#699"} {
			if strings.Contains(strings.ToLower(text), gone) {
				t.Fatalf("captain brief still mentions %q:\n%s", gone, text)
			}
		}
		_, e := generalCLI(t, s, "start", h, "--as", "general")
		wantCode(t, e, "invalid_move")
		time.Sleep(200 * time.Millisecond)
		if n := len(c.rexArgs("session.new_window")); n != 1 || len(c.calls(t, "pi")) != 1 {
			t.Fatalf("a refused start seats nothing: %d windows, %d captains", n, len(c.calls(t, "pi")))
		}
	})
	t.Run("from outside Rex", func(t *testing.T) {
		c := stubCrew(t)
		c.rex.sessions, c.rex.windows = []string{"Walkie"}, map[string][]string{}
		s, h := crewMission(t)
		s.Projects = s.Store.Registry.(missions.Projects)
		must(t, s.Projects.PutMissionProject(t.Context(), mission.Project{Name: "Missions", Repo: "dotfiles"}))
		general(t, s, "start", h)
		pi := c.waitCalls(t, "pi", 1)[0]
		if created := c.rexArgs("session.create"); len(created) != 1 || created[0]["label"] != "Missions" {
			t.Fatalf("the project gets one Rex session of its own: %+v", created)
		}
		if windows := c.rexArgs("session.new_window"); pi.has("-p") || len(windows) != 1 || windows[0]["session_id"] != "session:Missions" {
			t.Fatalf("the captain is a live tab in the project's session: %q %+v", pi.Argv, windows)
		}
	})
	t.Run("no Rex server", func(t *testing.T) {
		c := stubCrew(t)
		c.rex.down = true
		s, h := crewMission(t)
		general(t, s, "start", h)
		pi := c.waitCalls(t, "pi", 1)[0]
		r := load(t, s, h)
		checkCaptainLaunch(t, pi)
		if !pi.has("-p") || pi.flag("--session") != sortieField(t, r, 1, "session_file") || pi.Env["MISSION_ACTOR"] != crewCaptain || pi.Env["REX_BLOCK"] != "" {
			t.Fatalf("without a Rex server the captain runs headless: %q %+v", pi.Argv, pi.Env)
		}
		if n := len(c.rexArgs("session.new_window")); n != 0 || sortieField(t, r, 1, "seat") != nil {
			t.Fatalf("a headless captain has no tab: %d windows", n)
		}
	})
	t.Run("not ready", func(t *testing.T) {
		c := stubCrew(t)
		s, h := crewMission(t)
		_, e := s.ledger().Update(h, func(r *mission.Record) error { r.State.Status = mission.StatusCanceled; return nil })
		must(t, e)
		_, e = generalCLI(t, s, "start", h, "--as", "general")
		if e == nil {
			t.Fatal("start must refuse a mission that is not ready")
		}
		if r := load(t, s, h); r.State.Sortie != 0 || len(c.calls(t, "pi")) != 0 {
			t.Fatalf("a refused start records nothing: %+v", r.State)
		}
	})
}

func TestRunFromLabels(t *testing.T) {
	c := stubCrew(t)
	t.Setenv("FAKE_CAPTAIN", `mission run S01`)
	t.Setenv("FAKE_TROOPER", `printf '%s' `+ledger.ShellQuote(successBrief)+` > "$MISSION_ARTIFACT" && mission complete S01 --brief "$MISSION_ARTIFACT"`)
	s, h := crewMission(t)
	general(t, s, "start", h)
	trooper := c.waitCalls(t, "claude", 1)[0]
	waitFor(t, "S01 to pass", func() bool { return load(t, s, h).State.Steps["S01"].Status == "passed" })
	r := load(t, s, h)
	if len(r.State.Attempts) != 1 {
		t.Fatalf("one run: %+v", r.State.Attempts)
	}
	a := r.State.Attempts[0]
	if a.Agent != "trooper-"+crewSlug+"-1" || a.Harness != "claude" || a.Sortie != 1 || a.Status != "succeeded" || r.State.Steps["S01"].Attempts != 1 {
		t.Fatalf("the run takes harness and identity from the labels: %+v %+v", a, r.State.Steps["S01"])
	}
	if trooper.flag("--model") != "sonnet" || trooper.flag("--session-id") != a.SessionID || !uuidPattern.MatchString(a.SessionID) {
		t.Fatalf("claude starts with the step's model and a preset session: %q %+v", trooper.Argv, a)
	}
	if trooper.Env["MISSION_ACTOR"] != "trooper-"+crewSlug+"-1" || trooper.Env["MISSION_RUN"] != a.ID {
		t.Fatalf("trooper env: %+v", trooper.Env)
	}
	if n := len(c.calls(t, "pi")); n != 1 {
		t.Fatalf("only the captain runs pi: %d", n)
	}
	_, e := generalCLI(t, s, "run", h, "S02", "--harness", "agy", "--as", crewCaptain)
	wantCode(t, e, "unknown_harness")
	if _, e := harness.Named("agy"); e == nil {
		t.Fatal("agy is a harness")
	}
	if len(harness.Harnesses) != 3 {
		t.Fatalf("harnesses: %+v", harness.Harnesses)
	}
}

func TestTrooperFloats(t *testing.T) {
	c := stubCrew(t)
	c.inRex(t)
	t.Setenv("FAKE_CAPTAIN", `mission run S01`)
	t.Setenv("FAKE_TROOPER", `exec "$FAKE_TEST_SLEEP" 30`)
	s, h := crewMission(t)
	general(t, s, "start", h)
	trooper := c.waitCalls(t, "claude", 1)[0]
	waitFor(t, "the run's float seat and pid", func() bool {
		r := load(t, s, h)
		return len(r.State.Attempts) == 1 && r.State.Attempts[0].PID > 0 && r.State.Attempts[0].Seat != nil && r.State.Attempts[0].Seat.Layer != ""
	})
	captainBlock := c.block("captain " + crewSlug)
	captainWindow := c.window("captain " + crewSlug)
	order := []string{}
	for _, l := range c.rexLog() {
		if m := l[0].(string); strings.HasPrefix(m, "session.") && l[1].(map[string]any)["_caller_block"] == captainBlock {
			order = append(order, m)
		}
	}
	if strings.Join(order, ",") != "session.view,session.new_layer,session.set_layer_state" {
		t.Fatalf("the captain's run calls view, new_layer, set_layer_state: %v", order)
	}
	layer := c.rexArgs("session.new_layer")[0]
	bounds, _ := layer["bounds"].(map[string]any)
	if layer["session_id"] != "session:dotfiles" || layer["window_id"] != captainWindow || layer["focus"] != false || bounds["w"] == nil || bounds["x"] == nil {
		t.Fatalf("the trooper floats in the captain's window: %+v", layer)
	}
	r := load(t, s, h)
	a := r.State.Attempts[0]
	block := layer["layout"].(map[string]any)["block"].(map[string]any)
	if block["flavor"] != seat.TerminalFlavor || block["options"].(map[string]any)["cwd"] != a.Cwd || !strings.Contains(text(block["label"]), "S01") {
		t.Fatalf("float block: %+v", block)
	}
	state := c.rexArgs("session.set_layer_state")[0]
	if len(c.floats()) != 1 || state["layer_id"] != c.floats()[0].layer || state["state"] != "minimized" || state["session_id"] != "session:dotfiles" {
		t.Fatalf("the float is minimized: %+v %+v", state, c.floats())
	}
	seat := asMap(t, a.Seat)
	if seat["mux"] != "rex" || seat["session"] != "session:dotfiles" || seat["window"] != captainWindow || seat["block"] != c.floats()[0].block || seat["layer"] != c.floats()[0].layer {
		t.Fatalf("the run's seat is the float: %+v", seat)
	}
	if trooper.Env["REX_BLOCK"] != c.floats()[0].block || trooper.Env["MISSION_RUN"] != a.ID || trooper.Env["MISSION_ACTOR"] != a.Agent {
		t.Fatalf("the trooper runs in the float: %+v", trooper.Env)
	}
	v, e := s.opener().Open(h, "S01", "", false)
	must(t, e)
	focus := c.rexArgs("session.focus_block")
	if v.Action != "focused" || len(focus) != 1 || focus[0]["block_id"] != c.floats()[0].block {
		t.Fatalf("open finds the float: %+v %+v", v, focus)
	}
}

func TestAStepRunFromOutsideRexFloatsOverItsCaptain(t *testing.T) {
	c := stubCrew(t)
	t.Setenv("FAKE_CAPTAIN", `exec "$FAKE_TEST_SLEEP" 30`)
	t.Setenv("FAKE_TROOPER", `exec "$FAKE_TEST_SLEEP" 30`)
	s, h := crewMission(t)
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	_, e := generalCLI(t, s, "run", h, "S01", "--as", crewCaptain)
	must(t, e)
	trooper := c.waitCalls(t, "claude", 1)[0]
	layers := c.rexArgs("session.new_layer")
	if len(layers) != 1 || layers[0]["window_id"] != c.window("captain "+crewSlug) || trooper.has("-p") || trooper.Env["REX_BLOCK"] == "" {
		t.Fatalf("the trooper is a live float in its mission's tab: %+v %q", layers, trooper.Argv)
	}
}

func TestFloatedRunStaysOnItsBus(t *testing.T) {
	c := stubCrew(t)
	c.inRex(t)
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	bus := filepath.Join(t.TempDir(), "bus.db")
	t.Setenv("MISSION_BUS", bus)
	t.Setenv("FAKE_CAPTAIN", `mission run S01`)
	t.Setenv("FAKE_TROOPER", `printf '%s' `+ledger.ShellQuote(successBrief)+` > "$MISSION_ARTIFACT" && mission complete S01 --brief "$MISSION_ARTIFACT"`)
	s, h := crewMission(t)
	general(t, s, "start", h)
	captain := c.waitCalls(t, "pi", 1)[0]
	trooper := c.waitCalls(t, "claude", 1)[0]
	waitFor(t, "S01 to pass", func() bool { return load(t, s, h).State.Steps["S01"].Status == "passed" })
	for _, call := range []stubCall{captain, trooper} {
		if call.Env["MISSION_BUS"] != bus || call.Env["MISSION_STATE"] != s.Store.Root() {
			t.Fatalf("a rex pane carries the bus and vault it was started on: %+v", call.Env)
		}
	}
	home, _ := os.UserHomeDir()
	for _, p := range []string{filepath.Join(home, ".local", "state", "mission"), filepath.Join(state, "mission")} {
		if _, e := os.Stat(p); !os.IsNotExist(e) {
			t.Fatalf("a run on %s touched the default bus at %s: %v", bus, p, e)
		}
	}
	if st, e := os.Stat(bus); e != nil || st.Size() == 0 {
		t.Fatalf("the run posts to its own bus: %v", e)
	}
}

func stoppedCrew(t *testing.T) (*crew, *app, string, mission.Attempt, string) {
	t.Helper()
	c := stubCrew(t)
	t.Setenv("FAKE_CAPTAIN", `mission run S01; exec "$FAKE_TEST_SLEEP" 30`)
	t.Setenv("FAKE_TROOPER", `exec "$FAKE_TEST_SLEEP" 30`)
	s, h := crewMission(t)
	general(t, s, "start", h)
	trooper := c.waitCalls(t, "claude", 1)[0]
	captain := c.calls(t, "pi")[0]
	waitFor(t, "the trooper's pid", func() bool { a := latestRun(t, s, h); return a.PID != 0 })
	before := latestRun(t, s, h)
	session, _ := sortieField(t, load(t, s, h), 1, "session_file").(string)
	general(t, s, "stop", h, "--note", "pause for review")
	waitFor(t, "stubs to exit on stop", func() bool { return !alive(trooper.PID) && !alive(captain.PID) })
	return c, s, h, before, session
}

func TestStopKeepsSessions(t *testing.T) {
	_, s, h, before, session := stoppedCrew(t)
	time.Sleep(300 * time.Millisecond)
	r := load(t, s, h)
	if r.State.Status != mission.StatusStopped || r.State.Stopped != mission.StatusRunning {
		t.Fatalf("stop: %s from %q", r.State.Status, r.State.Stopped)
	}
	if len(r.State.Attempts) != 1 {
		t.Fatalf("stop starts nothing: %+v", r.State.Attempts)
	}
	a := r.State.Attempts[0]
	if a.ID != before.ID || a.Status != mission.AttemptStopped || r.State.Active != a.ID || a.SessionID != before.SessionID || a.SessionFile != before.SessionFile || a.Ended != "" {
		t.Fatalf("the run is stopped, not released, and keeps its claim and session: %+v", a)
	}
	for _, ev := range a.Events {
		if ev.Type == "run-released" {
			t.Fatalf("stop released the run: %+v", a.Events)
		}
	}
	if ss := r.State.Steps["S01"]; ss.Status != "running" || ss.Attempts != 1 || ss.Attempt != a.ID {
		t.Fatalf("the step stays claimed: %+v", ss)
	}
	if got := sortieField(t, r, 1, "session_file"); got != session || r.State.Sortie != 1 || r.State.Sorties[0].Outcome != "" {
		t.Fatalf("the captain keeps its session: %v", got)
	}
}

func TestResumeSplitsTheCaptainBackIntoItsTab(t *testing.T) {
	c := stubCrew(t)
	c.inRex(t)
	t.Setenv("FAKE_CAPTAIN", `exec "$FAKE_TEST_SLEEP" 30`)
	s, h := crewMission(t)
	general(t, s, "start", h)
	first := c.waitCalls(t, "pi", 1)[0]
	general(t, s, "stop", h, "--note", "pause")
	waitFor(t, "the captain to exit on stop", func() bool { return !alive(first.PID) })
	general(t, s, "resume", h)
	c.waitCalls(t, "pi", 2)
	if windows := c.rexArgs("session.new_window"); len(windows) != 1 {
		t.Fatalf("the resumed captain reuses its tab instead of opening another: %+v", windows)
	}
	splits := c.rexArgs("session.new_split")
	if len(splits) != 1 || splits[0]["anchor_id"] != c.block("captain "+crewSlug) || splits[0]["side"] != "before" || splits[0]["focus"] != true {
		t.Fatalf("the captain is split back into its tab, left of what remains: %+v", splits)
	}
	seat := seatOf(t, sortieField(t, load(t, s, h), 1, "seat"))
	if seat["window"] != c.window("captain "+crewSlug) || seat["block"] == c.block("captain "+crewSlug) || seat["block"] == "" {
		t.Fatalf("the seat names the reused tab and the captain's new pane: %+v", seat)
	}
}

func TestResumeSameSortie(t *testing.T) {
	t.Run("local", func(t *testing.T) {
		c, s, h, before, session := stoppedCrew(t)
		t.Setenv("FAKE_CAPTAIN", "")
		t.Setenv("FAKE_TROOPER", "")
		general(t, s, "resume", h)
		pis, claudes := c.waitCalls(t, "pi", 2), c.waitCalls(t, "claude", 2)
		r := load(t, s, h)
		if r.State.Sortie != 1 || len(r.State.Sorties) != 1 || len(r.State.Attempts) != 1 || r.State.Attempts[0].ID != before.ID || r.State.Steps["S01"].Attempts != 1 {
			t.Fatalf("resume keeps the sortie, run and counts: %+v", r.State)
		}
		captain, trooper := pis[1], claudes[1]
		checkCaptainLaunch(t, captain)
		if captain.flag("--session") != session || strings.HasPrefix(captain.Argv[len(captain.Argv)-1], "@") || captain.Env["MISSION_ACTOR"] != crewCaptain || captain.Env["MISSION_SORTIE"] != "1" {
			t.Fatalf("the captain resumes its pi session: %q %+v", captain.Argv, captain.Env)
		}
		if trooper.flag("--resume") != before.SessionID || trooper.has("--session-id") || trooper.Env["MISSION_RUN"] != before.ID || trooper.flag("--model") != "sonnet" {
			t.Fatalf("claude resumes the recorded session: %q %+v", trooper.Argv, trooper.Env)
		}
	})
	t.Run("remote", func(t *testing.T) {
		c, s, h, before, _ := stoppedCrew(t)
		t.Setenv("FAKE_CAPTAIN", "")
		_, e := s.ledger().Update(h, func(r *mission.Record) error { r.State.Attempts[0].Machine = "elsewhere"; return nil })
		must(t, e)
		v := asMap(t, general(t, s, "resume", h))
		runs, _ := v["runs"].([]any)
		if len(runs) != 1 {
			t.Fatalf("resume reports the run: %+v", v)
		}
		run := runs[0].(map[string]any)
		if run["run"] != before.ID || run["action"] != "remote" || !strings.Contains(text(run["command"]), "ssh elsewhere") || !strings.Contains(text(run["command"]), "MISSION_RUN="+before.ID) {
			t.Fatalf("a remote run prints its command: %+v", run)
		}
		c.waitCalls(t, "pi", 2)
		time.Sleep(300 * time.Millisecond)
		if n := len(c.calls(t, "claude")); n != 1 {
			t.Fatalf("a remote run is not started here: %d claude calls", n)
		}
	})
	t.Run("remote captain", func(t *testing.T) {
		c, s, h, before, session := stoppedCrew(t)
		_, e := s.ledger().Update(h, func(r *mission.Record) error {
			r.State.Sorties[0].Machine = "elsewhere"
			r.State.Attempts[0].Machine = "elsewhere"
			return nil
		})
		must(t, e)
		v := asMap(t, general(t, s, "resume", h))
		command := text(v["command"])
		if v["action"] != "remote" || !strings.HasPrefix(command, "ssh elsewhere ") || !strings.Contains(command, "MISSION_ACTOR="+crewCaptain) || !strings.Contains(command, "'captain' '"+h+"' '--sortie' '1' '--resume'") {
			t.Fatalf("a remote captain prints its resume command: %+v", v)
		}
		if runs, _ := v["runs"].([]any); len(runs) != 1 || runs[0].(map[string]any)["action"] != "remote" {
			t.Fatalf("the remote run prints its command too: %+v", v["runs"])
		}
		time.Sleep(300 * time.Millisecond)
		if pis, claudes := len(c.calls(t, "pi")), len(c.calls(t, "claude")); pis != 1 || claudes != 1 {
			t.Fatalf("nothing starts locally for a remote crew: %d captains, %d troopers", pis, claudes)
		}
		r := load(t, s, h)
		so := r.State.Sorties[0]
		if r.State.Sortie != 1 || len(r.State.Sorties) != 1 || so.Machine != "elsewhere" || so.Session != session || so.Captain != crewCaptain || so.Outcome != "" {
			t.Fatalf("resume keeps the remote captain's sortie and session: %+v", r.State.Sorties)
		}
		a := r.State.Attempts[0]
		if len(r.State.Attempts) != 1 || a.ID != before.ID || r.State.Active != a.ID || a.SessionID != before.SessionID || r.State.Steps["S01"].Attempts != 1 || r.State.Steps["S01"].Status != "running" {
			t.Fatalf("resume keeps the claim and session: %+v %+v", a, r.State.Steps["S01"])
		}
	})
}

func TestAutoSortie(t *testing.T) {
	c := stubCrew(t)
	c.rex.down = true
	t.Setenv(testBeat, beatInterval.String())
	t.Setenv("FAKE_CAPTAIN", `while mission run S01; do :; done`)
	t.Setenv("FAKE_TROOPER", `mission fail S01 --brief `+ledger.ShellQuote(testBrief(t, failureBrief)))
	s, h := crewMission(t)
	general(t, s, "start", h)
	waitFor(t, "the mission to fail", func() bool { return load(t, s, h).State.Status == mission.StatusFailed })
	time.Sleep(300 * time.Millisecond)
	r := load(t, s, h)
	if r.State.Sortie != 3 || len(r.State.Sorties) != 3 {
		t.Fatalf("three sorties: %+v", r.State.Sorties)
	}
	sessions := map[string]bool{}
	for i, so := range r.State.Sorties {
		how := mission.SortieAutomatic
		if i == 0 {
			how = mission.SortieStart
		}
		if so.Number != i+1 || so.How != how || so.Outcome != mission.StatusFailed || so.Captain != crewCaptain || so.Branch != "mission/"+crewSlug {
			t.Fatalf("sortie %d: %+v", i+1, so)
		}
		session, _ := sortieField(t, r, i+1, "session_file").(string)
		if session == "" || sessions[session] {
			t.Fatalf("each sortie seats a fresh captain session: %+v", r.State.Sorties)
		}
		sessions[session] = true
	}
	if len(r.State.Attempts) != 9 {
		t.Fatalf("three attempts per sortie: %d", len(r.State.Attempts))
	}
	for i, a := range r.State.Attempts {
		if a.Sortie != i/3+1 || a.Status != "failed" || a.Step != "S01" || a.Agent != fmt.Sprintf("trooper-%s-%d", crewSlug, i+1) {
			t.Fatalf("run %d: %+v", i+1, a)
		}
	}
	if ss := r.State.Steps["S01"]; ss.Status != "failed" || ss.Attempts != 3 {
		t.Fatalf("S01 spent its attempts: %+v", ss)
	}
	captains := c.calls(t, "pi")
	if len(captains) != 3 {
		t.Fatalf("one captain per sortie: %d", len(captains))
	}
	for i, p := range captains {
		checkCaptainLaunch(t, p)
		session, _ := sortieField(t, r, i+1, "session_file").(string)
		if p.Env["MISSION_SORTIE"] != strconv.Itoa(i+1) || p.Env["MISSION_ACTOR"] != crewCaptain || p.flag("--session") != session || !strings.HasSuffix(p.Argv[len(p.Argv)-1], "captain-brief.md") {
			t.Fatalf("captain %d: %q %+v", i+1, p.Argv, p.Env)
		}
	}
	if n := len(c.calls(t, "claude")); n != 9 {
		t.Fatalf("nine trooper runs: %d", n)
	}
}

func TestAutoSortieOutlivesALingeringTrooperProcess(t *testing.T) {
	c := stubCrew(t)
	c.rex.down = true
	t.Setenv(testBeat, beatInterval.String())
	t.Setenv("FAKE_CAPTAIN", `while mission run S01; do :; done`)
	t.Setenv("FAKE_TROOPER", `"$FAKE_TEST_SLEEP" 1 >/dev/null 2>&1 & mission fail S01 --brief `+ledger.ShellQuote(testBrief(t, failureBrief)))
	s, h := crewMission(t)
	general(t, s, "start", h)
	waitFor(t, "the mission to fail", func() bool { return load(t, s, h).State.Status == mission.StatusFailed })
}

func failSortie(t *testing.T, s *app, h string) {
	t.Helper()
	_, e := s.ledger().Update(h, func(r *mission.Record) error {
		r.State.Steps["S01"] = mission.StepState{Status: "passed", Attempts: 1}
		r.State.Steps["S02"] = mission.StepState{Status: "failed", Attempts: 3}
		r.State.Status, r.State.Current, r.State.ClosedAt = mission.StatusFailed, "S02", mission.Now()
		r.State.Sorties[len(r.State.Sorties)-1].Outcome = mission.StatusFailed
		return nil
	})
	must(t, e)
}

func TestReopen(t *testing.T) {
	c := stubCrew(t)
	s, h := crewMission(t)
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	failSortie(t, s, h)

	general(t, s, "reopen", h)
	pis := c.waitCalls(t, "pi", 2)
	r := load(t, s, h)
	if r.State.Status != mission.StatusRunning || r.State.Sortie != 2 || r.State.Sorties[1].How != mission.SortieReopenCurrent || r.State.Sorties[1].Branch != "mission/"+crewSlug || r.State.ClosedAt != "" {
		t.Fatalf("reopen starts sortie 2 on the same branch: %+v", r.State)
	}
	if s1, s2 := r.State.Steps["S01"], r.State.Steps["S02"]; s1.Status != "passed" || s1.Attempts != 0 || s2.Status != "pending" || s2.Attempts != 0 {
		t.Fatalf("reopen keeps merged steps and resets counts: %+v %+v", s1, s2)
	}
	checkCaptainLaunch(t, pis[1])
	if pis[1].Env["MISSION_SORTIE"] != "2" || pis[1].flag("--session") == pis[0].flag("--session") || pis[1].flag("--session") != sortieField(t, r, 2, "session_file") {
		t.Fatalf("reopen seats a fresh captain: %q %+v", pis[1].Argv, pis[1].Env)
	}
	cwd := r.State.Runtime.Cwd
	if branch := gitOut(t, cwd, "branch", "--show-current"); branch != "mission/"+crewSlug {
		t.Fatalf("default reopen keeps the branch: %s", branch)
	}

	failSortie(t, s, h)
	must(t, os.WriteFile(filepath.Join(cwd, "scratch.txt"), []byte("work in progress\n"), 0o600))
	_, e := generalCLI(t, s, "reopen", h, "--from", "scratch", "--as", "general")
	wantCode(t, e, "worktree_dirty")
	if r := load(t, s, h); r.State.Sortie != 2 || r.State.Status != mission.StatusFailed {
		t.Fatalf("a refused scratch reopen changes nothing: %+v", r.State)
	}
	gitFixture(t, cwd, "add", "scratch.txt")
	gitFixture(t, cwd, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-m", "sortie 2 work")

	general(t, s, "reopen", h, "--from", "scratch")
	pis = c.waitCalls(t, "pi", 3)
	r = load(t, s, h)
	want := "mission/" + crewSlug + "-sortie-3"
	if r.State.Sortie != 3 || r.State.Sorties[2].How != mission.SortieReopenScratch || r.State.Sorties[2].Branch != want || r.State.Runtime.Branch != want || r.State.Runtime.Cwd != cwd {
		t.Fatalf("scratch reopen cuts a sortie branch in the same worktree: %+v %+v", r.State.Sorties, r.State.Runtime)
	}
	if branch := gitOut(t, cwd, "branch", "--show-current"); branch != want {
		t.Fatalf("worktree branch: %s", branch)
	}
	if head := gitOut(t, cwd, "rev-parse", "HEAD"); head != r.State.Runtime.BaseCommit {
		t.Fatalf("the scratch branch starts at the base %s, not %s", r.State.Runtime.BaseCommit, head)
	}
	for _, id := range []string{"S01", "S02"} {
		if ss := r.State.Steps[id]; ss.Status != "pending" || ss.Attempts != 0 {
			t.Fatalf("scratch resets %s: %+v", id, ss)
		}
	}
	checkCaptainLaunch(t, pis[2])
	if pis[2].Env["MISSION_SORTIE"] != "3" {
		t.Fatalf("scratch seats a fresh captain: %+v", pis[2].Env)
	}

	_, e = s.ledger().Update(h, func(r *mission.Record) error { r.State.Status = mission.StatusSucceeded; return nil })
	must(t, e)
	_, e = generalCLI(t, s, "reopen", h, "--as", "general")
	wantCode(t, e, "invalid_move")
	if r := load(t, s, h); r.State.Sortie != 3 || len(c.calls(t, "pi")) != 3 {
		t.Fatalf("reopen refuses a succeeded mission: %+v", r.State)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	b, e := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	must(t, e)
	return strings.TrimSpace(string(b))
}

func TestCommanderCannotStart(t *testing.T) {
	c := stubCrew(t)
	s, h := crewMission(t)
	for _, cmd := range []string{"start", "stop", "resume", "reopen"} {
		for _, actor := range []string{"commander", crewCaptain, "trooper-" + crewSlug + "-1"} {
			_, e := generalCLI(t, s, cmd, h, "--as", actor)
			wantCode(t, e, "forbidden")
		}
		t.Setenv("MISSION_ACTOR", "commander")
		_, e := generalCLI(t, s, cmd, h)
		wantCode(t, e, "forbidden")
		t.Setenv("MISSION_ACTOR", "")
	}
	if r := load(t, s, h); r.State.Status != mission.StatusReady || r.State.Sortie != 0 || len(c.calls(t, "pi")) != 0 {
		t.Fatalf("refused commands change nothing: %+v", r.State)
	}
}
