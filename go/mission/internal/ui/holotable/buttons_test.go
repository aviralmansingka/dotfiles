package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/usage"
)

func everyScreen(t *testing.T, w, h int, opts ...Option) *Model {
	t.Helper()
	s, ctx := tempStore(t), context.Background()
	if err := SeedDemo(ctx, s); err != nil {
		t.Fatal(err)
	}
	tasks, err := SeedDemoTasks(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	if err := SeedDemoClones(ctx, s.(usage.Store), clonesNow); err != nil {
		t.Fatal(err)
	}
	pinNow(t, clonesNow)
	decisionFor(t, s, "ready to merge?")
	if _, err := s.Schedule(ctx, bus.ScheduleInput{Author: DemoUser, Channel: "general", Text: "Standup?", At: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	opts = append([]Option{WithTasks(tasks), WithProjects(NewDemoProjects()), WithTickets(NewDemoTickets(clonesNow)), WithClones(s.(usage.Store), DemoRates)}, opts...)
	return open(t, s, DemoUser, w, h, opts...)
}

func buttonsShown(m *Model) string {
	var out []string
	for _, b := range m.barButtons() {
		label := b.label
		if b.main {
			label += "*"
		}
		out = append(out, label)
	}
	return strings.Join(out, " · ")
}

func goTo(t *testing.T, m *Model, place string) {
	t.Helper()
	touch(t, m, tapSteps(16, 1)...)
	if m.actions == nil || m.actions.title != "Go to" {
		t.Fatalf("a tap on the title opened %+v:\n%s", m.actions, frameText(m))
	}
	tapText(t, m, place)
}

func TestEveryPhoneScreenHasItsButtons(t *testing.T) {
	for _, size := range [][2]int{{50, 38}, {40, 24}} {
		k := &fakeKeyboard{}
		m := everyScreen(t, size[0], size[1], WithKeyboard(k))
		for _, c := range []struct{ place, buttons string }{
			{"Inbox", "Done* · Snooze · More"},
			{"Scheduled", "Edit* · Time · More"},
			{"Tasks", "Open S02* · Thread · Filter"},
			{"Clones", "Unfold* · More"},
			{"Tickets", "Open* · Copy link · Finished"},
			{"Projects", "New* · Fold · More"},
		} {
			goTo(t, m, c.place)
			if got := buttonsShown(m); got != c.buttons {
				t.Fatalf("%v %s has %q, want %q:\n%s", size, c.place, got, c.buttons, frameText(m))
			}
			rows := assertFrame(t, m, size[0], size[1])
			at := len(rows) - 1 - m.buttonRows()/2
			for _, b := range m.barButtons() {
				if !strings.Contains(rows[at], b.label) && !strings.Contains(rows[at], "…") {
					t.Fatalf("%v %s does not draw %q at the bottom:\n%s", size, c.place, b.label, frameText(m))
				}
			}
			if strings.Contains(frameText(m), "Open a channel to write") || strings.Contains(frameText(m), "space more") {
				t.Fatalf("%v %s still shows a dead box or a key hint:\n%s", size, c.place, frameText(m))
			}
		}
		if got := k.take(); len(got) > 0 {
			t.Fatalf("moving around asked the keyboard %v", got)
		}
	}
}

func TestTicketAndTaskButtonsByTap(t *testing.T) {
	m := everyScreen(t, 50, 38)
	goTo(t, m, "Tickets")
	tapText(t, m, "Open ")
	if _, ok := m.openTicket(); !ok {
		t.Fatalf("Open left the list:\n%s", frameText(m))
	}
	tapText(t, m, "Back")
	if _, ok := m.openTicket(); ok {
		t.Fatal("Back left the ticket open")
	}
	tapText(t, m, "Finished")
	if !m.tickets.finished || !strings.Contains(buttonsShown(m), "Unfinished") {
		t.Fatalf("Finished did not switch: %s", buttonsShown(m))
	}
	goTo(t, m, "Tasks")
	tapText(t, m, " ready │")
	if taskTabs[m.taskTab] != "ready" {
		t.Fatalf("the tab is %q", taskTabs[m.taskTab])
	}
	for range 6 {
		touch(t, m, tapSteps(m.width-3, 3)...)
	}
	if taskTabs[m.taskTab] != "all" {
		t.Fatalf("› stopped at %q:\n%s", taskTabs[m.taskTab], frameText(m))
	}
	touch(t, m, tapSteps(1, 3)...)
	if m.taskTab == len(taskTabs)-1 {
		t.Fatalf("‹ did not go back:\n%s", frameText(m))
	}
	m.setTab(0)
	m.sync()
	tapText(t, m, "Open S02")
	if !m.threadOpen || m.screen() != screenTaskCard {
		t.Fatalf("Open S02 opened nothing:\n%s", frameText(m))
	}
	if got := buttonsShown(m); got != "Accept C01* · Send C01 back · More" {
		t.Fatalf("the card has %q", got)
	}
	if frame := frameText(m); strings.Contains(frame, "space ") {
		t.Fatalf("the card repeats its keys:\n%s", frame)
	}
	tapText(t, m, "Accept C01")
	if !strings.Contains(m.flash, "demo steps") {
		t.Fatalf("Accept ran nothing: %q\n%s", m.flash, frameText(m))
	}
}

func TestCancelIsNeverTheMainButton(t *testing.T) {
	task := Task{ID: "r/ship/S02", Step: "S02", Title: "Ship", Channel: "m/r/ship", State: TaskReady, Allows: []mission.Action{"cancel"}}
	m, _ := cardOf(t, task, DemoUser)
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 30})
	if got := buttonsShown(m); got != "Cancel mission" {
		t.Fatalf("the card has %q", got)
	}
}

func TestClonesByTap(t *testing.T) {
	m := everyScreen(t, 50, 38)
	goTo(t, m, "Clones")
	first, _ := m.laneRow()
	tapText(t, m, "T02")
	picked, _ := m.laneRow()
	if picked.lane == nil || picked.lane == first.lane || !strings.HasSuffix(picked.lane.actor, "trooper-demo-2") {
		t.Fatalf("a tap picked %+v:\n%s", picked, frameText(m))
	}
	turn := m.clones.turnSel
	tapText(t, m, "‹ Turn")
	tapText(t, m, "‹ Turn")
	if m.clones.turnSel == turn {
		t.Fatal("‹ Turn moved nothing")
	}
	tapText(t, m, "More")
	tapText(t, m, "Today, 7 days")
	if m.screen() != screenClones || !strings.Contains(frameText(m), "now") {
		t.Fatalf("the range did not change:\n%s", frameText(m))
	}
	if got := buttonsShown(m); got != "Open day* · ‹ Day · Day › · Range" {
		t.Fatalf("the days have %q", got)
	}
	x, y := cellOf(t, m, "T01")
	touch(t, m, tapSteps(x+27, y)...)
	if m.clones.gx != 4 || m.gridAgents()[m.clones.gy] != "aviral/trooper-demo-1" {
		t.Fatalf("a tap on a day picked %d, %d:\n%s", m.clones.gx, m.clones.gy, frameText(m))
	}
	tapText(t, m, "Open day")
	if m.screen() != screenClonesDay {
		t.Fatalf("Open day left the days:\n%s", frameText(m))
	}
	touch(t, m, swipeSteps(10, 40, 20, 200*time.Millisecond)...)
	if m.screen() != screenClones {
		t.Fatalf("a swipe right did not go back:\n%s", frameText(m))
	}
}

func TestATicketScrollsToItsEndAboveTheButtons(t *testing.T) {
	m := everyScreen(t, 50, 30)
	goTo(t, m, "Tickets")
	tapText(t, m, "Open ")
	m.tickets.list[0].Text = strings.Repeat("line\n\n", 60) + "the very end"
	m.sync()
	press(m, "G")
	if !strings.Contains(frameText(m), "the very end") {
		t.Fatalf("the ticket stops short:\n%s", frameText(m))
	}
}

func TestButtonsHaveRoundCorners(t *testing.T) {
	for _, c := range []struct {
		term        string
		h           int
		top, bottom string
	}{
		{"xterm-256color", 38, "▟█", "█▛"},
		{"xterm-rex", 38, "\U0001fb41█", "█\U0001fb5d"},
		{"xterm-256color", 24, "▐", "▌"},
		{"xterm-rex", 24, pillCapLeft, pillCapRight},
	} {
		m := everyScreen(t, 50, c.h, WithGraphics(env("TERM", c.term), nil))
		goTo(t, m, "Tickets")
		rows := assertFrame(t, m, 50, c.h)
		top, bottom := rows[len(rows)-m.buttonRows()], strings.TrimSpace(rows[len(rows)-1])
		if !strings.HasPrefix(top, " "+c.top) || !strings.HasSuffix(bottom, c.bottom) {
			t.Fatalf("%s at %d rows: corners are %q and %q", c.term, c.h, top, bottom)
		}
	}
}
