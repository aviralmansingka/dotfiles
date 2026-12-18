package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

func decisionFor(t *testing.T, s bus.Store, text string) bus.Message {
	t.Helper()
	return post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: text, Mentions: []string{"aviral"},
		Reserved: true, Labels: map[string]string{"mission.reason": bus.ReasonDecision}})
}

func TestInboxTriageKeys(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	first, second := decisionFor(t, s, "ship it?"), decisionFor(t, s, "roll back?")
	mention := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "@aviral look", Mentions: []string{"aviral"}})
	m := open(t, s, "aviral", 140, 40)
	var wakes []time.Duration
	m.tick = func(d time.Duration, _ func(time.Time) tea.Msg) tea.Cmd { wakes = append(wakes, d); return nil }
	press(m, "gi")
	if got := itemIDs(m); len(got) != 2 || got[0] != first.ID {
		t.Fatalf("inbox = %v", got)
	}

	press(m, "s")
	if m.mode != ModeLabel || !strings.Contains(m.filter.Placeholder, "tomorrow 9:00") {
		t.Fatalf("s opened %v %q", m.mode, m.filter.Placeholder)
	}
	press(m, "2h", "enter")
	if got := itemIDs(m); len(got) != 1 || got[0] != second.ID || m.snoozed != 1 {
		t.Fatalf("after snooze = %v, %d snoozed", got, m.snoozed)
	}
	if len(wakes) != 1 || wakes[0] < time.Hour {
		t.Fatalf("no wake for the snooze: %v", wakes)
	}
	if !strings.Contains(m.inboxFilterLabel(), "1 snoozed") {
		t.Fatalf("header = %q", m.inboxFilterLabel())
	}

	press(m, "d")
	if got := itemIDs(m); len(got) != 0 {
		t.Fatalf("after done = %v", got)
	}
	if done, err := s.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral", Done: true}); err != nil || len(done) != 1 || done[0].Message.ID != second.ID {
		t.Fatalf("done entries = %+v %v", done, err)
	}

	press(m, "2")
	if got := itemIDs(m); len(got) != 1 || got[0] != mention.ID {
		t.Fatalf("mentions only = %v", got)
	}
	press(m, "1")

	if _, err := s.Snooze(context.Background(), "aviral", []int64{first.ID}, time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	drain(m, func() tea.Msg { return snoozeWakeMsg{m.wakeAt} })
	if got := itemIDs(m); len(got) != 1 || got[0] != first.ID || !m.items[0].unread {
		t.Fatalf("a due snooze did not come back unread: %v", got)
	}
}

func TestInboxTriagePhoneSheet(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	first, second := decisionFor(t, s, "ship it?"), decisionFor(t, s, "roll back?")
	post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "@aviral look", Mentions: []string{"aviral"}})
	m := open(t, s, "aviral", 44, 32)
	press(m, "gi")
	m.focus = PaneMain
	pick := func(label string) {
		t.Helper()
		for _, it := range m.actions.items {
			if it.label == label {
				m.actions = nil
				drain(m, it.act())
				return
			}
		}
		t.Fatalf("no %q in %+v", label, m.actions)
	}
	m.openActions()
	pick("Snooze…")
	if m.actions == nil || m.actions.title != fmt.Sprintf("Snooze %d", first.ID) {
		t.Fatalf("snooze sheet = %+v", m.actions)
	}
	pick("Snooze 3 h")
	if got := itemIDs(m); len(got) != 1 || got[0] != second.ID {
		t.Fatalf("after phone snooze = %v", got)
	}
	m.openActions()
	pick("Filters…")
	pick("Mentions only")
	if m.inboxReason != bus.ReasonMention || len(m.items) != 1 {
		t.Fatalf("phone mentions filter = %q %v", m.inboxReason, itemIDs(m))
	}
	m.openActions()
	pick("Filters…")
	pick("Mentions only ✓")
	m.openActions()
	pick("Done")
	if len(m.items) != 0 {
		t.Fatalf("after phone done = %v", itemIDs(m))
	}
	assertFrame(t, m, 44, 32)
}
