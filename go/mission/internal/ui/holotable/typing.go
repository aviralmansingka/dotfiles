package holotable

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

const typingEvery = 2 * time.Second

const typingSpinEvery = 100 * time.Millisecond

var typingFrames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

const typingStill = "●"

type (
	typersMsg struct {
		typers []bus.Typer
		err    error
	}
	typersTickMsg struct{}
	typingSpinMsg struct{}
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
	if h := m.commsMission(); h != "" {
		return "m/" + h
	}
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

func (m *Model) typingNames(thread bool) []string {
	channel, root := m.view.path, int64(0)
	if thread {
		if !m.threadOpen || len(m.thread) == 0 && m.commsMission() == "" {
			return nil
		}
		root = m.threadRoot()
		channel = m.threadChannel(root)
	} else if m.view.kind != entryChannel {
		return nil
	}
	var names []string
	for _, t := range m.typers {
		if t.Actor != m.actor && t.Channel == channel && t.Thread == root && t.Until.After(m.at) {
			name := m.crewName(t.Actor, t.Channel)
			if !thread && m.onComms() {
				name = chatName(t.Actor)
			}
			names = append(names, name)
		}
	}
	return names
}

func (m *Model) typingShown() bool {
	if !m.covered() && len(m.typingNames(false)) > 0 {
		return true
	}
	return len(m.typingNames(true)) > 0
}

func (m *Model) typingGlyph() string {
	if m.motion.off {
		return typingStill
	}
	return typingFrames[m.spin%len(typingFrames)]
}

func (m *Model) typingTick() tea.Cmd {
	if m.spinTicking || m.motion.off || m.tick == nil || !m.typingShown() {
		return nil
	}
	cmd := m.tick(typingSpinEvery, func(time.Time) tea.Msg { return typingSpinMsg{} })
	if cmd == nil {
		return nil
	}
	m.spinTicking = true
	return cmd
}

func (m *Model) typingRow(thread bool, w int) []string {
	names := m.typingNames(thread)
	if len(names) == 0 {
		return nil
	}
	head := "  " + m.typingGlyph() + " "
	pad := strings.Repeat(" ", lg.Width(head))
	avail := max(1, w-lg.Width(head))
	var lines []string
	cur := ""
	for _, name := range names {
		switch {
		case cur == "":
			cur = name
		case lg.Width(cur)+2+lg.Width(name) <= avail:
			cur += ", " + name
		default:
			lines = append(lines, cur)
			cur = name
		}
	}
	lines = append(lines, cur)
	ink := m.pal.fg(m.pal.faint)
	out := make([]string, len(lines))
	for i, line := range lines {
		prefix := pad
		if i == 0 {
			prefix = head
		}
		out[i] = fit(prefix+ink.Render(line), w)
	}
	return out
}
