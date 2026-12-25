package holotable

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

type snoozeWakeMsg struct{ at time.Time }

var snoozePresets = []struct{ label, when string }{
	{"Snooze 1 h", "1h"},
	{"Snooze 3 h", "3h"},
	{"Snooze to tomorrow 9:00", "tomorrow 9:00"},
}

func (m *Model) inboxEntry() (int64, bool) {
	if m.view.kind != entryInbox || m.focus != PaneMain || m.mainCur >= len(m.items) {
		return 0, false
	}
	return m.items[m.mainCur].msg.ID, true
}

func (m *Model) startSnooze() tea.Cmd {
	id, ok := m.inboxEntry()
	if !ok {
		return nil
	}
	m.mode, m.snoozing = ModeLabel, id
	m.filter.Reset()
	m.filter.Prompt = "snooze "
	m.filter.Placeholder = fmt.Sprintf("hide message %d until: 1h, 17:00, tomorrow 9:00", id)
	return m.filter.Focus()
}

func (m *Model) snoozeKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "enter":
		id, when := m.snoozing, strings.TrimSpace(m.filter.Value())
		m.snoozing = 0
		m.closeLabel()
		if msg.String() == "esc" || when == "" {
			return nil
		}
		return m.snooze(id, when)
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}

func (m *Model) snooze(id int64, when string) tea.Cmd {
	until, err := bus.ParseWhen(when, now())
	if err != nil {
		m.flash = err.Error()
		return nil
	}
	m.threadOpen = false
	m.flash = fmt.Sprintf("snoozed %d until %s", id, clock(until))
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := s.Snooze(ctx, actor, []int64{id}, until)
		return inboxMarkedMsg{err}
	}
}

func (m *Model) markDone() tea.Cmd {
	id, ok := m.inboxEntry()
	if !ok {
		return nil
	}
	m.threadOpen = false
	m.flash = fmt.Sprintf("done: %d left the inbox", id)
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg {
		_, err := s.Done(ctx, actor, []int64{id}, true)
		return inboxMarkedMsg{err}
	}
}

func (m *Model) openSnooze() tea.Cmd {
	id, ok := m.inboxEntry()
	if !ok {
		return nil
	}
	var items []sheetItem
	for i, p := range snoozePresets {
		items = append(items, sheetItem{strconv.Itoa(i + 1), p.label, func() tea.Cmd { return m.snooze(id, p.when) }})
	}
	return m.choose(fmt.Sprintf("Snooze %d", id), append(items, sheetItem{"s", "Until…", m.startSnooze})...)
}

func (m *Model) openInboxFilters() tea.Cmd {
	check := func(label string, on bool) string {
		if on {
			return label + " ✓"
		}
		return label
	}
	items := []sheetItem{{"u", check("Unread only", m.inboxUnread), func() tea.Cmd {
		m.inboxUnread = !m.inboxUnread
		return m.loadItems(false)
	}}}
	for i, reason := range inboxReasons {
		label := "Every reason"
		if reason != "" {
			label = strings.ToUpper(reason[:1]) + reason[1:] + "s only"
		}
		items = append(items, sheetItem{strconv.Itoa(i + 1), check(label, m.inboxReason == reason), func() tea.Cmd {
			m.inboxReason = reason
			return m.loadItems(false)
		}})
	}
	return m.choose("Inbox filters", items...)
}

func (m *Model) triageItems() []sheetItem {
	filters := sheetItem{"F", "Filters…", m.openInboxFilters}
	if _, ok := m.inboxEntry(); !ok {
		return []sheetItem{filters}
	}
	mark := func(act action) func() tea.Cmd { return func() tea.Cmd { return m.markInbox(act) } }
	return []sheetItem{
		{"d", "Done", m.markDone},
		{"s", "Snooze…", m.openSnooze},
		{"m", "Mark read", mark(actMarkRead)},
		{"u", "Mark unread", mark(actMarkUnread)},
		{"M", "Mark read up to here", mark(actMarkThrough)},
		filters,
	}
}

func (m *Model) scheduleWake(at time.Time) tea.Cmd {
	if at.IsZero() || at.Equal(m.wakeAt) {
		return nil
	}
	m.wakeAt = at
	return m.tick(at.Sub(now())+50*time.Millisecond, func(time.Time) tea.Msg { return snoozeWakeMsg{at} })
}

func (m *Model) applySnoozeWake(v snoozeWakeMsg) tea.Cmd {
	if !v.at.Equal(m.wakeAt) {
		return nil
	}
	m.wakeAt = time.Time{}
	return tea.Batch(m.loadSidebar(), m.loadItems(true))
}
