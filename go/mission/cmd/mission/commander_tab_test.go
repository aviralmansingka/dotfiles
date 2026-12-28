package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	dispatchapp "mission.local/prototype/internal/app/dispatch"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/missions"
)

func newCommanderDesk(t *testing.T) (*openDesk, *dispatchapp.Tabs, *[]string) {
	t.Helper()
	d := newOpenDesk(t)
	first := &[]string{}
	d.s.First = func(session, window string) error { *first = append(*first, session+" "+window); return nil }
	d.s.Dispatches = func() bool { return true }
	d.s.Projects = d.s.Store.Registry.(missions.Projects)
	must(t, d.s.Projects.PutMissionProject(t.Context(), mission.Project{Name: "Mission Control", Repo: "dotfiles", Label: "area:missions"}))
	d.rex.active = d.captainW
	return d, &dispatchapp.Tabs{Chats: d.s.chats(), Seats: d.s.seats(), Commander: d.s.commander()}, first
}

func TestTheCommandersTabComesFirstInItsProjectsSession(t *testing.T) {
	d, tabs, first := newCommanderDesk(t)
	tab, e := tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	_, e = tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	windows := d.rex.args("session.new_window")
	if len(windows) != 1 || windows[0]["session_id"] != "session:dotfiles" || windows[0]["window_label"] != "commander" || len(*first) != 1 {
		t.Fatalf("windows = %+v, moved first = %v", windows, *first)
	}
	if _, line := paneSpec(windows[0]); !strings.Contains(line, " revive commander --cwd ") || !strings.HasSuffix(line, " --project 'dotfiles'") {
		t.Fatalf("the tab runs %s", line)
	}
	if d.rex.active != d.captainW || !strings.HasSuffix(tab.Spool, filepath.Join("commander", "dotfiles")) || !strings.HasSuffix(tab.Session, "commander-dotfiles.jsonl") {
		t.Fatalf("active %s, tab %+v", d.rex.active, tab)
	}
}

func TestAMessageOutsideAMissionGoesToTheCommandersOwnProject(t *testing.T) {
	d, tabs, _ := newCommanderDesk(t)
	tab, e := tabs.Hail("general", "~/dotfiles")
	must(t, e)
	if !strings.HasSuffix(tab.Spool, filepath.Join("commander", "dotfiles")) || len(d.rex.args("session.create")) != 0 {
		t.Fatalf("tab = %+v", tab)
	}
}

func TestEachProjectsChatReachesItsOwnCommander(t *testing.T) {
	_, tabs, _ := newCommanderDesk(t)
	for project, folder := range map[string]string{"Mission Control": "mission%20control", "dotfiles": "dotfiles"} {
		tab, e := tabs.Hail(bus.CommanderChat(project), "/elsewhere")
		must(t, e)
		if !strings.HasSuffix(tab.Spool, filepath.Join("commander", folder)) {
			t.Fatalf("%s reached %+v", project, tab)
		}
	}
}

func TestANewProjectSessionStartsWithItsCommander(t *testing.T) {
	d, _, _ := newCommanderDesk(t)
	d.finish(t)
	d.rex.sessions, d.rex.windows, d.rex.floats = nil, map[string][]string{}, nil
	d.open(t, openTrooper, "aviral")
	if got := strings.Join(d.rex.windows["dotfiles"], ", "); got != "commander, captain test-mission" {
		t.Fatalf("tabs = %s", got)
	}
	d.s.Dispatches = func() bool { return false }
	d.rex.sessions, d.rex.windows, d.rex.floats = nil, map[string][]string{}, nil
	d.open(t, openTrooper, "aviral")
	if got := strings.Join(d.rex.windows["dotfiles"], ", "); got != "captain test-mission" {
		t.Fatalf("a machine that hears no tags opens a commander: %s", got)
	}
}

func TestTheCommanderRunsOneConversationPerProject(t *testing.T) {
	d, _, _ := newCommanderDesk(t)
	home, bin := os.Getenv("HOME"), t.TempDir()
	persona := filepath.Join(home, ".pi/agent/extensions/interactive-subagents/agents/mission-commander.md")
	must(t, os.MkdirAll(filepath.Dir(persona), 0o700))
	must(t, os.WriteFile(persona, []byte("---\nname: x\n---\nYou are Cody."), 0o600))
	must(t, os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" \"$MISSION_ACTOR\" \"$MISSION_SPOOL\" \"$MISSION_PROJECT\" > \"$HOME/pi.out\"\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	_, e := cmdRevive(Args{Pos: []string{"revive", "commander"}, Flags: map[string][]string{"cwd": {d.worktree}, "project": {"Mission Control"}}}, d.s)
	must(t, e)
	b, _ := os.ReadFile(filepath.Join(home, "pi.out"))
	got := strings.Split(string(b), "\n")
	if !strings.HasSuffix(got[1], "/commander-mission%20control.jsonl") || got[2] != "--exclude-tools" || got[3] != "edit,write" || got[5] != "You are Cody." || got[6] != "commander" || !strings.HasSuffix(got[7], "/commander/mission%20control") || got[8] != "Mission Control" {
		t.Fatalf("pi ran with %q", got)
	}
	if info, e := os.Stat(got[7]); e != nil || !info.IsDir() {
		t.Fatalf("the tab has nowhere to pick up messages: %v", e)
	}
}

func TestAShellLeftByARexRestartGivesWayToItsCommander(t *testing.T) {
	d, tabs, _ := newCommanderDesk(t)
	hail := func() {
		t.Helper()
		_, e := tabs.Hail("m/"+d.h, "/elsewhere")
		must(t, e)
	}
	hail()
	d.rex.restart()
	hail()
	hail()
	if n := len(d.rex.args("session.new_window")); n != 2 || len(d.rex.args("block.close")) != 1 {
		t.Fatalf("opened %d commanders, closed %+v", n, d.rex.args("block.close"))
	}
}
