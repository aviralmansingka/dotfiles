package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	d.s.Rename, d.s.Settle = d.rex.rename, 200*time.Millisecond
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

func TestAProgramInTheShellARexRestartLeftIsNotTheCommander(t *testing.T) {
	for name, c := range map[string]struct{ shell, program string }{
		"a login shell":         {"-zsh", "pi"},
		"a shell by its path":   {"/usr/bin/zsh", "pi"},
		"an idle shell by path": {"/usr/bin/zsh", ""},
		"no shell at all":       {"/usr/bin/nvim", ""},
	} {
		t.Run(name, func(t *testing.T) {
			d, tabs, _ := newCommanderDesk(t)
			hail := func() {
				t.Helper()
				_, e := tabs.Hail("m/"+d.h, "/elsewhere")
				must(t, e)
			}
			hail()
			theirs := d.rex.labels["commander"]
			d.rex.argv0, d.rex.inUse = map[string]string{theirs: c.shell}, map[string]string{theirs: c.program}
			hail()
			cody := d.rex.labels["commander"]
			hail()
			if windows := d.rex.args("session.new_window"); len(windows) != 2 || cody == theirs || d.rex.labels["shell"] != theirs {
				t.Fatalf("windows = %+v, labels = %+v", windows, d.rex.labels)
			}
			if closed, split := d.rex.args("block.close"), d.rex.args("session.new_split"); len(closed) != 0 || len(split) != 0 {
				t.Fatalf("a tab in use was touched: closed %+v, split %+v", closed, split)
			}
			if got := strings.Join(d.rex.windows["dotfiles"], ", "); !strings.Contains(got, "shell") || strings.Count(got, "commander") != 1 {
				t.Fatalf("tabs = %s", got)
			}
		})
	}
}

func TestACommanderStillStartingKeepsHisTab(t *testing.T) {
	d, tabs, _ := newCommanderDesk(t)
	_, e := tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	d.rex.argv0 = map[string]string{d.rex.labels["commander"]: "/bin/zsh"}
	d.rex.asked = func(n int) {
		if n == 3 {
			d.rex.argv0 = nil
		}
	}
	_, e = tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	if n := len(d.rex.args("session.new_window")); n != 1 || d.rex.argv0 != nil {
		t.Fatalf("opened %d commanders", n)
	}
}

func TestACommanderStartedByHandInAShellKeepsItsMessages(t *testing.T) {
	d, tabs, _ := newCommanderDesk(t)
	tab, e := tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	d.rex.restart()
	d.rex.inUse = map[string]string{d.rex.labels["commander"]: "mission"}
	bin := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\ntouch \"$MISSION_SPOOL/up\"\nwhile [ ! -e \"$MISSION_SPOOL/bye\" ]; do sleep 0.02; done\n"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	left := make(chan error, 1)
	go func() {
		_, e := cmdRevive(Args{Pos: []string{"revive", "commander"}, Flags: map[string][]string{"cwd": {d.worktree}, "project": {"dotfiles"}}}, d.s)
		left <- e
	}()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, e := os.Stat(filepath.Join(tab.Spool, "up")); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the commander never started")
		}
	}
	_, e = tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	if n := len(d.rex.args("session.new_window")); n != 1 {
		t.Fatalf("opened %d commanders beside the one started by hand", n)
	}
	must(t, os.WriteFile(filepath.Join(tab.Spool, "bye"), nil, 0o600))
	must(t, <-left)
	_, e = tabs.Hail("m/"+d.h, "/elsewhere")
	must(t, e)
	if n := len(d.rex.args("session.new_window")); n != 2 {
		t.Fatalf("nobody took over after the commander left: %d windows", n)
	}
}
