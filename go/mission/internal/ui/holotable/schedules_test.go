package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

var schedNow = time.Date(2026, 12, 16, 14, 5, 0, 0, time.Local)

func pending(t *testing.T, s bus.Store) map[string]bus.Schedule {
	t.Helper()
	list, err := s.Schedules(context.Background(), bus.ScheduleFilter{Author: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bus.Schedule{}
	for _, sch := range list {
		out[sch.Text] = sch
	}
	return out
}

func schedule(t *testing.T, s bus.Store, author, text string, in time.Duration) bus.Schedule {
	t.Helper()
	sch, err := s.Schedule(context.Background(), bus.ScheduleInput{Author: author, Channel: "general", Text: text, At: schedNow.Add(in)})
	if err != nil {
		t.Fatal(err)
	}
	return sch
}

func TestLaterSchedulesFromTheComposer(t *testing.T) {
	pinNow(t, schedNow)
	m, s, root, _ := reviseFixture(t, 120, 32)
	press(m, "i", "/later 30m stand up", "enter", "i", "/later 17:00 ship it", "enter", "i", "/later tomorrow 9:00 retro notes", "enter")
	got := pending(t, s)
	for text, at := range map[string]time.Time{
		"stand up":    schedNow.Add(30 * time.Minute),
		"ship it":     time.Date(2026, 12, 16, 17, 0, 0, 0, time.Local),
		"retro notes": time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local),
	} {
		if sch := got[text]; sch.Channel != "general" || sch.Re != 0 || sch.NextAt == nil || !sch.NextAt.Equal(at) {
			t.Fatalf("%q scheduled as %+v, want #general at %v", text, sch, at)
		}
	}
	frame := frameText(m)
	if m.composer.Value() != "" || !strings.HasPrefix(m.flash, "scheduled s3 for ") {
		t.Fatalf("composer %q, flash %q", m.composer.Value(), m.flash)
	}
	for _, want := range []string{"⏲ 14:35 · stand up", "⏲ 17:00 · ship it", "⏲ Dec 17 09:00 · retro notes"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("no %q:\n%s", want, frame)
		}
	}
	if row := plain(m)[rowWith(t, plain(m), "⏲ Scheduled")]; !strings.Contains(row, "3") {
		t.Fatalf("sidebar row %q has no count", row)
	}

	press(m, "esc")
	selectRoot(t, m, root.ID)
	press(m, "r", "/later 1h follow up here", "enter")
	if sch := pending(t, s)["follow up here"]; sch.Re != root.ID || !sch.NextAt.Equal(schedNow.Add(time.Hour)) {
		t.Fatalf("thread schedule = %+v", sch)
	}
	if n := strings.Count(frameText(m), "⏲ 15:05 · follow up here"); n != 1 {
		t.Fatalf("the thread schedule shows %d times:\n%s", n, frameText(m))
	}
	press(m, "i", "/later soon nope", "enter")
	if d := m.drafts[m.threadKey]; d == nil || d.err == nil || m.mode != ModeInsert || m.reply.Value() != "/later soon nope" || len(pending(t, s)) != 4 {
		t.Fatalf("a bad time was not refused: draft %+v, reply %q", d, m.reply.Value())
	}
}

func TestScheduledListCancelsEditsAndRetimes(t *testing.T) {
	pinNow(t, schedNow)
	s := tempStore(t)
	schedule(t, s, "ana", "first", time.Hour)
	schedule(t, s, "ana", "second", 2*time.Hour)
	schedule(t, s, "bo", "not mine", time.Hour)
	m := open(t, s, "ana", 120, 32)
	if row := plain(m)[rowWith(t, plain(m), "⏲ Scheduled")]; !strings.Contains(row, "2") {
		t.Fatalf("sidebar row %q", row)
	}
	press(m, "ctrl+k", "Scheduled", "enter")
	frame := frameText(m)
	if m.view.kind != entryScheduled || !strings.Contains(frame, "first") || !strings.Contains(frame, "15:05") ||
		!strings.Contains(frame, "16:05") || !strings.Contains(frame, "⏲ s1") || strings.Contains(frame, "not mine") {
		t.Fatalf("list:\n%s", frame)
	}
	press(m, "R", "y", "E")
	if m.mode != ModeNormal || m.threadOpen {
		t.Fatalf("a message key acted on a schedule: mode %v, thread %v", m.mode, m.threadOpen)
	}
	press(m, "e", " today", "enter")
	if p := pending(t, s); p["first today"].NextAt == nil || !p["first today"].NextAt.Equal(schedNow.Add(time.Hour)) || len(p) != 2 {
		t.Fatalf("edit: %+v", p)
	}
	press(m, "t", "tomorrow 9:00", "enter")
	if p := pending(t, s); !p["first today"].NextAt.Equal(time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("retime: %+v", p["first today"])
	}
	if f := frameText(m); strings.Index(f, "second") > strings.Index(f, "first today") {
		t.Fatalf("not in due order:\n%s", f)
	}
	press(m, "x")
	if p := pending(t, s); len(p) != 1 || p["second"].ID != 0 {
		t.Fatalf("x did not cancel the selected one: %+v", p)
	}
	press(m, "x")
	if f := frameText(m); len(pending(t, s)) != 0 || !strings.Contains(f, "Nothing scheduled") {
		t.Fatalf("after cancelling all:\n%s", f)
	}
}

func TestScheduledGhostBecomesAMessage(t *testing.T) {
	pinNow(t, schedNow)
	s := tempStore(t)
	ctx := context.Background()
	if _, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "bo", Text: "morning"}); err != nil {
		t.Fatal(err)
	}
	schedule(t, s, "ana", "later hello", 30*time.Minute)
	schedule(t, s, "bo", "their secret", 2*time.Hour)
	m := open(t, s, "ana", 120, 32)
	if f := frameText(m); !strings.Contains(f, "⏲ 14:35 · later hello") || strings.Contains(f, "their secret") {
		t.Fatalf("ghost:\n%s", f)
	}
	if _, err := s.SendDue(ctx, schedNow.Add(31*time.Minute)); err != nil {
		t.Fatal(err)
	}
	head, _ := s.Head(ctx)
	rev, _ := s.Rev(ctx)
	drain(m, func() tea.Msg { return liveMsg{head: head, rev: rev} })
	f := frameText(m)
	last := m.items[len(m.items)-1].msg
	if strings.Contains(f, "⏲ 14:35") || last.Text != "later hello" || last.Author != "ana" || last.Labels[bus.LabelSchedule] == "" {
		t.Fatalf("after send, last %+v:\n%s", last, f)
	}
}

func TestPhoneSendLaterAndScheduledSheet(t *testing.T) {
	pinNow(t, schedNow)
	m, s, _, _ := reviseFixture(t, 40, 30)
	press(m, "i", "water the plants")
	touch(t, m, longPressSteps(cellOf(t, m, "➤"))...)
	if m.actions == nil || m.actions.title != "Send later" || !strings.Contains(frameText(m), "Tomorrow 9:00") {
		t.Fatalf("hold ➤:\n%s", frameText(m))
	}
	touch(t, m, tapSteps(cellOf(t, m, "In 1 h"))...)
	if sch := pending(t, s)["water the plants"]; sch.NextAt == nil || !sch.NextAt.Equal(schedNow.Add(time.Hour)) || m.composer.Value() != "" {
		t.Fatalf("In 1 h: %+v, composer %q", sch, m.composer.Value())
	}
	if !strings.Contains(frameText(m), "⏲ 15:05 · water the plants") {
		t.Fatalf("no ghost:\n%s", frameText(m))
	}
	press(m, "esc")
	touch(t, m, tapSteps(cellOf(t, m, "≡"))...)
	touch(t, m, tapSteps(cellOf(t, m, "Scheduled"))...)
	if m.view.kind != entryScheduled || m.focus == PaneSidebar {
		t.Fatalf("drawer Scheduled: view %v, focus %v", m.view, m.focus)
	}
	touch(t, m, tapSteps(cellOf(t, m, "water the plants"))...)
	touch(t, m, tapSteps(cellOf(t, m, "Change time"))...)
	press(m, "17:00", "enter")
	if sch := pending(t, s)["water the plants"]; !sch.NextAt.Equal(time.Date(2026, 12, 16, 17, 0, 0, 0, time.Local)) {
		t.Fatalf("Change time: %+v", sch)
	}
	touch(t, m, tapSteps(cellOf(t, m, "water the plants"))...)
	touch(t, m, tapSteps(cellOf(t, m, "Cancel"))...)
	if len(pending(t, s)) != 0 || !strings.Contains(frameText(m), "Nothing scheduled") {
		t.Fatalf("Cancel:\n%s", frameText(m))
	}
}

func TestLaterRepeatsAndTheRepeatEditor(t *testing.T) {
	pinNow(t, schedNow)
	m, s, _, _ := reviseFixture(t, 120, 32)
	press(m, "i", "/later every weekday 9:00 standup", "enter", "i", "/later every 2h stretch", "enter")
	got := pending(t, s)
	standup, stretch := got["standup"], got["stretch"]
	if !standup.Weekdays || standup.EverySecs != 86400 || !standup.NextAt.Equal(time.Date(2026, 12, 17, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("standup = %+v", standup)
	}
	if stretch.EverySecs != 7200 || stretch.Weekdays || !stretch.NextAt.Equal(schedNow.Add(2*time.Hour)) {
		t.Fatalf("stretch = %+v", stretch)
	}
	if f := frameText(m); !strings.Contains(f, "⏲ Dec 17 09:00 ↻ · standup") || !strings.Contains(m.flash, "every 2h") {
		t.Fatalf("ghost or flash %q:\n%s", m.flash, f)
	}
	press(m, "esc", "ctrl+k", "Scheduled", "enter")
	if f := frameText(m); !strings.Contains(f, "↻ every weekday 09:00") || !strings.Contains(f, "↻ every 2h") || !strings.Contains(f, "r repeat") {
		t.Fatalf("list:\n%s", f)
	}

	press(m, "r")
	if m.mode != ModeLabel || m.filter.Value() != "2h" {
		t.Fatalf("r opened %v with %q", m.mode, m.filter.Value())
	}
	press(m, "ctrl+u", "day 17:00", "enter")
	if p := pending(t, s)["stretch"]; p.EverySecs != 86400 || !p.NextAt.Equal(time.Date(2026, 12, 16, 17, 0, 0, 0, time.Local)) || len(pending(t, s)) != 2 {
		t.Fatalf("repeat changed to %+v", p)
	}
	press(m, "r", "ctrl+u", "fortnight", "enter")
	if !strings.Contains(m.flash, "fortnight") || pending(t, s)["stretch"].EverySecs != 86400 {
		t.Fatalf("a bad repeat was not refused: %q", m.flash)
	}
	press(m, "r", "ctrl+u", "off", "enter")
	if p := pending(t, s)["stretch"]; p.EverySecs != 0 || p.NextAt == nil || !p.NextAt.Equal(time.Date(2026, 12, 16, 17, 0, 0, 0, time.Local)) {
		t.Fatalf("repeat off = %+v", p)
	}
	m.openScheduleActions()
	if items := m.actions.items; items[len(items)-1].label != "Change repeat" {
		t.Fatalf("sheet = %+v", items)
	}
}

func TestScheduledRepeatTextUsesTheWidth(t *testing.T) {
	pinNow(t, schedNow)
	for _, size := range []struct{ w, h int }{{100, 30}, {50, 30}} {
		m, s, _, _ := reviseFixture(t, size.w, size.h)
		_, err := s.Schedule(context.Background(), bus.ScheduleInput{Author: "ana", Channel: "general", Text: "stretch",
			At: schedNow.Add(2 * time.Hour), Every: 2 * time.Hour, Weekdays: true, Until: time.Date(2026, 12, 31, 17, 0, 0, 0, time.Local)})
		if err != nil {
			t.Fatal(err)
		}
		press(m, "ctrl+k", "Scheduled", "enter")
		f := frameText(m)
		if !strings.Contains(f, "↻ every 2h on weekdays until Dec 31 17:00") {
			t.Fatalf("at %d columns the repeat text was cut:\n%s", size.w, f)
		}
	}
}
