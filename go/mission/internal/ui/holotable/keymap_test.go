package holotable

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func allScreens() []screenID {
	var out []screenID
	for s := screenSidebar; s <= screenProjects; s++ {
		out = append(out, s)
	}
	return out
}

func TestEachScreenHasAFewKeysOfItsOwn(t *testing.T) {
	t.Parallel()
	for _, s := range allScreens() {
		if screenNames[s] == "" {
			t.Fatalf("screen %d has no name", s)
		}
		own := 0
		seen := map[string]bool{}
		for _, b := range screenKeys[s] {
			for _, k := range b.Keys() {
				if seen[k] {
					t.Fatalf("%s binds %q twice", screenNames[s], k)
				}
				seen[k] = true
				if got := resolve(s, keyMsgs(k)[0]); got != b.action {
					t.Fatalf("%s: %q resolves to %d, want %d", screenNames[s], k, got, b.action)
				}
			}
			shared := slices.ContainsFunc(sharedKeys, func(o Binding) bool { return o.action == b.action })
			if b.listed() && !shared {
				own++
			}
		}
		most := 5
		if s == screenMission || s == screenBoard {
			most = 6
		}
		if own > most {
			t.Fatalf("%s has %d keys of its own; move the rarer ones into its menu", screenNames[s], own)
		}
		for _, b := range sharedKeys {
			if got := resolve(s, keyMsgs(b.Keys()[0])[0]); got != b.action {
				t.Fatalf("%s: the shared key %q does something else", screenNames[s], b.Keys()[0])
			}
		}
	}
}

func screensToVisit(t *testing.T, w, h int) map[screenID]*Model {
	missions := func(script ...string) *Model {
		m := missionsModel(t, w, h, NewDemoMissions(time.Now()))
		press(m, script...)
		return m
	}
	chat := func(script ...string) *Model {
		m := seeded(t, w, h, WithMissions(NewDemoMissions(time.Now())), WithTasks(NewDemoTasks(time.Now(), nil)), WithProjects(NewDemoProjects()))
		press(m, script...)
		return m
	}
	return map[screenID]*Model{
		screenChannel:  chat(),
		screenThread:   chat("enter"),
		screenInbox:    chat("gi"),
		screenTags:     chat("g@"),
		screenTasks:    chat("gt"),
		screenTaskCard: chat("gt", "enter"),
		screenProjects: chat("gp"),
		screenBoard:    missions(),
		screenTickets:  ticketsModel(t, w, h),
		screenMission:  missions("enter"),
		screenEdits:    missions("enter", "e"),
		screenComms:    commsFixture(t).open(t, w, h),
		screenNotes: func() *Model {
			world := commsFixture(t)
			world.keep(t)
			m := world.open(t, w, h)
			press(m, " ", "n")
			return m
		}(),
		screenCommsMission: func() *Model {
			m := commsFixture(t).open(t, w, h)
			drain(m, m.openCommsMission("shop/login"))
			return m
		}(),
	}
}

func TestHelpListsOnlyTheKeysOfItsScreen(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{140, 45}, {80, 24}, {48, 40}} {
		for s, m := range screensToVisit(t, size[0], size[1]) {
			if m.screen() != s {
				t.Fatalf("%v: opened %s, want %s", size, screenNames[m.screen()], screenNames[s])
			}
			seen := helpSeen(t, m)
			for _, g := range helpGroups(s) {
				if !strings.Contains(seen, g.name) {
					t.Fatalf("%v %s: help lacks the group %q:\n%s", size, screenNames[s], g.name, seen)
				}
				for _, b := range g.rows {
					if !strings.Contains(seen, b.Help().Key) || !strings.Contains(seen, strings.Fields(b.Help().Desc)[0]) {
						t.Fatalf("%v %s: help lacks %q %q:\n%s", size, screenNames[s], b.Help().Key, b.Help().Desc, seen)
					}
				}
			}
			press(m, "tab")
			if m.screen() != s || !m.help {
				t.Fatal("a key acted behind the help")
			}
			press(m, "gg")
			if m.helpOff != 0 {
				t.Fatal("gg does not go to the top of the help")
			}
			press(m, "esc")
			if m.help || m.screen() != s {
				t.Fatal("esc does not only close the help")
			}
		}
	}
	missions := missionsModel(t, 140, 45, NewDemoMissions(time.Now()))
	press(missions, "?")
	for _, chat := range []string{"write", "reply", "unread", "snooze", "/label"} {
		if strings.Contains(screenText(missions), chat) {
			t.Fatalf("the Missions help shows the chat key %q:\n%s", chat, screenText(missions))
		}
	}
}

func TestKeysOfOtherScreensDoNothing(t *testing.T) {
	t.Parallel()
	letters := strings.Split("abcdefhilmnopqrstuvwxyzABCDEFHIJKLMNOPQRSTUVWXYZ1234567890+-[].", "")
	leases := regexp.MustCompile(`\d+:\d\d left`)
	still := func(m *Model) string { return leases.ReplaceAllString(screenText(m), "lease") }
	for s := range screensToVisit(t, 140, 45) {
		m := screensToVisit(t, 140, 45)[s]
		before := still(m)
		for _, k := range letters {
			if resolve(s, keyMsgs(k)[0]) != actNone {
				continue
			}
			if quit := press(m, k); quit || m.mode != ModeNormal || m.actions != nil || still(m) != before {
				t.Fatalf("%s: %q is not one of its keys but did something:\n%s", screenNames[s], k, screenText(m))
			}
		}
	}
}

func TestGoLeavesEveryScreen(t *testing.T) {
	t.Parallel()
	for s, m := range screensToVisit(t, 140, 45) {
		press(m, "gt")
		if m.screen() != screenTasks && s != screenTaskCard {
			t.Fatalf("gt from %s leads to %s", screenNames[s], screenNames[m.screen()])
		}
		press(m, "gl")
		if m.view.kind != entryClones {
			t.Fatalf("gl after %s leads to %s", screenNames[s], m.Location())
		}
	}
	m := missionsModel(t, 140, 45, NewDemoMissions(time.Now()))
	press(m, "gi", "gm", "go")
	if m.view.kind != entryInbox {
		t.Fatalf("back from Missions leads to %s", m.Location())
	}
}

func TestEscGoesBackOneLevelAndNeverQuits(t *testing.T) {
	t.Parallel()
	m := missionsModel(t, 140, 45, NewDemoMissions(time.Now()))
	press(m, "enter", "e")
	for _, want := range []screenID{screenMission, screenBoard, screenBoard} {
		if press(m, "esc") || m.screen() != want {
			t.Fatalf("esc leads to %s, want %s", screenNames[m.screen()], screenNames[want])
		}
	}
	if !strings.Contains(m.flash, "ctrl+c quits") {
		t.Fatalf("esc at the top does not say how to leave: %q", m.flash)
	}
	if !press(m, "ctrl+c") {
		t.Fatal("ctrl+c does not quit")
	}
}

func TestMenuRunsByLetterArrowsAndTap(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{140, 45}, {140, 12}, {48, 40}} {
		for s, m := range screensToVisit(t, size[0], size[1]) {
			press(m, "space")
			if m.actions == nil {
				continue
			}
			keys := map[string]bool{}
			for _, it := range m.actions.items {
				if it.key == "" || it.key == "j" || it.key == "k" || keys[it.key] {
					t.Fatalf("%s: the menu row %q has no letter of its own: %q", screenNames[s], it.label, it.key)
				}
				keys[it.key] = true
			}
			for range m.actions.items {
				assertFrame(t, m, size[0], size[1])
				if label := m.actions.items[m.actions.sel].label; !strings.Contains(screenText(m), label) {
					t.Fatalf("%v %s: the selected row %q is off screen:\n%s", size, screenNames[s], label, screenText(m))
				}
				press(m, "j")
			}
			press(m, "esc")
			if m.actions != nil {
				t.Fatal("esc does not close the menu")
			}
		}
	}
	m := missionsModel(t, 140, 45, NewDemoMissions(time.Now()))
	press(m, "space", "d")
	if !m.msn.showDone || m.actions != nil {
		t.Fatal("space d does not show finished missions")
	}
	press(m, "space")
	at := slices.IndexFunc(m.actions.items, func(it sheetItem) bool { return it.key == "d" })
	press(m, strings.Repeat("j", at), "enter")
	if m.msn.showDone {
		t.Fatal("enter does not run the selected row")
	}
}

func TestAnswerInAMissionOffersItsCheckpoint(t *testing.T) {
	t.Parallel()
	fake := &fakeCheckpoints{}
	m := seeded(t, 140, 45, WithMissions(NewDemoMissions(time.Now())), WithCheckpoints(fake))
	fake.store = m.store
	press(m, "gm")
	c, _, _ := m.selectedCard()
	if len(c.Gates) == 0 || c.Gates[0].Status != "pending" {
		t.Fatalf("the demo's first mission waits on no checkpoint: %+v", c)
	}
	press(m, "enter", "a", "a")
	if m.mode != ModeLabel || m.deciding == nil || m.deciding.handle != c.Handle || !m.deciding.accept {
		t.Fatalf("a a does not approve %s: %+v", c.Handle, m.deciding)
	}
	assertFrame(t, m, 140, 45)
	if !strings.Contains(screenText(m), "approve "+c.Gates[0].ID) {
		t.Fatalf("the approval note is not drawn:\n%s", screenText(m))
	}
	press(m, "ok", "enter")
	if len(fake.calls) != 1 || fake.calls[0].checkpoint != c.Gates[0].ID || fake.calls[0].note != "ok" {
		t.Fatalf("decided %+v", fake.calls)
	}
}
