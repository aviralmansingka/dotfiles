package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/runs"
	"mission.local/prototype/internal/domain/mission"
)

const openTrooper = "trooper-test-mission-1"

type openDesk struct {
	s         *app
	h         string
	rex       *rexFake
	captainW  string
	captainB  string
	worktree  string
	stepTip   string
	laterTip  string
	trooperAt *mission.Seat
}

func newOpenDesk(t *testing.T) *openDesk {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MISSION_ACTOR", "")
	s, h := fixture(t)
	f := newRexFake()
	f.sessions = []string{"dotfiles"}
	s.Rex = rexAdapter{f}
	d := &openDesk{s: s, h: h, rex: f}
	w, e := f.call("session.new_window", map[string]any{"session_id": "session:dotfiles", "window_label": "captain test-mission"})
	must(t, e)
	d.captainW, d.captainB = text(w["window_id"]), text(w["block_ids"].([]any)[0])
	dir, e := filepath.EvalSymlinks(t.TempDir())
	must(t, e)
	d.worktree = filepath.Join(dir, "mission-test-mission")
	must(t, os.MkdirAll(d.worktree, 0o755))
	gitFixture(t, d.worktree, "init", "-b", "mission/test-mission")
	commit := func(msg string) string {
		gitFixture(t, d.worktree, "-c", "user.name=T", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", msg)
		return gitFixture(t, d.worktree, "rev-parse", "HEAD")
	}
	commit("base")
	gitFixture(t, d.worktree, "switch", "-c", "step/test-mission-S01")
	d.stepTip = commit("S01 work")
	gitFixture(t, d.worktree, "switch", "-c", "step/test-mission-S02")
	d.laterTip = commit("S02 work")
	gitFixture(t, d.worktree, "switch", "step/test-mission-S01")
	l, e := f.call("session.new_layer", map[string]any{"session_id": "session:dotfiles", "window_id": d.captainW, "layout": map[string]any{"block": map[string]any{"label": "test-mission S01 " + openTrooper}}})
	must(t, e)
	d.trooperAt = &mission.Seat{Mux: "rex", Session: "session:dotfiles", Window: d.captainW, Block: text(l["block_ids"].([]any)[0]), Layer: text(l["layer_id"])}
	d.ledger(t, func(r *mission.Record) {
		r.State.Status, r.State.Sortie = mission.StatusRunning, 1
		r.State.Sorties = []mission.Sortie{{Number: 1, Machine: s.Git.Machine(), Seat: &mission.Seat{Mux: "rex", Session: "session:dotfiles", Window: d.captainW, Block: d.captainB}}}
		r.State.Attempts = []mission.Attempt{{ID: "run-1", Step: "S01", Agent: openTrooper, Sortie: 1, Status: mission.AttemptRunning, Machine: s.Git.Machine(), Harness: "claude", Model: "sonnet", SessionID: "sess-1", Cwd: d.worktree, Branch: "step/test-mission-S01", Seat: d.trooperAt, Started: "2026-12-21T10:00:00Z"}}
	})
	f.log = nil
	return d
}

func (d *openDesk) ledger(t *testing.T, fn func(*mission.Record)) {
	t.Helper()
	_, e := d.s.ledger().Update(d.h, func(r *mission.Record) error { fn(r); return nil })
	must(t, e)
}

func (d *openDesk) open(t *testing.T, actor, acting string) runs.AgentView {
	t.Helper()
	v, e := d.s.agents().OpenActor(actor, acting, &mission.Seat{Mux: "rex", Session: "session:dotfiles", Block: d.captainB})
	must(t, e)
	return v
}

func (d *openDesk) finish(t *testing.T) {
	t.Helper()
	d.ledger(t, func(r *mission.Record) {
		r.State.Attempts[0].Status, r.State.Attempts[0].Seat = mission.AttemptSucceeded, nil
	})
}

func TestOpenActorMaximizesALiveTroopersFloat(t *testing.T) {
	d := newOpenDesk(t)
	v := d.open(t, "aviral/"+openTrooper, "aviral")
	if v.Action != runs.ActMaximized || v.Block != d.trooperAt.Block || v.Window != d.captainW || v.Handle != d.h || v.Step != "S01" {
		t.Fatalf("a live trooper is maximized in the captain's tab: %+v", v)
	}
	raised := d.rex.args("session.set_layer_state")
	if len(raised) != 1 || raised[0]["layer_id"] != d.trooperAt.Layer || raised[0]["state"] != "normal" || raised[0]["focus"] != true {
		t.Fatalf("the float is raised with focus: %+v", raised)
	}
	if zoom := d.rex.args("session.zoom_block"); len(zoom) != 1 || zoom[0]["block_id"] != d.trooperAt.Block || zoom[0]["zoom"] != true {
		t.Fatalf("the float's pane fills the tab: %+v", zoom)
	}
	if n := len(d.rex.args("session.new_layer")) + len(d.rex.args("session.new_window")); n != 0 {
		t.Fatalf("a live trooper gets no new pane: %d", n)
	}
}

func TestOpenActorRevivesAFinishedTrooperInPlace(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	v := d.open(t, openTrooper, "aviral")
	if v.Action != runs.ActRevived || v.Worktree != "" || v.Window != d.captainW {
		t.Fatalf("a trooper whose branch is checked out and idle is revived in place: %+v", v)
	}
	layers := d.rex.args("session.new_layer")
	if len(layers) != 1 || layers[0]["window_id"] != d.captainW || layers[0]["focus"] != true {
		t.Fatalf("the revive opens a focused float in the captain's tab: %+v", layers)
	}
	spec := layers[0]["layout"].(map[string]any)["block"].(map[string]any)
	line := text(spec["options"].(map[string]any)["command"].([]any)[3])
	if spec["label"] != runs.ReviveLabel(openTrooper) || !strings.Contains(line, " revive '"+openTrooper+"' --cwd '"+d.worktree+"'") || !strings.Contains(line, "env -u MISSION_ACTOR") {
		t.Fatalf("the float runs mission revive in the trooper's own folder: %s %+v", line, spec)
	}
	if zoom := d.rex.args("session.zoom_block"); len(zoom) != 1 || zoom[0]["block_id"] != v.Block {
		t.Fatalf("the revived pane is maximized: %+v", zoom)
	}
	d.rex.log = nil
	again := d.open(t, openTrooper, "aviral")
	if again.Action != runs.ActMaximized || again.Block != v.Block || len(d.rex.args("session.new_layer")) != 0 {
		t.Fatalf("O again raises the revived pane instead of starting a second copy: %+v", again)
	}
}

func TestOpenActorRevivesInADetachedCopyWhileAnotherStepHoldsTheWorktree(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	gitFixture(t, d.worktree, "switch", "step/test-mission-S02")
	d.ledger(t, func(r *mission.Record) {
		r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: "run-2", Step: "S02", Agent: "trooper-test-mission-2", Status: mission.AttemptRunning, Machine: d.s.Git.Machine(), Cwd: d.worktree, Branch: "step/test-mission-S02", Started: "2026-12-21T11:00:00Z"})
	})
	src := filepath.Join(os.Getenv("HOME"), ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(d.worktree), "sess-1.jsonl")
	must(t, os.MkdirAll(filepath.Dir(src), 0o700))
	must(t, os.WriteFile(src, []byte(`{"session":"sess-1"}`+"\n"), 0o600))
	v := d.open(t, openTrooper, "aviral")
	copyDir := d.worktree + "-S01-revive"
	if v.Action != runs.ActRevived || v.Worktree != copyDir || v.Commit != d.stepTip {
		t.Fatalf("the trooper is revived in a copy at its own step's tip: %+v", v)
	}
	if head := gitFixture(t, copyDir, "rev-parse", "HEAD"); head != d.stepTip {
		t.Fatalf("the copy holds S01's commit, not %s", head)
	}
	if branch := gitFixture(t, d.worktree, "branch", "--show-current"); branch != "step/test-mission-S02" {
		t.Fatalf("the live step's worktree is untouched: %s", branch)
	}
	dst := filepath.Join(os.Getenv("HOME"), ".claude", "projects", strings.NewReplacer("/", "-", ".", "-").Replace(copyDir), "sess-1.jsonl")
	if b, e := os.ReadFile(dst); e != nil || !strings.Contains(string(b), "sess-1") {
		t.Fatalf("claude finds its session in the copy's project folder: %v", e)
	}
	woken, e := d.s.agents().Revival(openTrooper, copyDir)
	must(t, e)
	argv, env := woken.Argv, woken.Env
	if strings.Join(argv[:5], " ") != "claude --model sonnet --resume sess-1" || !strings.Contains(argv[5], "detached copy of S01") {
		t.Fatalf("revive resumes the trooper's claude session and tells it where it is: %q", argv)
	}
	if !strings.Contains(strings.Join(env, " "), "MISSION_ACTOR="+openTrooper) || !strings.Contains(strings.Join(env, " "), "MISSION_RUN= ") {
		t.Fatalf("the revived session speaks as the trooper and holds no run: %q", env)
	}
}

func TestOpenActorRecreatesAClosedProjectSession(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	d.rex.sessions, d.rex.windows, d.rex.floats = nil, map[string][]string{}, nil
	v := d.open(t, openTrooper, "aviral")
	created, windows, layers := d.rex.args("session.create"), d.rex.args("session.new_window"), d.rex.args("session.new_layer")
	if len(created) != 1 || created[0]["label"] != "dotfiles" || len(windows) != 1 || windows[0]["window_label"] != "captain test-mission" {
		t.Fatalf("the project's session and the mission's tab come back: %+v %+v", created, windows)
	}
	if v.Action != runs.ActRevived || len(layers) != 1 || layers[0]["window_id"] != v.Window {
		t.Fatalf("the trooper floats over the mission's tab: %+v %+v", v, layers)
	}
}

func TestOpenActorJudgeRevivesAtTheCommitItVerified(t *testing.T) {
	d := newOpenDesk(t)
	d.ledger(t, func(r *mission.Record) {
		a := &r.State.Attempts[0]
		a.Agent, a.Status, a.Seat, a.Verifying = "judge-test-mission-1", mission.AttemptSucceeded, nil, d.stepTip
	})
	gitFixture(t, d.worktree, "switch", "step/test-mission-S02")
	v := d.open(t, "judge-test-mission-1", "aviral")
	if v.Action != runs.ActRevived || v.Commit != d.stepTip {
		t.Fatalf("a judge is revived at the commit it verified: %+v", v)
	}
}

func TestOpenActorOnlyTheGeneralRevives(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	v := d.open(t, openTrooper, "aviral/captain-test-mission")
	if v.Action != runs.ActUnavailable || !strings.Contains(v.Reason, "only the general revives") || len(d.rex.args("session.new_layer")) != 0 {
		t.Fatalf("a captain acting in holotable may not start an agent: %+v", v)
	}
}

func TestOpenActorElsewhereGivesTheCommandForThatMachine(t *testing.T) {
	d := newOpenDesk(t)
	d.ledger(t, func(r *mission.Record) { r.State.Attempts[0].Machine = "lab" })
	v := d.open(t, openTrooper, "aviral")
	if v.Action != runs.ActRemote || v.Machine != "lab" || v.Command != "ssh lab mission open --actor "+openTrooper || len(d.rex.log) != 0 {
		t.Fatalf("an agent on another machine changes nothing here: %+v %v", v, d.rex.log)
	}
}

func TestOpenActorFocusesALiveCaptainAndOpensAnEndedCaptainsTab(t *testing.T) {
	d := newOpenDesk(t)
	v := d.open(t, "aviral/captain-test-mission", "aviral")
	if v.Action != runs.ActFocused || v.Block != d.captainB {
		t.Fatalf("a live captain is focused: %+v", v)
	}
	d.ledger(t, func(r *mission.Record) { r.State.Status = mission.StatusFailed })
	d.rex.log = nil
	v = d.open(t, "captain-test-mission", "aviral")
	if v.Action != runs.ActTab || v.Window != d.captainW || len(d.rex.args("session.new_window")) != 0 {
		t.Fatalf("an ended captain's existing tab is focused, not resumed: %+v", v)
	}
	d.rex.windows["dotfiles"] = nil
	d.rex.log = nil
	v = d.open(t, "captain-test-mission", "aviral")
	windows := d.rex.args("session.new_window")
	if v.Action != runs.ActTab || len(windows) != 1 || windows[0]["window_label"] != "captain test-mission" || !strings.Contains(v.Command, "mission captain "+d.h+" --sortie 1 --resume") {
		t.Fatalf("with its tab gone, the ended captain gets one that offers the resume command: %+v %+v", v, windows)
	}
	if len(d.rex.args("session.new_layer")) != 0 {
		t.Fatalf("the ended captain itself is not revived")
	}
}

func TestOpenActorSaysWhyForPeopleAndStrangers(t *testing.T) {
	d := newOpenDesk(t)
	for actor, want := range map[string]string{"aviral": "is not an agent", "aviral/trooper-other-9": "no ledger record for trooper-other-9"} {
		v := d.open(t, actor, "aviral")
		if v.Action != runs.ActUnavailable || !strings.Contains(v.Reason, want) {
			t.Fatalf("%s: %+v", actor, v)
		}
	}
	if len(d.rex.log) != 0 {
		t.Fatalf("nothing changes in Rex: %v", d.rex.log)
	}
}

func TestReviveHoldsPresenceWhileTheSessionRunsAndDropsACleanCopy(t *testing.T) {
	d := newOpenDesk(t)
	d.finish(t)
	gitFixture(t, d.worktree, "switch", "step/test-mission-S02")
	d.ledger(t, func(r *mission.Record) {
		r.State.Attempts = append(r.State.Attempts, mission.Attempt{ID: "run-2", Step: "S02", Agent: "trooper-test-mission-2", Status: mission.AttemptRunning, Machine: d.s.Git.Machine(), Cwd: d.worktree, Branch: "step/test-mission-S02", Started: "2026-12-21T11:00:00Z"})
	})
	v := d.open(t, openTrooper, "")
	if v.Worktree == "" {
		t.Fatalf("revive uses a copy: %+v", v)
	}
	bin, out := t.TempDir(), filepath.Join(t.TempDir(), "claude.out")
	stub := "#!/bin/sh\nprintf '%s\\n' \"$PWD\" \"$MISSION_ACTOR\" \"$*\" > " + out + "\nwhile [ ! -f " + out + ".go ]; do sleep 0.05; done\n"
	must(t, os.WriteFile(filepath.Join(bin, "claude"), []byte(stub), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	done := make(chan map[string]any, 1)
	go func() {
		res, e := cmdRevive(Args{Pos: []string{"revive", openTrooper}, Flags: map[string][]string{"cwd": {v.Worktree}}}, d.s)
		if e != nil {
			t.Error(e)
		}
		m, _ := res.(map[string]any)
		done <- m
	}()
	waitFor(t, "the revived session to start", func() bool { _, e := os.Stat(out); return e == nil })
	b, e := openBus(t.Context())
	must(t, e)
	defer b.Close()
	actor := os.Getenv("USER") + "/" + openTrooper
	if live, e := b.Live(t.Context(), actor); e != nil || !live {
		t.Fatalf("the revived trooper holds its presence, so the dispatcher leaves its tags to this pane: %v %v", live, e)
	}
	got, _ := os.ReadFile(out)
	lines := strings.Split(string(got), "\n")
	if lines[0] != v.Worktree || lines[1] != openTrooper || !strings.HasPrefix(lines[2], "--model sonnet --resume sess-1 ") {
		t.Fatalf("claude resumes in the copy as the trooper: %q", lines)
	}
	must(t, os.WriteFile(out+".go", nil, 0o600))
	res := <-done
	if res["removed"] != true {
		t.Fatalf("a clean copy is removed when the session ends: %+v", res)
	}
	if _, e := os.Stat(v.Worktree); !os.IsNotExist(e) {
		t.Fatalf("the copy's folder is gone: %v", e)
	}
	if live, _ := b.Live(t.Context(), actor); live {
		t.Fatal("presence ends with the session")
	}
}
