package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type lateHarness struct {
	name, model string
	writes      string
	resume      []string
	grants      bool
}

var lateHarnesses = []lateHarness{{
	name: "codex", model: "gpt-test", resume: []string{"resume", "--approve-for-me"},
	writes: `case " $* " in
*" resume "*) ;;
*)
	id="cx-$$"
	mkdir -p "$HOME/.codex/sessions/2026/12/16"
	printf '{"type":"session_meta","payload":{"id":"%s","cwd":"%s"}}\n' "$id" "$PWD" > "$HOME/.codex/sessions/2026/12/16/rollout-2026-12-16T00-00-00-$id.jsonl"
	;;
esac
`,
}, {
	name: "agy", model: "gemini-test", resume: []string{"--mode", "accept-edits", "--conversation"}, grants: true,
	writes: `case " $* " in
*" --conversation "*) ;;
*)
	id="agy-$$"
	cli="$HOME/.gemini/antigravity-cli"
	mkdir -p "$cli/cache" "$cli/brain/$id/.system_generated/logs"
	printf '{}\n' > "$cli/brain/$id/.system_generated/logs/transcript_full.jsonl"
	printf '{"/elsewhere":"other","%s":"%s"}\n' "$PWD" "$id" > "$cli/cache/last_conversations.json"
	;;
esac
cat "$HOME"/.gemini/config/projects/*.json > "$log.grant" 2>/dev/null
`,
}}

func lateCrew(t *testing.T, late lateHarness, trooper string) (*crew, *app, string) {
	t.Helper()
	c := stubCrew(t)
	c.inRex(t)
	pi, e := exec.LookPath("pi")
	must(t, e)
	stub := strings.Replace(crewStub, `case "$MISSION_ACTOR"`, late.writes+`case "$MISSION_ACTOR"`, 1)
	must(t, os.WriteFile(filepath.Join(filepath.Dir(pi), late.name), []byte(stub), 0o755))
	t.Setenv("FAKE_CAPTAIN", `mission run S01; exec "$FAKE_TEST_SLEEP" 30`)
	t.Setenv("FAKE_TROOPER", trooper)
	s, h := crewMission(t)
	_, e = s.ledger().Update(h, func(r *mission.Record) error {
		r.Mission.Steps[0].Labels = mission.Labels{"harness": late.name, "model": late.model}
		return nil
	})
	must(t, e)
	return c, s, h
}

func startLate(t *testing.T, late lateHarness) (*crew, *app, string, stubCall, mission.Attempt) {
	t.Helper()
	c, s, h := lateCrew(t, late, `exec "$FAKE_TEST_SLEEP" 30`)
	general(t, s, "start", h)
	trooper := c.waitCalls(t, late.name, 1)[0]
	waitFor(t, "the running trooper's session", func() bool { return latestRun(t, s, h).SessionID != "" })
	return c, s, h, trooper, latestRun(t, s, h)
}

func forEachLate(t *testing.T, run func(*testing.T, lateHarness)) {
	for _, late := range lateHarnesses {
		t.Run(late.name, func(t *testing.T) { run(t, late) })
	}
}

func TestLateSessionIsRecordedWhileTheTrooperRuns(t *testing.T) {
	forEachLate(t, func(t *testing.T, late lateHarness) {
		c, _, _, trooper, a := startLate(t, late)
		if !alive(trooper.PID) || a.Status != mission.AttemptRunning || a.ProcessExited {
			t.Fatalf("the session is recorded before the trooper exits: %+v", a)
		}
		if _, e := os.Stat(a.SessionFile); e != nil {
			t.Fatalf("the run records its transcript: %+v", a)
		}
		if trooper.flag("--model") != late.model || !strings.Contains(strings.Join(trooper.Argv, " "), "S01") {
			t.Fatalf("the trooper starts with its model and briefing: %q", trooper.Argv)
		}
		wantGrant(t, c, late, trooper, a)
		floats, state := c.floats(), c.rexArgs("session.set_layer_state")
		if len(floats) != 1 || len(state) != 1 || state[0]["state"] != "minimized" || state[0]["layer_id"] != floats[0].layer || trooper.Env["REX_BLOCK"] != floats[0].block {
			t.Fatalf("the trooper runs in one minimized float: %+v %+v", floats, state)
		}
	})
}

func TestLateSessionSurvivesStopAndResume(t *testing.T) {
	forEachLate(t, func(t *testing.T, late lateHarness) {
		c, s, h, trooper, before := startLate(t, late)
		general(t, s, "stop", h, "--note", "pause")
		waitFor(t, "the trooper to stop", func() bool { return !alive(trooper.PID) })
		stopped := latestRun(t, s, h)
		if stopped.ID != before.ID || stopped.Status != mission.AttemptStopped || stopped.SessionID != before.SessionID {
			t.Fatalf("stop keeps the claim and session: %+v", stopped)
		}
		wantNoGrant(t)
		t.Setenv("FAKE_CAPTAIN", "")
		general(t, s, "resume", h)
		resumed := c.waitCalls(t, late.name, 2)[1]
		wantLateResume(t, late, resumed, before.SessionID)
		wantGrant(t, c, late, resumed, before)
		waitFor(t, "the resumed process on the record", func() bool {
			a := latestRun(t, s, h)
			return a.PID == resumed.PID && !a.ProcessExited && a.ExitCode == 0
		})
	})
}

func TestLateSessionSurvivesAKilledRun(t *testing.T) {
	forEachLate(t, func(t *testing.T, late lateHarness) {
		c, s, h, trooper, before := startLate(t, late)
		must(t, syscall.Kill(parentOf(t, trooper.PID), syscall.SIGKILL))
		must(t, syscall.Kill(trooper.PID, syscall.SIGKILL))
		waitFor(t, "the trooper to die", func() bool { return !alive(trooper.PID) })
		must(t, s.Beats.Beat(before.ID, time.Now().Add(-2*ledger.LiveWindow)))
		t.Setenv("FAKE_TROOPER", "")
		_, e := generalCLI(t, s, "run", h, "S01", "--as", crewCaptain)
		must(t, e)
		wantLateResume(t, late, c.waitCalls(t, late.name, 2)[1], before.SessionID)
		if after := latestRun(t, s, h); after.ID == before.ID || after.SessionID != before.SessionID {
			t.Fatalf("the next run takes over the same session: %+v", after)
		}
	})
}

func TestAgyGrantGoesWhenItsWindowCloses(t *testing.T) {
	_, _, _, trooper, _ := startLate(t, lateHarnesses[1])
	if len(grantFiles(t)) != 1 {
		t.Fatal("the run has no grant")
	}
	must(t, syscall.Kill(parentOf(t, trooper.PID), syscall.SIGHUP))
	wantNoGrant(t)
	must(t, syscall.Kill(trooper.PID, syscall.SIGKILL))
}

func TestLateTrooperCompletesItsStepHeadless(t *testing.T) {
	forEachLate(t, func(t *testing.T, late lateHarness) {
		_, s, h := lateCrew(t, late, `git commit -q --allow-empty -m "stub work" && printf '%s' `+ledger.ShellQuote(successBrief)+` > "$MISSION_ARTIFACT" && mission complete S01 --brief "$MISSION_ARTIFACT"`)
		t.Setenv("FAKE_CAPTAIN", `mission run S01 --headless`)
		general(t, s, "start", h)
		waitFor(t, "S01 to pass", func() bool { return load(t, s, h).State.Steps["S01"].Status == "passed" })
		wantNoGrant(t)
	})
}

func grantFiles(t *testing.T) []string {
	t.Helper()
	files, e := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".gemini/config/projects/*"))
	must(t, e)
	return files
}

func wantNoGrant(t *testing.T) {
	t.Helper()
	waitFor(t, "the grant to go", func() bool { return len(grantFiles(t)) == 0 })
}

func wantGrant(t *testing.T, c *crew, late lateHarness, call stubCall, a mission.Attempt) {
	t.Helper()
	files := grantFiles(t)
	if !late.grants {
		if len(files) != 0 {
			t.Fatalf("%s needs no grant: %v", late.name, files)
		}
		return
	}
	grants, e := filepath.Glob(filepath.Join(c.logs, late.name+"-"+strconv.Itoa(call.PID)+".grant"))
	must(t, e)
	if len(files) != 1 || len(grants) != 1 || strings.TrimSuffix(filepath.Base(files[0]), ".json") != call.flag("--project") {
		t.Fatalf("one project file, named on the command line: %v %v %q", files, grants, call.Argv)
	}
	raw, e := os.ReadFile(grants[0])
	must(t, e)
	var project struct {
		Grants struct {
			Grants struct {
				Allow []string `json:"allow"`
			} `json:"permissionGrants"`
		} `json:"permissionGrants"`
	}
	must(t, json.Unmarshal(raw, &project))
	var writes []string
	for _, rule := range project.Grants.Grants.Allow {
		if strings.HasPrefix(rule, "write_file(") {
			writes = append(writes, rule)
		} else if !strings.HasPrefix(rule, "command(") || rule == "command(*)" {
			t.Fatalf("unexpected rule %s", rule)
		}
	}
	if want := []string{"write_file(" + a.Cwd + ")", "write_file(" + filepath.Dir(call.Env["MISSION_ARTIFACT"]) + ")"}; !slices.Equal(writes, want) {
		t.Fatalf("writes stay in the worktree and beside the briefing: %q, want %q", writes, want)
	}
}

func wantLateResume(t *testing.T, late lateHarness, call stubCall, session string) {
	t.Helper()
	want := " " + strings.Join(append(append([]string{}, late.resume...), session), " ") + " "
	if !strings.Contains(" "+strings.Join(call.Argv, " ")+" ", want) || call.flag("--model") != late.model {
		t.Fatalf("%s resumes %s: %q", late.name, session, call.Argv)
	}
}

func parentOf(t *testing.T, pid int) int {
	t.Helper()
	out, e := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
	must(t, e)
	ppid, e := strconv.Atoi(strings.TrimSpace(string(out)))
	must(t, e)
	return ppid
}
