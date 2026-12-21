package holotable

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

const typingEvery = 2 * time.Second

type (
	typersMsg struct {
		typers []bus.Typer
		err    error
	}
	typersTickMsg struct{}
	typingSentMsg struct{ err error }
)

func (m *Model) loadTypers() tea.Cmd {
	ctx, s := m.ctx, m.store
	return func() tea.Msg {
		t, err := s.Typers(ctx)
		return typersMsg{t, err}
	}
}

func (m *Model) applyTypers(v typersMsg) tea.Cmd {
	if v.err != nil {
		return nil
	}
	m.typers = v.typers
	var soonest time.Duration
	for _, t := range v.typers {
		if d := t.Until.Sub(now()); t.Actor != m.actor && d > 0 && (soonest == 0 || d < soonest) {
			soonest = d
		}
	}
	if soonest == 0 {
		return nil
	}
	return m.tick(soonest, func(time.Time) tea.Msg { return typersTickMsg{} })
}

func (m *Model) threadChannel(root int64) string {
	for _, msg := range m.thread {
		if msg.ID == root {
			return msg.Channel
		}
	}
	for _, it := range m.items {
		if it.msg.ID == root {
			return it.msg.Channel
		}
	}
	return ""
}

func (m *Model) typingWhere() (string, int64) {
	if m.replying {
		root := m.threadRoot()
		return m.threadChannel(root), root
	}
	if m.mainDraftKey() == "" {
		return "", 0
	}
	return m.view.path, 0
}

func (m *Model) sendTyping() tea.Cmd {
	ta, _ := m.writing()
	if m.editing != nil || strings.TrimSpace(ta.Value()) == "" {
		return nil
	}
	channel, thread := m.typingWhere()
	where := fmt.Sprintf("%s^%d", channel, thread)
	at := now()
	if channel == "" || where == m.typedWhere && at.Sub(m.typedAt) < typingEvery {
		return nil
	}
	m.typedAt, m.typedWhere = at, where
	ctx, s, actor := m.ctx, m.store, m.actor
	return func() tea.Msg { return typingSentMsg{s.Typing(ctx, actor, channel, thread)} }
}

func (m *Model) typingRow(thread bool, w int) []string {
	channel, root := m.view.path, int64(0)
	if thread {
		root = m.threadRoot()
		channel = m.threadChannel(root)
	} else if m.view.kind != entryChannel {
		return nil
	}
	var names []string
	for _, t := range m.typers {
		if t.Actor != m.actor && t.Channel == channel && t.Thread == root && t.Until.After(m.at) {
			names = append(names, m.crewName(t.Actor, t.Channel))
		}
	}
	var text string
	switch len(names) {
	case 0:
		return nil
	case 1:
		text = names[0] + " is typing…"
	case 2:
		text = names[0] + " and " + names[1] + " are typing…"
	default:
		text = "several people are typing…"
	}
	return []string{fit("  "+m.pal.fg(m.pal.faint).Italic(true).Render(text), w)}
}
