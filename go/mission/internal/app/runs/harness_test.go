package runs

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/domain/mission"
)

const fakeHarnessScript = `#!/bin/sh
log="$FAKE_LOG/$(basename "$0").$(date +%s%N)"
for a in "$@"; do printf '%s\037' "$a"; done > "$log"
printf '%s' "$MISSION_RUN" > "$log.run"
sleep "${FAKE_SLEEP:-0}"
`

const fakePiScript = `#!/bin/sh
log="$FAKE_LOG/pi.$(date +%s%N)"
for a in "$@"; do printf '%s\037' "$a"; done > "$log"
printf '%s' "$MISSION_RUN" > "$log.run"
while [ $# -gt 0 ]; do [ "$1" = --session ] && session=$2; shift; done
case "$session" in
"") ;;
*/* | *.jsonl)
	[ -e "$session" ] || { mkdir -p "$(dirname "$session")"; printf '{"type":"session","version":3,"id":"pi-%s","cwd":"%s"}\n' "$$" "$PWD" > "$session"; } ;;
*) echo "No session found matching '$session'" >&2; exit 1 ;;
esac
`

const fakeCodexScript = `#!/bin/sh
log="$FAKE_LOG/codex.$(date +%s%N)"
for a in "$@"; do printf '%s\037' "$a"; done > "$log"
printf '%s' "$MISSION_RUN" > "$log.run"
for a in "$@"; do [ "$a" = resume ] && exit 0; done
id="codex-$$-$(date +%s%N)"
dir="$HOME/.codex/sessions/2026/12/16"
mkdir -p "$dir"
printf '{"type":"session_meta","payload":{"id":"%s","cwd":"%s"}}\n' "$id" "$(pwd)" > "$dir/rollout-2026-12-16T00-00-00-$id.jsonl"
`

const fakeAgyScript = `#!/bin/sh
log="$FAKE_LOG/agy.$(date +%s%N)"
for a in "$@"; do printf '%s\037' "$a"; done > "$log"
printf '%s' "$MISSION_RUN" > "$log.run"
for a in "$@"; do [ "$a" = --conversation ] && exit 0; done
id="agy-$$-$(date +%s%N)"
cli="$HOME/.gemini/antigravity-cli"
mkdir -p "$cli/cache" "$cli/brain/$id/.system_generated/logs"
printf '{}\n' > "$cli/brain/$id/.system_generated/logs/transcript_full.jsonl"
printf '{"%s":"%s"}\n' "$(pwd)" "$id" > "$cli/cache/last_conversations.json"
`

func fakeHarnesses(t *testing.T) string {
	t.Helper()
	bin, logs := t.TempDir(), t.TempDir()
	for _, h := range harness.Harnesses {
		script := map[string]string{"pi": fakePiScript, "codex": fakeCodexScript, "agy": fakeAgyScript}[h.Name]
		if script == "" {
			script = fakeHarnessScript
		}
		must(t, os.WriteFile(filepath.Join(bin, h.Binary), []byte(script), 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FAKE_LOG", logs)
	for _, k := range []string{"REX_SESSION", "REX_WINDOW", "REX_BLOCK", "MISSION_RUN"} {
		t.Setenv(k, "")
	}
	return logs
}

func lastArgv(t *testing.T, logs, binary string) ([]string, string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(logs, binary+".*[0-9]"))
	if len(matches) == 0 {
		t.Fatalf("%s never ran", binary)
	}
	latest := matches[len(matches)-1]
	b, e := os.ReadFile(latest)
	must(t, e)
	run, e := os.ReadFile(latest + ".run")
	must(t, e)
	return strings.Split(strings.TrimSuffix(string(b), "\x1f"), "\x1f"), string(run)
}

func runOf(t *testing.T, s *testApp, h, id string) mission.Attempt {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, id)
	must(t, e)
	return *a
}

func latestRun(t *testing.T, s *testApp, h string) mission.Attempt {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	return r.State.Attempts[len(r.State.Attempts)-1]
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestRunStartsEachHarnessWithTheBriefing(t *testing.T) {
	logs := fakeHarnesses(t)
	for _, hs := range harness.Harnesses {
		t.Run(hs.Name, func(t *testing.T) {
			s, h := fixture(t)
			t.Setenv("REX_SESSION", "army")
			t.Setenv("REX_BLOCK", "block:07")
			_, e := s.runHarness(h, harness.Run{Harness: hs.Name, Headless: true})
			must(t, e)
			a := latestRun(t, s, h)
			argv, run := lastArgv(t, logs, hs.Binary)
			if run != a.ID || a.Harness != hs.Name || a.Agent != "trooper-test-mission-1" || a.PID == 0 || !a.ProcessExited {
				t.Fatalf("run record: %+v", a)
			}
			if a.Seat == nil || a.Seat.Mux != "rex" || a.Seat.Session != "army" || a.Seat.Block != "block:07" {
				t.Fatalf("seat not recorded: %+v", a.Seat)
			}
			if a.Status != claims.ClaimReleased {
				t.Fatalf("an exit without completing releases the claim: %s", a.Status)
			}
			brief := filepath.Join(filepath.Dir(s.Artifacts(mission.Claim{Handle: h, Attempt: a})), "brief.md")
			text, e := os.ReadFile(brief)
			must(t, e)
			joined := strings.Join(argv, " ")
			if !strings.Contains(joined, string(text)) && !strings.Contains(joined, "@"+brief) {
				t.Fatalf("%s did not get the briefing as its first message: %q", hs.Name, argv)
			}
			if hs.PresetSession != "" && (!strings.Contains(joined, a.SessionID) || !uuidPattern.MatchString(strings.TrimSuffix(filepath.Base(a.SessionFile), ".jsonl"))) {
				t.Fatalf("%s session not recorded: %q %+v", hs.Name, argv, a)
			}
			if hs.PresetSession == "" && (a.SessionID == "" || a.SessionFile != hs.TranscriptFile(a.Cwd, a.SessionID)) {
				t.Fatalf("%s session written during the run not recorded: %+v", hs.Name, a)
			}
		})
	}
}

func TestHeartbeatKeepsALongRunLive(t *testing.T) {
	fakeHarnesses(t)
	t.Setenv("FAKE_SLEEP", "0.6")
	s, h := fixture(t)
	s.BeatEvery = 50 * time.Millisecond
	s.wire()
	_, e := s.runHarness(h, harness.Run{Harness: "claude", Headless: true})
	must(t, e)
	a := latestRun(t, s, h)
	started, _ := time.Parse(time.RFC3339Nano, a.Started)
	beat, _ := time.Parse(time.RFC3339Nano, a.HeartbeatAt)
	if beat.Sub(started) < 400*time.Millisecond {
		t.Fatalf("the run stopped beating early: started %s, last beat %s", a.Started, a.HeartbeatAt)
	}
}

func TestRunResumesTheSameHarnessAndStartsFreshOtherwise(t *testing.T) {
	logs := fakeHarnesses(t)
	s, h := fixture(t, mission.Labels{"attempts": "4"})
	_, e := s.runHarness(h, harness.Run{Harness: "claude", Headless: true})
	must(t, e)
	first := latestRun(t, s, h)
	must(t, os.MkdirAll(filepath.Dir(first.SessionFile), 0o700))
	must(t, os.WriteFile(first.SessionFile, []byte("{}\n"), 0o600))
	_, e = s.Progress(h, first.ID, "", mission.Progress{ID: "p1", Status: "working", Summary: "mapped the hooks"}, nil)
	wantCode(t, e, "claim_lost")

	_, e = s.runHarness(h, harness.Run{Harness: "claude", Headless: true})
	must(t, e)
	argv, _ := lastArgv(t, logs, "claude")
	if len(argv) != 6 || strings.Join(argv[:5], " ") != "-p --permission-mode auto --resume "+first.SessionID || !strings.HasPrefix(argv[5], "Resuming "+h+" S01") || !strings.Contains(argv[5], "artifacts/002/") || !strings.Contains(argv[5], "mission complete "+h+" S01") {
		t.Fatalf("the same harness resumes its session: %q", argv)
	}
	if second := latestRun(t, s, h); second.SessionID != first.SessionID {
		t.Fatalf("the resumed run records the same session: %+v", second)
	}

	_, e = s.runHarness(h, harness.Run{Harness: "claude", Headless: true, Fresh: true})
	must(t, e)
	argv, _ = lastArgv(t, logs, "claude")
	fresh := latestRun(t, s, h)
	if len(argv) != 6 || strings.Join(argv[:5], " ") != "-p --permission-mode auto --session-id "+fresh.SessionID || fresh.SessionID == first.SessionID || !strings.Contains(argv[5], "## Previous runs") || !strings.Contains(argv[5], "run #1 · claude · trooper-test-mission-1 · released") {
		t.Fatalf("--fresh starts a new session with Previous runs: %q", argv)
	}

	_, e = s.runHarness(h, harness.Run{Harness: "pi", Headless: true})
	must(t, e)
	argv, _ = lastArgv(t, logs, "pi")
	brief, e := os.ReadFile(strings.TrimPrefix(argv[len(argv)-1], "@"))
	must(t, e)
	if argv[0] != "-p" || !strings.Contains(string(brief), "## Previous runs") || !strings.Contains(string(brief), "run #3 · claude") {
		t.Fatalf("another harness starts fresh with Previous runs: %q", argv)
	}
	_, e = s.runHarness(h, harness.Run{Harness: "claude", Headless: true, Fresh: true})
	wantCode(t, e, "attempts_spent")
}

func TestPiRunRecordsItsSessionFileAndResumesIt(t *testing.T) {
	logs := fakeHarnesses(t)
	s, h := fixture(t)
	_, e := s.runHarness(h, harness.Run{Harness: "pi", Headless: true})
	must(t, e)
	first := latestRun(t, s, h)
	home, _ := os.UserHomeDir()
	dir := filepath.Join(home, ".pi", "agent", "sessions", "--"+strings.ReplaceAll(strings.TrimPrefix(first.Cwd, "/"), "/", "-")+"--")
	if filepath.Dir(first.SessionFile) != dir || first.SessionID != first.SessionFile || !uuidPattern.MatchString(strings.TrimSuffix(filepath.Base(first.SessionFile), ".jsonl")) {
		t.Fatalf("a pi run records the session file mission chose in pi's session dir %s: %+v", dir, first)
	}
	argv, _ := lastArgv(t, logs, "pi")
	if len(argv) != 4 || argv[0] != "-p" || argv[1] != "--session" || argv[2] != first.SessionFile || !strings.HasPrefix(argv[3], "@") {
		t.Fatalf("pi starts on the chosen session file: %q", argv)
	}
	if _, e := os.Stat(first.SessionFile); e != nil {
		t.Fatalf("pi wrote its session where mission said: %v", e)
	}

	_, e = s.runHarness(h, harness.Run{Harness: "pi", Headless: true})
	must(t, e)
	argv, _ = lastArgv(t, logs, "pi")
	if second := latestRun(t, s, h); second.SessionID != first.SessionID || second.SessionFile != first.SessionFile {
		t.Fatalf("the resumed pi run records the same session: %+v", second)
	}
	if len(argv) != 4 || argv[0] != "-p" || argv[1] != "--session" || argv[2] != first.SessionFile || !strings.HasPrefix(argv[3], "Resuming "+h+" S01") {
		t.Fatalf("a second pi run resumes its session: %q", argv)
	}

	v, e := s.Open(h, "S01", "", false)
	must(t, e)
	if v.Action != "print" || v.Command != "pi --session "+shellWord(first.SessionFile) {
		t.Fatalf("open on an ended pi run prints pi's resume command: %+v", v)
	}

	must(t, os.Remove(first.SessionFile))
	_, e = s.runHarness(h, harness.Run{Harness: "pi", Headless: true})
	must(t, e)
	argv, _ = lastArgv(t, logs, "pi")
	third := latestRun(t, s, h)
	if third.SessionFile == first.SessionFile || len(argv) != 4 || argv[2] != third.SessionFile || !strings.HasPrefix(argv[3], "@") {
		t.Fatalf("a run whose session was never written starts fresh with the brief: %q %+v", argv, third)
	}
}

func TestCodexRunRecordsTheSessionItWroteAndResumesIt(t *testing.T) {
	logs := fakeHarnesses(t)
	s, h := fixture(t)
	_, e := s.runHarness(h, harness.Run{Harness: "codex", Headless: true, Model: "gpt-test"})
	must(t, e)
	first := latestRun(t, s, h)
	home, _ := os.UserHomeDir()
	if first.SessionID == "" || first.SessionFile != filepath.Join(home, ".codex", "sessions", "2026", "12", "16", "rollout-2026-12-16T00-00-00-"+first.SessionID+".jsonl") {
		t.Fatalf("a codex run records the rollout it wrote: %+v", first)
	}
	argv, _ := lastArgv(t, logs, "codex")
	if len(argv) != 5 || strings.Join(argv[:4], " ") != "--model gpt-test exec --approve-for-me" || !strings.HasPrefix(argv[4], "#") {
		t.Fatalf("codex starts headless with the model and the briefing: %q", argv)
	}

	_, e = s.runHarness(h, harness.Run{Harness: "codex", Headless: true})
	must(t, e)
	argv, _ = lastArgv(t, logs, "codex")
	if second := latestRun(t, s, h); second.SessionID != first.SessionID || second.SessionFile != first.SessionFile {
		t.Fatalf("the resumed codex run records the same session: %+v", second)
	}
	if len(argv) != 5 || strings.Join(argv[:4], " ") != "exec --approve-for-me resume "+first.SessionID || !strings.HasPrefix(argv[4], "Resuming "+h+" S01") {
		t.Fatalf("a second codex run resumes its session: %q", argv)
	}

	v, e := s.Open(h, "S01", "", false)
	must(t, e)
	if v.Action != "print" || v.Command != "codex resume --approve-for-me "+shellWord(first.SessionID) {
		t.Fatalf("open on an ended codex run prints codex's resume command: %+v", v)
	}

	must(t, os.Remove(first.SessionFile))
	_, e = s.runHarness(h, harness.Run{Harness: "codex", Headless: true})
	must(t, e)
	argv, _ = lastArgv(t, logs, "codex")
	third := latestRun(t, s, h)
	if third.SessionID == first.SessionID || third.SessionID == "" || len(argv) != 3 || argv[0] != "exec" {
		t.Fatalf("a run whose rollout is gone starts fresh with the brief: %q %+v", argv, third)
	}
}

func TestRunRefusesALiveClaimWithMissionOpen(t *testing.T) {
	fakeHarnesses(t)
	s, h := fixture(t)
	c := claimTest(t, s, h)
	must(t, s.Beat(h, c.Attempt.ID))
	_, e := s.runHarness(h, harness.Run{Harness: "claude", Headless: true})
	wantCode(t, e, "claim_held")
	if !strings.Contains(e.Error(), "mission open "+h+" S01") {
		t.Fatalf("refusal must point at mission open: %v", e)
	}
}

func TestAttachRecordsAnOutsideSessionAndItsSeat(t *testing.T) {
	fakeHarnesses(t)
	t.Setenv("REX_SESSION", "army")
	t.Setenv("REX_BLOCK", "block:04")
	s, h := fixture(t)
	c, e := s.AttachHarness(h, "", claims.HarnessAttach{Harness: "claude", SessionID: "c-1", PID: os.Getpid()})
	must(t, e)
	a := runOf(t, s, h, c.Attempt.ID)
	if a.Harness != "claude" || a.SessionID != "c-1" || a.PID != os.Getpid() || a.Seat == nil || *a.Seat != (mission.Seat{Mux: "rex", Session: "army", Block: "block:04"}) {
		t.Fatalf("attach: %+v %+v", a, a.Seat)
	}
	if got := claimState(t, s, h, a.ID); got != claims.ClaimLive {
		t.Fatalf("a live attached pid keeps the claim live: %s", got)
	}
	again, e := s.AttachHarness(h, "", claims.HarnessAttach{Harness: "claude", SessionID: "c-1"})
	must(t, e)
	if again.Attempt.ID != a.ID {
		t.Fatal("a repeated attach must reuse the run")
	}
	_, e = s.AttachHarness(h, "", claims.HarnessAttach{Harness: "pi", SessionID: "x-9", Run: a.ID})
	must(t, e)
	if got := runOf(t, s, h, a.ID); got.Harness != "pi" || got.SessionID != "x-9" {
		t.Fatalf("attach --attempt updates the run a wrapper started: %+v", got)
	}
}

func TestRunInARexShellWithoutRexSessionFindsTheSessionFromTheBlock(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	f.sessions = append(f.sessions, "dotfiles")
	f.windows["dotfiles"] = []string{"shell"}
	t.Setenv("REX_SESSION", "")
	t.Setenv("REX_BLOCK", f.rootBlock("dotfiles", "shell"))
	s, h := fixture(t)
	v, e := s.runHarness(h, harness.Run{Harness: "pi", Agent: "scout"})
	must(t, e)
	args := f.argsFor("session.new_layer")
	if len(args) != 1 || args[0]["session_id"] != "session:dotfiles" || args[0]["window_id"] != f.windowID("dotfiles", "shell") {
		t.Fatalf("new_layer must float in the window holding REX_BLOCK: %+v", args)
	}
	if a := runOf(t, s, h, v.(mission.Claim).Attempt.ID); a.Seat == nil || a.Seat.Session != "session:dotfiles" {
		t.Fatalf("the seat records the resolved session: %+v", a.Seat)
	}
}

func TestRunInRexOpensAWindowInTheWorktree(t *testing.T) {
	fakeHarnesses(t)
	f := fakeRex(t)
	f.sessions = append(f.sessions, "army")
	f.windows["army"] = []string{"captain"}
	t.Setenv("REX_SESSION", "army")
	t.Setenv("REX_BLOCK", f.rootBlock("army", "captain"))
	s, h := fixture(t)
	v, e := s.runHarness(h, harness.Run{Harness: "claude", Agent: "scout"})
	must(t, e)
	c := v.(mission.Claim)
	args := f.argsFor("session.new_layer")
	if len(args) != 1 || args[0]["session_id"] != "session:army" || args[0]["window_id"] != f.windowID("army", "captain") || text(args[0]["layout"].(map[string]any)["block"].(map[string]any)["label"]) != "test-mission S01 scout" {
		t.Fatalf("new_layer: %+v", args)
	}
	if states := f.argsFor("session.set_layer_state"); len(states) != 1 || states[0]["state"] != "minimized" {
		t.Fatalf("the float starts minimized: %+v", states)
	}
	opts := args[0]["layout"].(map[string]any)["block"].(map[string]any)["options"].(map[string]any)
	line := opts["command"].([]any)[3].(string)
	if opts["cwd"] != c.Attempt.Cwd || !strings.Contains(line, "MISSION_RUN="+c.Attempt.ID) || !strings.Contains(line, "--harness 'claude' --here") {
		t.Fatalf("the window runs the wrapper in the worktree %s: %+v", c.Attempt.Cwd, opts)
	}
	a := runOf(t, s, h, c.Attempt.ID)
	if a.Seat == nil || a.Seat.Window == "" || a.Seat.Block == "" || !mission.Active(a) || a.SessionID == "" {
		t.Fatalf("the parent claims and records the seat: %+v", a)
	}
	t.Setenv("MISSION_RUN", a.ID)
	_, e = s.runHarness(h, harness.Run{Step: "S01", Harness: "claude", Here: true})
	must(t, e)
	if got := latestRun(t, s, h); got.ID != a.ID || got.PID == 0 || got.Status != claims.ClaimReleased {
		t.Fatalf("the window's wrapper adopts the claimed run: %+v", got)
	}
}

func TestRunCommandRecordsItsHarness(t *testing.T) {
	fakeHarnesses(t)
	s, h := fixture(t)
	_, e := runAgent(s.Runs, h, "scout", "", []string{"claude", "-p", "hi"})
	wantCode(t, e, "missing_artifact")
	if a := latestRun(t, s, h); a.Harness != "claude" {
		t.Fatalf("run -- claude records the harness: %+v", a)
	}
}

func TestPiAttachAdoptsTheRunItWasStartedIn(t *testing.T) {
	s, h, p := piFixture(t)
	c, e := s.Claim(h, "", claims.RunSpec{Actor: "pi", Harness: "pi", Cwd: p.Cwd})
	must(t, e)
	p.Run = c.Attempt.ID
	attached, e := s.Attach(h, p)
	must(t, e)
	a := runOf(t, s, h, c.Attempt.ID)
	if attached.Attempt.ID != c.Attempt.ID || a.Harness != "pi" || a.SessionID != p.SessionID || a.SessionFile != p.SessionFile {
		t.Fatalf("pi attach must adopt the wrapper's run: %+v", a)
	}
}

func claimState(t *testing.T, s *testApp, h, run string) string {
	t.Helper()
	r, e := s.Load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, run)
	must(t, e)
	v, e := s.ClaimOf(*a)
	must(t, e)
	return v.State
}

func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s %v", args, out, err)
	}
	return strings.TrimSpace(string(out))
}
