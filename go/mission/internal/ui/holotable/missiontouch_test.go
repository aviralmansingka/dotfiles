package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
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
	touch(t, m, tapSteps(cellOf(t, m, "S02 Second half"))...)
	if m.msn.step != 1 || !strings.Contains(screenText(m), "S02 · Second half") {
		t.Fatalf("a tap left step %d selected:\n%s", m.msn.step, screenText(m))
	}
	touch(t, m, tapSteps(cellOf(t, m, "‹"))...)
	if m.msn.open != "" {
		t.Fatal("a tap on ‹ did not go back to the board")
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
	seesAll(t, m, "No missions in vault. a shows every repo.")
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
