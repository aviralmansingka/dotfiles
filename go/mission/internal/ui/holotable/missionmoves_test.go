package holotable

import (
	"image/color"
	"slices"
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
	seesAll(t, m, "●━━●━━◇━━◉┄┄○┄┄◇┄┄○ 2/5", "●━━●━━◇┄┄○ 2/3")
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
	touch(t, m, tapSteps(cellOf(t, m, "Approve"))...)
	if m.msn.open != "" || m.actions != nil {
		t.Fatalf("Approve opened %q", m.msn.open)
	}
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
	seesAll(t, m, "Hide done")
	touch(t, m, tapSteps(cellOf(t, m, "Hide done"))...)
	touch(t, m, tapSteps(cellOf(t, m, "Judges vote"))...)
	seesAll(t, m, "◆ C01 Is a 1–1 split", "Approve", "Changes", "More")
	touch(t, m, tapSteps(cellOf(t, m, "More"))...)
	if m.actions == nil {
		t.Fatal("More opened no menu")
	}
	press(m, "esc")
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

func judgePanel(cards []MissionCard) MissionCard {
	return cards[slices.IndexFunc(cards, func(c MissionCard) bool { return c.Handle == "dotfiles/judge-panel" })]
}

func TestTheCardsButtonsAnswer(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		m, src := gateModel(t, size[0], size[1])
		x, y := cellOf(t, m, "Changes")
		if m.phone() {
			touch(t, m, tapSteps(x, y)...)
		} else {
			clickOn(t, m, "Changes")
		}
		if m.msn.open != "" || m.mode != ModeLabel {
			t.Fatalf("%v: Changes opened %q in mode %v", size, m.msn.open, m.mode)
		}
		assertFrame(t, m, size[0], size[1])
		if m.phone() {
			continue
		}
		m, src = gateModel(t, size[0], size[1])
		clickOn(t, m, "Approve")
		drain(m, m.loadMissions())
		cards, _ := src.List(t.Context())
		if _, waits := pendingGate(judgePanel(cards)); waits {
			t.Fatalf("%v: Approve left the question open", size)
		}
		seesAll(t, m, "YOUR CALL 0")
	}
}

func TestTheTimelineShowsTriesAndWaits(t *testing.T) {
	m, _ := gateModel(t, 160, 45)
	row := func(needle string) string {
		t.Helper()
		rows := strings.Split(ansi.Strip(m.Render()), "\n")
		for _, r := range slices.Backward(rows) {
			if strings.Contains(r, needle) {
				return r
			}
		}
		t.Fatalf("no row has %q:\n%s", needle, screenText(m))
		return ""
	}
	seesAll(t, m, "now")
	if r := row("C01 waiting on you"); !strings.Contains(r, "░") {
		t.Fatalf("the wait is not drawn: %q", r)
	}
	if r := row("S03 Show votes"); strings.Contains(r, "▇") || !strings.Contains(r, "┄") {
		t.Fatalf("a step to come reads %q", r)
	}
	press(m, "l")
	row("S03 Apply the edit")
	raw := ""
	for _, r := range strings.Split(m.Render(), "\n") {
		if strings.Contains(ansi.Strip(r), "S03 Apply the edit") {
			raw = r
		}
	}
	for _, tone := range []color.Color{m.pal.alert, m.pal.stateClaimed} {
		if !strings.Contains(raw, "\x1b["+fgParams(tone)+"m▇") {
			t.Fatalf("a failed try and a live one look the same: %q", raw)
		}
	}
}

func TestWhatAnAgentDoesTypesIn(t *testing.T) {
	m, src := gateModel(t, 160, 45)
	m.motion.off = false
	m.tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
	seesAll(t, m, "› Reading tabs.go")
	src.edit("dotfiles/rex-tabs", "S02", func(s *MissionStep) { s.Doing = "Editing tabs_test.go" })
	drain(m, m.loadMissions())
	m.Render()
	for range 8 {
		m.Update(frameMsg{})
	}
	if screen := screenText(m); strings.Contains(screen, "› Editing tabs_test.go") || !strings.Contains(screen, "› Edit") {
		t.Fatalf("the line did not type in:\n%s", screen)
	}
	for range 300 {
		m.Update(frameMsg{})
	}
	seesAll(t, m, "› Editing tabs_test.go")
}

func TestPhoneMissionPutsTheRunningStepFirst(t *testing.T) {
	m, _ := gateModel(t, 48, 40)
	touch(t, m, tapSteps(cellOf(t, m, "Tracker edits"))...)
	seesAll(t, m, "▸ 2 steps done", "S03 · Apply the edit", "try 2 of 3", "VERIFIERS", "▸ 2 steps to go, 1 question for you")
	touch(t, m, tapSteps(cellOf(t, m, "▸ 2 steps done"))...)
	seesAll(t, m, "▾ 2 steps done")
	touch(t, m, tapSteps(cellOf(t, m, "S01 "))...)
	if m.msn.step != 0 {
		t.Fatalf("a tap chose step %d", m.msn.step)
	}
	touch(t, m, tapSteps(cellOf(t, m, "▾ 2 steps done"))...)
	if m.msn.step != 2 {
		t.Fatalf("closing the finished steps left step %d chosen", m.msn.step)
	}
	assertFrame(t, m, 48, 40)
}

func TestACardLightsUpThenGlidesToItsNewLane(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		m, src := gateModel(t, size[0], size[1])
		m.motion.off = false
		m.tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { return nil }
		if _, err := src.Accept("dotfiles/judge-panel", "C01", "", ""); err != nil {
			t.Fatal(err)
		}
		drain(m, m.loadMissions())
		if len(m.motion.cards) != 1 {
			t.Fatalf("%v: %d cards light up", size, len(m.motion.cards))
		}
		if c := judgePanel(m.msn.cards); c.Lane != LaneCall {
			t.Fatalf("%v: the card left before it lit up", size)
		}
		drain(m, m.loadMissions())
		for range 400 {
			assertFrame(t, m, size[0], size[1])
			m.Update(frameMsg{})
		}
		if c := judgePanel(m.msn.cards); c.Lane != LaneRunning {
			t.Fatalf("%v: the card stayed in %s", size, c.Lane)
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
