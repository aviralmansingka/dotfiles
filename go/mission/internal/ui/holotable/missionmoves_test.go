package holotable

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func gateModel(t *testing.T, w, h int) (*Model, *DemoMissions) {
	t.Helper()
	src := NewDemoMissions(time.Now())
	m := missionsModel(t, w, h, src)
	m.checkpoints, m.actor = src, "aviral"
	return m, src
}

func TestProgressBarDrawsEachStepAndCheckpoint(t *testing.T) {
	m, _ := gateModel(t, 160, 45)
	seesAll(t, m, "▰▰▰▰◇▰▰▱▱◇▱▱ 2/5", "▰▰▰▰▰▰◇▱▱▱ 2/3")
	long := MissionCard{Steps: make([]MissionStep, 40)}
	for i := range 20 {
		long.Steps[i].Status = "passed"
	}
	if got := ansi.Strip(m.progressBar(long, 30)); got != "▰▰▰▰▱▱▱▱ 20/40" {
		t.Fatalf("a long mission's bar reads %q", got)
	}
}

func TestTheBoardAnswersACheckpoint(t *testing.T) {
	m, _ := gateModel(t, 160, 45)
	press(m, "a")
	seesAll(t, m, "Waiting on you", "Approve C01")
	press(m, "y")
	if m.msn.open != "" {
		t.Fatalf("answering opened %q", m.msn.open)
	}
	seesAll(t, m, "✓ C01 approved", "YOUR CALL 0", "RUNNING 3")
	assertFrame(t, m, 160, 45)
}

func TestPhoneAnswersWithoutTyping(t *testing.T) {
	m, _ := gateModel(t, 48, 40)
	touch(t, m, tapSteps(cellOf(t, m, "Answer"))...)
	if m.msn.open != "" || m.msn.sel != "dotfiles/judge-panel" || m.mode != ModeNormal {
		t.Fatalf("Answer opened %q in mode %v", m.msn.open, m.mode)
	}
	touch(t, m, tapSteps(cellOf(t, m, "Approve C01"))...)
	drain(m, m.loadMissions())
	if m.mode != ModeNormal {
		t.Fatalf("approving started typing: mode %v", m.mode)
	}
	seesAll(t, m, "✓ C01 approved", "your call 0")
	assertFrame(t, m, 48, 40)
}

func TestPhoneMissionBar(t *testing.T) {
	m, _ := gateModel(t, 48, 40)
	touch(t, m, tapSteps(cellOf(t, m, "Done 1"))...)
	seesAll(t, m, "Hide done", "✓ DONE")
	touch(t, m, tapSteps(cellOf(t, m, "Hide done"))...)
	touch(t, m, tapSteps(cellOf(t, m, "Judges vote"))...)
	seesAll(t, m, "◆ C01 Is a 1–1 split", "Answer", "Chat", "More")
	touch(t, m, tapSteps(cellOf(t, m, "More"))...)
	if m.actions == nil {
		t.Fatal("More opened no menu")
	}
	press(m, "esc")
	touch(t, m, tapSteps(cellOf(t, m, "S03 Show votes"))...)
	touch(t, m, tapSteps(cellOf(t, m, "tap to change"))...)
	if m.msn.pick == nil {
		t.Fatalf("tapping RUNS ON did not open the model picker:\n%s", screenText(m))
	}
	was := m.msn.pick.harness
	touch(t, m, tapSteps(cellOf(t, m, "›"))...)
	if m.msn.pick.harness != was+1 {
		t.Fatalf("› left harness %d", m.msn.pick.harness)
	}
	touch(t, m, tapSteps(cellOf(t, m, "✕"))...)
	if m.msn.pick != nil {
		t.Fatal("✕ left the picker open")
	}
	assertFrame(t, m, 48, 40)
}

func TestACardGlidesToItsNewLane(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		m, src := gateModel(t, size[0], size[1])
		m.motion.off = false
		m.tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
		if _, err := src.Accept("dotfiles/judge-panel", "C01", "", ""); err != nil {
			t.Fatal(err)
		}
		drain(m, m.loadMissions())
		if len(m.motion.cards) != 1 {
			t.Fatalf("%v: %d cards glide", size, len(m.motion.cards))
		}
		for range 300 {
			assertFrame(t, m, size[0], size[1])
			m.motion.step()
		}
		m.Render()
		if m.motion.moving() || len(m.motion.cards) != 0 {
			t.Fatalf("%v: the card never lands", size)
		}
	}
}

func TestTheBoardShowsTheSelectedMissionsSteps(t *testing.T) {
	m, _ := gateModel(t, 160, 45)
	seesAll(t, m, "S01 Judge seat and prompt")
	press(m, "l")
	seesAll(t, m, "S05 Drive tape: edit an issue")
	clickOn(t, m, "S05 Drive tape: edit an issue")
	if m.msn.open != "dotfiles/tracker-sync" {
		t.Fatalf("a click on the steps opened %q", m.msn.open)
	}
	press(m, "esc")
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
	if strings.Contains(screenText(m), "S05 Drive tape") {
		t.Fatal("a short terminal still shows the steps")
	}
	assertFrame(t, m, 160, 24)
}
