package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

type manyMissions struct {
	MissionSource
	n int
}

func (s manyMissions) List(context.Context) ([]MissionCard, error) {
	var out []MissionCard
	for i := range s.n {
		out = append(out, MissionCard{Handle: fmt.Sprintf("dotfiles/m%02d", i), Repo: "dotfiles", Title: fmt.Sprintf("Mission %02d", i), Lane: LaneReady, Status: "ready",
			Steps: []MissionStep{{ID: "S01", Title: "First half", Harness: "pi"}, {ID: "S02", Title: "Second half", Harness: "pi"}}})
	}
	return out, nil
}

func TestPhoneTapOpensAMissionAndItsSteps(t *testing.T) {
	m := missionsModel(t, 48, 40, manyMissions{NewDemoMissions(time.Now()), 4})
	x, y := cellOf(t, m, "Mission 02")
	touch(t, m, tapSteps(x, y)...)
	if m.msn.open != "dotfiles/m02" {
		t.Fatalf("a tap opened %q:\n%s", m.msn.open, screenText(m))
	}
	assertFrame(t, m, 48, 40)
	touch(t, m, tapSteps(cellOf(t, m, "▸ 1 step to go"))...)
	touch(t, m, tapSteps(cellOf(t, m, "S02 Second half"))...)
	if m.msn.step != 1 || !strings.Contains(screenText(m), "S02 · Second half") {
		t.Fatalf("a tap left step %d selected:\n%s", m.msn.step, screenText(m))
	}
	touch(t, m, tapSteps(cellOf(t, m, "‹"))...)
	if m.msn.open != "" {
		t.Fatal("a tap on ‹ did not go back to the board")
	}
}

func TestPhoneMissionFinderTaps(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards[0].Title = strings.Repeat("Tracker edits ", 8)
	m := missionsModel(t, 48, 30, src)
	tap := func(text string) { touch(t, m, tapSteps(cellOf(t, m, text))...) }
	tap("⌕")
	assertFrame(t, m, 48, 30)
	seesAll(t, m, "⌕ find mission by ticket or title", "◉ #912 Tracker edits", "◆ #898", "◉ #934", "○ #921", "✓ #857", "◉ MOH-412 mohzi")
	_, y := cellOf(t, m, "◉ #912")
	if !strings.Contains(plain(m)[y], "…") {
		t.Fatal("the finder did not cut the long title")
	}
	tap("every repo")
	press(m, "91")
	seesAll(t, m, "⌕ 91")
	tap("◉ #912")
	if m.msn.open != "dotfiles/tracker-sync" || m.msn.all || m.mode != ModeNormal {
		t.Fatalf("tap after 91:\n%s", screenText(m))
	}
	tap("⌕")
	tap("MOH-412 mohzi")
	if m.msn.open != "mohzi/access-review" || m.msn.all {
		t.Fatalf("tap from a mission:\n%s", screenText(m))
	}
	tap("‹")
	tap("⌕")
	press(m, "zzz")
	tap("no missions match")
	if m.mode != ModeJump || m.msn.open != "" {
		t.Fatal("an empty result acted on the board")
	}
}

func TestMissionFinderTapAfterScrolling(t *testing.T) {
	m := missionsModel(t, 48, 30, manyMissions{NewDemoMissions(time.Now()), 20})
	press(m, "/", "down", "down", "down", "down", "down", "down", "down")
	touch(t, m, tapSteps(cellOf(t, m, "○ Mission 06"))...)
	if m.msn.open != "dotfiles/m06" {
		t.Fatalf("tap on a scrolled row opened %q", m.msn.open)
	}
}

func TestPhoneSwipesOnTheMissionsPage(t *testing.T) {
	m := missionsModel(t, 48, 40, manyMissions{NewDemoMissions(time.Now()), 4})
	touch(t, m, tapSteps(cellOf(t, m, "Mission 01"))...)
	touch(t, m, swipeSteps(10, 30, 20, 200*time.Millisecond)...)
	if m.msn.open != "" || m.focus == PaneSidebar {
		t.Fatalf("a swipe right left %q open, focus %v", m.msn.open, m.focus)
	}
	touch(t, m, swipeSteps(0, 20, 20, 200*time.Millisecond)...)
	if m.focus != PaneSidebar {
		t.Fatal("a swipe from the left edge did not open the drawer")
	}
	touch(t, m, swipeSteps(30, 10, 20, 200*time.Millisecond)...)
	if m.focus == PaneSidebar {
		t.Fatal("a swipe left did not close the drawer")
	}
	touch(t, m, tapSteps(cellOf(t, m, "≡"))...)
	if m.focus != PaneSidebar {
		t.Fatal("a tap on ≡ did not open the drawer")
	}
}

func TestPhoneDragScrollsTheMissions(t *testing.T) {
	m := missionsModel(t, 48, 30, manyMissions{NewDemoMissions(time.Now()), 20})
	if strings.Contains(screenText(m), "Mission 07") {
		t.Fatal("the board already shows the mission to scroll to")
	}
	steps := []touchStep{{time.Second, sgrDown(20, 26)}}
	for y := 25; y >= 6; y-- {
		steps = append(steps, touchStep{30 * time.Millisecond, sgrMove(20, y)})
	}
	touch(t, m, append(steps, touchStep{30 * time.Millisecond, sgrUp(20, 6)})...)
	assertFrame(t, m, 48, 30)
	if m.msn.open != "" || m.msn.sel != "dotfiles/m00" {
		t.Fatalf("dragging opened %q, selected %q", m.msn.open, m.msn.sel)
	}
	touch(t, m, tapSteps(cellOf(t, m, "Mission 07"))...)
	if m.msn.open != "dotfiles/m07" {
		t.Fatalf("a tap after a drag opened %q", m.msn.open)
	}
}

func TestClickSelectsThenOpensAMissionOnAWideScreen(t *testing.T) {
	m := missionsModel(t, 160, 45, NewDemoMissions(time.Now()))
	press(m, "d")
	x, y := cellOf(t, m, "The ledger lives")
	clickAt(m, x, y)
	if m.msn.sel != "dotfiles/bus-cutover" || m.msn.open != "" {
		t.Fatalf("the first click selected %q, opened %q", m.msn.sel, m.msn.open)
	}
	clickAt(m, x, y)
	if m.msn.open != "dotfiles/bus-cutover" {
		t.Fatalf("the second click opened %q", m.msn.open)
	}
}

func TestDoneKeyAndTallyToggleOnlyBoardCards(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		src := NewDemoMissions(time.Now())
		src.cards = []MissionCard{
			{Handle: "dotfiles/ok", Repo: "dotfiles", Title: "Shipped", Lane: LaneDone, Status: "succeeded"},
			{Handle: "dotfiles/drop", Repo: "dotfiles", Title: "Dropped", Lane: LaneDone, Status: "canceled"},
			{Handle: "dotfiles/work", Repo: "dotfiles", Title: "Work", Lane: LaneReady, Status: "ready", Target: "GitHub", Waiting: 1},
			{Handle: "other/old", Repo: "other", Title: "Archived", Lane: LaneDone, Status: "succeeded"},
		}
		m := missionsModel(t, size[0], size[1], src)
		hidden := func(tally string) {
			t.Helper()
			assertFrame(t, m, size[0], size[1])
			seesAll(t, m, tally, "Work")
			if m.phone() {
				seesAll(t, m, strings.Replace(tally, "✓ d", "D", 1))
			} else {
				seesAll(t, m, "d show done")
			}
			for _, text := range []string{"DONE", "Shipped", "Dropped", "Archived"} {
				if strings.Contains(screenText(m), text) {
					t.Fatalf("%v shows %s:\n%s", size, text, screenText(m))
				}
			}
			if m.msn.sel != "dotfiles/work" {
				t.Fatalf("%v selected %q", size, m.msn.sel)
			}
		}
		hidden("✓ done 2")
		press(m, "d")
		seesAll(t, m, "ide done", "DONE", "Shipped", "Dropped", "✓ done 2")
		press(m, "l")
		if m.msn.sel != "dotfiles/ok" {
			t.Fatalf("%v selected %q instead of a done mission", size, m.msn.sel)
		}
		press(m, "d")
		hidden("✓ done 2")
		press(m, " a")
		hidden("✓ done 3")
		x, y := cellOf(t, m, "your call")
		toggle := func() {
			if m.phone() {
				touch(t, m, tapSteps(x, y)...)
			} else {
				clickAt(m, x, y)
			}
		}
		toggle()
		seesAll(t, m, "ide done", "DONE", "Shipped", "Dropped", "Archived")
		toggle()
		hidden("✓ done 3")
	}
}

func TestBoardMovementAndHitsSkipHiddenMissions(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 40}} {
		m := missionsModel(t, size[0], size[1], NewDemoMissions(time.Now()))
		check := func(want string) {
			t.Helper()
			if m.msn.sel != "dotfiles/"+want {
				t.Fatalf("%v selected %s, want %s", size, m.msn.sel, want)
			}
		}
		check("judge-panel")
		press(m, "lj")
		check("rex-tabs")
		press(m, "k")
		check("tracker-sync")
		x, y := cellOf(t, m, "Worktree tabs")
		mouse(m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
		check("rex-tabs")
		press(m, "llj")
		mouse(m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
		check("missions-view")
		press(m, "h")
		check("tracker-sync")
		x, y = cellOf(t, m, "A Missions page")
		if m.phone() {
			touch(t, m, tapSteps(x, y)...)
		} else {
			clickAt(m, x, y)
			check("missions-view")
			clickAt(m, x, y)
		}
		if m.msn.open != "dotfiles/missions-view" {
			t.Fatalf("%v opened %q", size, m.msn.open)
		}
	}
}

func TestTapOnTheHeaderSwitchesBetweenOneRepoAndAll(t *testing.T) {
	m := missionsModel(t, 48, 40, NewDemoMissions(time.Now()))
	m.msn.repo = "mohzi"
	m.keepMissionSel()
	one := len(m.shownMissions())
	touch(t, m, tapSteps(cellOf(t, m, "every repo"))...)
	if !m.msn.all || len(m.shownMissions()) <= one {
		t.Fatalf("a tap still shows %d of %d missions", len(m.shownMissions()), len(m.msn.cards))
	}
	assertFrame(t, m, 48, 40)
	touch(t, m, tapSteps(cellOf(t, m, "only mohzi"))...)
	if m.msn.all || len(m.shownMissions()) != one {
		t.Fatal("a second tap did not go back to one repo")
	}
}

func TestAPhoneShowsWhatAMissionKeyAsks(t *testing.T) {
	m := missionsModel(t, 48, 40, NewDemoMissions(time.Now()))
	r := &fakeTaskRunner{}
	m.taskRunner, m.msn.sel = r, "dotfiles/missions-view"
	press(m, "s")
	seesAll(t, m, "enter starts missions-view", "✓ done 1")
	assertFrame(t, m, 48, 40)
	press(m, "enter")
	if len(r.calls) != 1 {
		t.Fatalf("enter ran %q", r.calls)
	}
}

func TestAPhoneSaysWhenARepoHasNoMissions(t *testing.T) {
	m := missionsModel(t, 48, 40, NewDemoMissions(time.Now()))
	m.msn.repo = "vault"
	seesAll(t, m, "No missions in vault. space a shows every repo.")
}

func TestAPhoneShowsWhyATrackerIsBehind(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards[0].Target, src.cards[0].Waiting = "Linear MTEST", 4
	m := missionsModel(t, 48, 40, src)
	seesAll(t, m, "Linear MTEST is behind by 4 writes")
	src.cards[0].SyncError = "linear: commentCreate: the server refused this comment today"
	m = missionsModel(t, 48, 40, src)
	seesAll(t, m, "Linear MTEST is behind by 4 writes", "the server refused", "today")
	assertFrame(t, m, 48, 40)
}
