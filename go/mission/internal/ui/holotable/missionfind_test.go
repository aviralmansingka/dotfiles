package holotable

import (
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ui/frametest"
)

func TestMissionFinderOpensEveryLoadedMission(t *testing.T) {
	for _, w := range []int{160, 40} {
		m := missionsModel(t, w, 35, NewDemoMissions(time.Now()))
		for _, page := range []bool{false, true} {
			for _, tc := range []struct{ query, title string }{
				{"912", "Tracker edits flow back to the bus"},
				{"#912", "Tracker edits flow back to the bus"},
				{"trkedit", "Tracker edits flow back to the bus"},
				{"MOH-412", "Quarterly access review"},
				{"857", "The ledger lives on the bus"},
			} {
				if page {
					press(m, "enter")
				}
				if !page && !m.phone() {
					seesAll(t, m, "/ find")
				}
				press(m, "/")
				if m.jump == nil || len(m.jump.shown) != len(m.msn.cards) {
					t.Fatalf("empty finder does not list every mission:\n%s", screenText(m))
				}
				assertFrame(t, m, w, 35)
				seesAll(t, m, "◉ #912 Tracker edits", "✓ #857 The ledger", "◉ MOH-412 mohzi Quarterly")
				press(m, tc.query)
				if got := shownLabels(m); len(got) != 1 || !strings.Contains(got[0], tc.title) {
					t.Fatalf("%q from page=%v: got %v", tc.query, page, got)
				}
				press(m, "enter")
				c, ok := m.openMission()
				if !ok || c.Title != tc.title || m.mode != ModeNormal || m.msn.all || m.msn.showDone {
					t.Fatalf("%q from page=%v opened %q:\n%s", tc.query, page, c.Title, screenText(m))
				}
				if m.phone() {
					seesAll(t, m, "‹", c.Ticket)
				} else {
					seesAll(t, m, c.Handle)
				}
				press(m, "esc")
			}
		}
	}
}

func TestMissionFinderOwnsKeysUntilEscape(t *testing.T) {
	m, runner := lifeModel(t, NewDemoMissions(time.Now()), "dotfiles/missions-view")
	press(m, " ad")
	for _, page := range []bool{false, true} {
		if page {
			press(m, "enter", "j")
		}
		offset := 3
		m.msn.free = &offset
		before := m.msn
		press(m, "/", "down")
		if press(m, "sXqjk", "enter") || m.mode != ModeJump || m.filter.Value() != "sXqjk" || len(m.jump.shown) != 0 {
			t.Fatalf("finder did not keep the query:\n%s", screenText(m))
		}
		seesAll(t, m, "no missions match", "sXqjk")
		press(m, "esc")
		if m.mode != ModeNormal || m.jump != nil || len(runner.calls) != 0 || m.msn.note != nil ||
			m.msn.sel != before.sel || m.msn.all != before.all || m.msn.showDone != before.showDone ||
			m.msn.open != before.open || m.msn.step != before.step || m.msn.free != before.free {
			t.Fatalf("escape changed the mission or ran %v:\n%s", runner.calls, screenText(m))
		}
	}
}

func TestMissionFinderCutsNoCard(t *testing.T) {
	for _, w := range []int{160, 48, 40} {
		for h := 20; h < 50; h++ {
			m := missionsModel(t, w, h, manyMissions{NewDemoMissions(time.Now()), 20})
			for _, page := range []bool{false, true} {
				if page {
					press(m, "enter")
				}
				press(m, "/")
				for _, b := range frametest.BorderBreaks(screenText(m)) {
					t.Errorf("%dx%d page=%v: %s", w, h, page, b)
				}
				press(m, "esc")
			}
		}
	}
}

func TestMissionFinderRanksAndMoves(t *testing.T) {
	src := NewDemoMissions(time.Now())
	m := missionsModel(t, 160, 35, src)
	press(m, "/BuS")
	if got := shownLabels(m); len(got) != 2 || !strings.HasPrefix(got[m.jump.sel], "#857 ") {
		t.Fatalf("best title match not selected: %v", got)
	}
	for _, key := range []string{"down", "up", "ctrl+n", "ctrl+p", "tab"} {
		before := m.jump.sel
		press(m, key)
		if m.jump.sel == before {
			t.Fatalf("%s did not move the selection", key)
		}
	}
	src.cards[0].Title = "Updated bus title"
	drain(m, m.loadMissions())
	press(m, "enter")
	seesAll(t, m, "Updated bus title", "dotfiles/tracker-sync")
}

func TestTheHelpHidesTheFinder(t *testing.T) {
	m := missionsModel(t, 160, 45, NewDemoMissions(time.Now()))
	press(m, "?", "/")
	body, _ := m.helpBody()
	if !m.help || m.jump != nil || !strings.Contains(strings.Join(body, "\n"), "find a mission by ticket or title") {
		t.Fatal("help does not show the finder or lets / through")
	}
}

func TestTheChannelListsMenuWatchesTheChannel(t *testing.T) {
	m := missionsModel(t, 160, 45, NewDemoMissions(time.Now()))
	press(m, "gc")
	if m.view.kind != entryChannel {
		t.Fatal("gc did not select a channel")
	}
	before := m.side[m.sideCur].followed
	press(m, " f")
	if m.side[m.sideCur].followed == before {
		t.Fatal("space f did not toggle the channel watch")
	}
	press(m, " f")
	if m.side[m.sideCur].followed != before {
		t.Fatal("space f did not restore the channel watch")
	}
}
