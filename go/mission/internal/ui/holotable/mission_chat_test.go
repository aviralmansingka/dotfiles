package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func TestMissionChatOpensFromBoardAndMission(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		for _, keys := range [][]string{{"c"}, {"space", "c"}} {
			m := missionsModel(t, size[0], size[1], NewDemoMissions(time.Now()))
			c, _, _ := m.selectedCard()
			if c.Handle == "" {
				t.Fatalf("%v: no card selected on the board", size)
			}
			press(m, keys...)
			if m.view.kind != entryChannel || m.view.path != "m/"+c.Handle {
				t.Fatalf("%v %v from the board opened %s, want m/%s", size, keys, m.Location(), c.Handle)
			}
			press(m, "g", "o")
			if m.screen() != screenBoard || m.msn.sel != c.Handle {
				t.Fatalf("%v %v back from the board landed on %s with %q selected", size, keys, screenNames[m.screen()], m.msn.sel)
			}

			open := missionsModel(t, size[0], size[1], NewDemoMissions(time.Now()))
			press(open, "enter")
			c, ok := open.openMission()
			if !ok {
				t.Fatalf("%v: enter did not open a mission", size)
			}
			step := open.msn.step
			press(open, keys...)
			if open.view.kind != entryChannel || open.view.path != "m/"+c.Handle {
				t.Fatalf("%v %v from a mission opened %s, want m/%s", size, keys, open.Location(), c.Handle)
			}
			press(open, "g", "o")
			if open.screen() != screenMission || open.msn.open != c.Handle || open.msn.step != step {
				t.Fatalf("%v %v back from a mission landed on %s, open %q, step %d, want %s step %d",
					size, keys, screenNames[open.screen()], open.msn.open, open.msn.step, c.Handle, step)
			}
		}
	}
}

func helpHasChatKey(m *Model) bool {
	for _, line := range strings.Split(screenText(m), "\n") {
		if !strings.Contains(line, "open the chat") {
			continue
		}
		for _, field := range strings.Fields(line) {
			if field == "c" {
				return true
			}
		}
	}
	return false
}

func TestMissionChatIsInHelpOnBothScreens(t *testing.T) {
	t.Parallel()
	m := missionsModel(t, 140, 45, NewDemoMissions(time.Now()))
	press(m, "?")
	if !helpHasChatKey(m) {
		t.Fatalf("the board help lacks c:\n%s", screenText(m))
	}
	press(m, "esc", "enter", "?")
	if !helpHasChatKey(m) {
		t.Fatalf("the mission help lacks c:\n%s", screenText(m))
	}
}

func TestMissionChatOpensFinishedMissionWhileChannelsHideOthers(t *testing.T) {
	t.Parallel()
	src := NewDemoMissions(time.Now())
	src.cards = []MissionCard{{Handle: "sandbox/succeeded", Repo: "sandbox", Title: "Last one", Lane: LaneDone, Status: "succeeded"}}
	m := finishedSidebar(t, 160, WithMissions(src), WithMissionRepo("sandbox"))
	press(m, "gm")
	if m.screen() != screenBoard {
		t.Fatalf("gm leads to %s", screenNames[m.screen()])
	}
	press(m, "d", "c")
	if m.view.kind != entryChannel || m.view.path != "m/sandbox/succeeded" {
		t.Fatalf("c opened %s", m.Location())
	}
	wantSandbox(t, m, "sandbox|# failed|# running|# stopped|2 finished|# succeeded")
}

func TestMissionChatOpensEmptyChannelAndPosts(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	if err := SeedDemo(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	src := NewDemoMissions(time.Now())
	var card MissionCard
	for _, c := range src.cards {
		if c.Handle == "dotfiles/missions-view" {
			card = c
		}
	}
	src.cards = []MissionCard{card}
	m := open(t, s, DemoUser, 160, 45, WithMissions(src), WithMissionRepo("dotfiles"))
	press(m, "gm", "c")
	const path = "m/dotfiles/missions-view"
	if m.view.kind != entryChannel || m.view.path != path {
		t.Fatalf("c opened %s, want %s", m.Location(), path)
	}
	if len(m.items) != 0 {
		t.Fatalf("the new channel already has %d messages", len(m.items))
	}
	press(m, "i", "hello from the mission", "enter")
	if got := last(t, s, bus.ReadFilter{Channel: path}).Text; got != "hello from the mission" {
		t.Fatalf("posted %q", got)
	}
}

func TestMissionChatOnEmptyBoardSaysWhy(t *testing.T) {
	t.Parallel()
	src := NewDemoMissions(time.Now())
	src.cards = nil
	m := missionsModel(t, 160, 45, src)
	press(m, "c")
	if m.screen() != screenBoard || m.view.kind != entryMissions {
		t.Fatalf("c on an empty board opened %s", m.Location())
	}
	if !strings.Contains(m.flash, "no mission selected") {
		t.Fatalf("c on an empty board said %q", m.flash)
	}
}
