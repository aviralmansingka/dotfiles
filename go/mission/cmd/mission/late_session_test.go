package main

import (
	"os"
	"os/exec"
	"path/filepath"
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
}}

func lateCrew(t *testing.T, late lateHarness, trooper string) (*crew, *app, string) {
	t.Helper()
	c := stubCrew(t)
	c.inRex(t)
	pi, e := exec.LookPath("pi")
	must(t, e)
	stub := "#!/bin/sh\n" + late.writes + strings.TrimPrefix(crewStub, "#!/bin/sh\n")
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
		t.Setenv("FAKE_CAPTAIN", "")
		general(t, s, "resume", h)
		resumed := c.waitCalls(t, late.name, 2)[1]
		wantLateResume(t, late, resumed, before.SessionID)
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

func TestLateTrooperCompletesItsStepHeadless(t *testing.T) {
	forEachLate(t, func(t *testing.T, late lateHarness) {
		_, s, h := lateCrew(t, late, `git commit -q --allow-empty -m "stub work" && printf '%s' `+ledger.ShellQuote(successBrief)+` > "$MISSION_ARTIFACT" && mission complete S01 --brief "$MISSION_ARTIFACT"`)
		t.Setenv("FAKE_CAPTAIN", `mission run S01 --headless`)
		general(t, s, "start", h)
		waitFor(t, "S01 to pass", func() bool { return load(t, s, h).State.Steps["S01"].Status == "passed" })
	})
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
