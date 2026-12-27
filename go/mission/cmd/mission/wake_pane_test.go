package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/domain/mission"
)

func (d *openDesk) piSession(t *testing.T, name string) string {
	t.Helper()
	file := filepath.Join(os.Getenv("HOME"), ".pi", "agent", "sessions", "work", name+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(file), 0o700))
	must(t, os.WriteFile(file, []byte(`{"type":"session","version":3,"id":"`+name+`","cwd":"`+d.worktree+`"}`+"\n"), 0o600))
	return file
}

func newPaneDesk(t *testing.T) (*openDesk, *dispatchapp.LedgerCrew) {
	t.Helper()
	d, crew := newWakeDesk(t)
	trooper, captain := d.piSession(t, "pi-1"), d.piSession(t, "pi-captain")
	d.ledger(t, func(r *mission.Record) {
		r.State.Attempts[0].Harness, r.State.Attempts[0].SessionID = "pi", trooper
		r.State.Sorties[0].Session = captain
	})
	d.rex.log, d.rex.active = nil, "window:elsewhere"
	return d, crew
}

func (d *openDesk) wake(t *testing.T, crew *dispatchapp.LedgerCrew, actor string) {
	t.Helper()
	w, found, e := crew.Latest(actor)
	must(t, e)
	if !found {
		t.Fatalf("no record of %s", actor)
	}
	must(t, crew.Wake(actor, w))
}

func paneSpec(call map[string]any) (label, line string) {
	spec := call["layout"].(map[string]any)["block"].(map[string]any)
	return text(spec["label"]), text(spec["options"].(map[string]any)["command"].([]any)[3])
}

func TestATaggedTrooperFloatsMinimizedOverItsMissionsTab(t *testing.T) {
	d, crew := newPaneDesk(t)
	d.wake(t, crew, wokenActor)
	layers := d.rex.args("session.new_layer")
	if len(layers) != 1 || layers[0]["window_id"] != d.captainW || layers[0]["focus"] != false {
		t.Fatalf("layers = %+v", layers)
	}
	label, line := paneSpec(layers[0])
	room := d.worktree + "-S01-revive"
	if label != runs.ReviveLabel(openTrooper) || !strings.HasSuffix(line, " revive '"+openTrooper+"' --cwd '"+room+"' --tagged") {
		t.Fatalf("the float runs %q: %s", label, line)
	}
	if f := d.rex.floats[len(d.rex.floats)-1]; f.state != "minimized" || d.rex.active != "window:elsewhere" {
		t.Fatalf("a tag takes the general's screen: %+v, active %s", f, d.rex.active)
	}
	d.wake(t, crew, wokenActor)
	if n := len(d.rex.args("session.new_layer")); n != 1 {
		t.Fatalf("a second tag opened pane %d", n)
	}
}

func TestATaggedTrooperBringsBackItsMissionsCaptain(t *testing.T) {
	d, crew := newPaneDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Status = mission.StatusSucceeded })
	d.rex.windows["dotfiles"], d.rex.floats = nil, nil
	d.wake(t, crew, wokenActor)
	windows, layers := d.rex.args("session.new_window"), d.rex.args("session.new_layer")
	if len(windows) != 1 || windows[0]["window_label"] != "captain test-mission" || len(layers) != 1 {
		t.Fatalf("windows = %+v, layers = %+v", windows, layers)
	}
	if label, line := paneSpec(windows[0]); label != runs.ReviveLabel("captain-test-mission") || !strings.Contains(line, " revive 'captain-test-mission' --cwd '"+d.worktree+"' --tagged") {
		t.Fatalf("the tab holds %q: %s", label, line)
	}
	if d.rex.active != "window:elsewhere" {
		t.Fatalf("active window = %s", d.rex.active)
	}
}

func TestATaggedCaptainOfAnEndedMissionResumesInItsTab(t *testing.T) {
	d, crew := newPaneDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Status = mission.StatusSucceeded })
	d.rex.windows["dotfiles"], d.rex.floats = nil, nil
	d.wake(t, crew, "aviral/captain-test-mission")
	d.wake(t, crew, "aviral/captain-test-mission")
	if n := len(d.rex.args("session.new_window")) + len(d.rex.args("session.new_split")); n != 1 {
		t.Fatalf("two tags opened %d panes", n)
	}
	v := d.open(t, "captain-test-mission", "aviral")
	if v.Action != runs.ActRevived || len(d.rex.args("session.new_window")) != 1 {
		t.Fatalf("O goes to the same conversation: %+v", v)
	}
}

func TestATaggedCaptainOfAnOpenMissionTakesItsSeatAgain(t *testing.T) {
	for _, status := range []mission.MissionStatus{mission.StatusRunning, mission.StatusWaiting} {
		d, crew := newPaneDesk(t)
		d.ledger(t, func(r *mission.Record) { r.State.Status = status })
		d.rex.windows["dotfiles"], d.rex.floats = nil, nil
		d.wake(t, crew, "aviral/captain-test-mission")
		windows := d.rex.args("session.new_window")
		if len(windows) != 1 {
			t.Fatalf("%s: windows = %+v", status, windows)
		}
		if _, line := paneSpec(windows[0]); !strings.Contains(line, "'captain' '"+d.h+"' '--sortie' '1' '--resume'") {
			t.Fatalf("%s: the captain runs %s", status, line)
		}
	}
}

func TestATaggedCaptainOfAParkedMissionTakesItsSeatAgain(t *testing.T) {
	d, crew := newPaneDesk(t)
	d.ledger(t, func(r *mission.Record) {
		r.State.Status = mission.StatusParked
		r.State.Parked = &mission.Park{Target: "dotfiles/other", Note: "wait for the merge", Actor: "general", At: mission.Now()}
	})
	before := load(t, d.s, d.h)
	d.rex.windows["dotfiles"], d.rex.floats = nil, nil
	d.wake(t, crew, "aviral/captain-test-mission")
	windows := d.rex.args("session.new_window")
	if len(windows) != 1 {
		t.Fatalf("windows = %+v", windows)
	}
	if _, line := paneSpec(windows[0]); !strings.Contains(line, "'captain' '"+d.h+"' '--sortie' '1' '--resume'") {
		t.Fatalf("the captain runs %s", line)
	}
	after := load(t, d.s, d.h)
	if after.State.Status != mission.StatusParked || after.State.Sorties[0].Session != before.State.Sorties[0].Session {
		t.Fatalf("after tag: %s %+v", after.State.Status, after.State.Sorties)
	}
}

func TestARevivedCaptainKeepsItsToolsAndRunsNoStep(t *testing.T) {
	d, _ := newPaneDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Status = mission.StatusSucceeded })
	woken, e := d.s.agents().Revival("captain-test-mission", d.worktree)
	must(t, e)
	argv, env := strings.Join(woken.Argv, " "), strings.Join(woken.Env, "\n")
	if !strings.Contains(argv, "--tools mission,") || !strings.HasSuffix(argv, "pi-captain.jsonl") {
		t.Fatalf("argv = %s", argv)
	}
	if !strings.Contains(env, "MISSION_ACTOR=captain-test-mission\nMISSION_HANDLE=\n") || !strings.Contains(env, "Don't dispatch or retry any step") {
		t.Fatalf("env = %s", env)
	}
}

func TestACopyStaysWhileAnotherRevivedPaneUsesIt(t *testing.T) {
	d, crew := newPaneDesk(t)
	second := d.piSession(t, "pi-judge")
	d.ledger(t, func(r *mission.Record) {
		judge := r.State.Attempts[0]
		judge.ID, judge.Agent, judge.SessionID = "run-3", "judge-test-mission-1", second
		r.State.Attempts = append(r.State.Attempts, judge)
	})
	d.wake(t, crew, wokenActor)
	bin := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\nenv > \"$HOME/pi.env\"\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	room := d.worktree + "-S01-revive"
	revive := func(actor string) map[string]any {
		out, e := cmdRevive(Args{Pos: []string{"revive", actor}, Flags: map[string][]string{"cwd": {room}, "tagged": {"true"}}}, d.s)
		must(t, e)
		return out.(map[string]any)
	}
	if out := revive("judge-test-mission-1"); out["removed"] != nil {
		t.Fatalf("the judge removed the trooper's copy: %+v", out)
	}
	if _, e := os.Stat(room); e != nil {
		t.Fatal(e)
	}
	if env, _ := os.ReadFile(filepath.Join(os.Getenv("HOME"), "pi.env")); !strings.Contains(string(env), "MISSION_QUIET_EXIT=1800\n") {
		t.Fatalf("a tagged pane never closes: %s", env)
	}
	if out := revive(openTrooper); out["removed"] != true {
		t.Fatalf("the last pane leaves a clean copy behind: %+v", out)
	}
}

func TestATagAfterARexRestartReplacesTheShellsItLeft(t *testing.T) {
	d, crew := newPaneDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Status = mission.StatusSucceeded })
	d.rex.windows["dotfiles"], d.rex.floats = nil, nil
	d.wake(t, crew, wokenActor)
	d.rex.restart()
	d.wake(t, crew, wokenActor)
	d.wake(t, crew, wokenActor)
	windows, layers := d.rex.args("session.new_window"), d.rex.args("session.new_layer")
	if len(windows) != 2 || len(layers) != 2 || len(d.rex.windows["dotfiles"]) != 1 || len(d.rex.floats) != 1 {
		t.Fatalf("windows = %+v, floats = %+v", windows, d.rex.floats)
	}
}
