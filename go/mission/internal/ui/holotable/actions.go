package holotable

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

const (
	tallTouchHeight = 30
	actionsMaxW     = 34
)

type sheetItem struct {
	label string
	act   func() tea.Cmd
}

type actionSheet struct {
	title string
	items []sheetItem
}

var barLabels = []string{"Reply", "React", "Thread", "More"}

func (m *Model) touchRows() int {
	if m.height >= tallTouchHeight {
		return 2
	}
	return 1
}

func (m *Model) openActions() {
	if m.view.kind == entryScheduled {
		m.openScheduleActions()
		return
	}
	msg, ok := m.selectedMsg()
	if !ok {
		return
	}
	inMain := m.focus == PaneMain
	items := []sheetItem{
		{"Reply", func() tea.Cmd { return m.startReply(false) }},
		{"React", func() tea.Cmd { m.openReactions(); return nil }},
		{"Open thread", nil},
		{"Label", m.startLabel},
		{"Copy id", func() tea.Cmd { return m.yank(false) }},
	}
	if inMain {
		items[2].act = m.open
	}
	if len(msg.Attachments) > 0 {
		items = append(items, sheetItem{"View attachment", func() tea.Cmd { return m.fileKey(actViewFile) }},
			sheetItem{"Open attachment", func() tea.Cmd { return m.fileKey(actOpenFile) }})
	}
	if _, id, ok := checkpointOf(msg); ok {
		items = append(items, sheetItem{"Approve " + id + "…", func() tea.Cmd { return m.startDecide(true) }},
			sheetItem{"Ask for changes…", func() tea.Cmd { return m.startDecide(false) }})
	}
	if t, ok := agentTarget(msg); ok && m.agents != nil {
		items = append(items, sheetItem{"Open " + t.who(), m.startOpenAgent})
	}
	if m.hasLinkPreviews(msg) {
		items = append(items, sheetItem{"Remove preview", m.removePreview})
	}
	if msg.Author == m.actor && msg.DeletedAt == nil {
		items = append(items, sheetItem{"Edit", m.startEdit}, sheetItem{"Delete", func() tea.Cmd { m.startDelete(); return nil }})
	}
	watch := "Watch thread"
	if slices.Contains(m.watches, bus.FollowTarget{Thread: threadRoot(msg)}) {
		watch = "Unwatch thread"
	}
	items = append(items, sheetItem{watch, m.toggleFollow})
	mark := sheetItem{label: "Mark read"}
	items = append(items, mark)
	if inMain && m.view.kind == entryInbox {
		items[len(items)-1].act = func() tea.Cmd { return m.markInbox(actMarkRead) }
		items = append(items, m.triageItems()...)
	}
	m.actions = &actionSheet{title: fmt.Sprintf("Message %d", msg.ID), items: items}
}

var reactNames = []string{"thumbs_up", "heart", "eyes", "white_check_mark", "tada", "smile"}

func (m *Model) openReactions() {
	msg, ok := m.selectedMsg()
	if !ok {
		return
	}
	var items []sheetItem
	for _, name := range reactNames {
		mine := slices.Contains(msg.Reactions[name], m.actor)
		label := bus.EmojiGlyph(name) + " " + strings.ReplaceAll(name, "_", " ")
		if mine {
			label += " ✓"
		}
		items = append(items, sheetItem{label, m.react(msg.ID, name, mine)})
	}
	m.actions = &actionSheet{title: fmt.Sprintf("Message %d", msg.ID), items: items}
}

func (m *Model) react(id int64, name string, remove bool) func() tea.Cmd {
	return func() tea.Cmd {
		ctx, s, actor := m.ctx, m.store, m.actor
		return func() tea.Msg {
			_, err := s.React(ctx, actor, id, name, remove)
			return changedMsg{err}
		}
	}
}

func (m *Model) actionsBox() (x, y, w int, rows []string) {
	s := m.actions
	w = min(actionsMaxW, m.width-4)
	per := m.touchRows()
	inner := w - 4
	mu, faint := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.faint)
	var body []string
	for i, it := range s.items {
		label := m.pal.fg(m.pal.text).Bold(true).Render(it.label)
		if it.act == nil {
			label = mu.Render(it.label + " · unavailable")
		}
		body = append(body, label)
		if per == 2 && i < len(s.items)-1 {
			body = append(body, faint.Render(strings.Repeat("─", inner)))
		}
	}
	h := len(body) + 2
	box := m.box(w, h, s.title, strings.Join(body, "\n"), true)
	return max(0, (m.width-w)/2), max(0, (m.height-h)/2), w, strings.Split(box, "\n")
}

func (m *Model) actionsTap(x, y int) tea.Cmd {
	bx, by, w, rows := m.actionsBox()
	if x < bx || x >= bx+w || y < by || y >= by+len(rows) {
		m.actions = nil
		return nil
	}
	i := (y - by - 1) / m.touchRows()
	if y == by || y == by+len(rows)-1 || i >= len(m.actions.items) || m.actions.items[i].act == nil {
		return nil
	}
	act := m.actions.items[i].act
	m.actions = nil
	return act()
}

func (m *Model) phone() bool { return m.tier() == tierPhone }
func (m *Model) barShown(thread bool) bool {
	if !m.phone() || m.mode != ModeNormal || m.view.kind == entryTasks || m.view.kind == entryScheduled {
		return false
	}
	if thread {
		return m.focus == PaneThread && m.threadOpen && len(m.thread) > 0
	}
	return m.focus == PaneMain && len(m.items) > 0
}

func barSlot(i, w int) (int, int) { return i * w / len(barLabels), (i + 1) * w / len(barLabels) }

func (m *Model) actionBar(w int) []string {
	var row strings.Builder
	dot := m.pal.fg(m.pal.faint).Render("·")
	for i, label := range barLabels {
		x0, x1 := barSlot(i, w)
		if i > 0 {
			row.WriteString(dot)
			x0++
		}
		ink := m.pal.fg(m.pal.accent).Bold(true)
		left := (x1 - x0 - lg.Width(label)) / 2
		row.WriteString(strings.Repeat(" ", max(0, left)) + ink.Render(label) + strings.Repeat(" ", max(0, x1-x0-left-lg.Width(label))))
	}
	rows := []string{fit(row.String(), w)}
	if m.touchRows() == 2 {
		rows = append([]string{m.pal.fg(m.pal.frame).Render(strings.Repeat("─", w))}, rows...)
	}
	return rows
}

func (m *Model) barSlotAt(x, w int) int {
	for i := range barLabels {
		if _, x1 := barSlot(i, w); x < x1 {
			return i
		}
	}
	return len(barLabels) - 1
}

func (m *Model) barTap(slot int) tea.Cmd {
	switch barLabels[slot] {
	case "Reply":
		return m.startReply(false)
	case "React":
		m.openReactions()
	case "Thread":
		if m.focus == PaneMain {
			m.navFrom, m.navigating = m.here(), true
			return m.open()
		}
	case "More":
		m.openActions()
	}
	return nil
}

func (m *Model) startLabel() tea.Cmd {
	msg, ok := m.selectedMsg()
	if !ok || msg.DeletedAt != nil {
		return nil
	}
	m.mode, m.labeling = ModeLabel, msg.ID
	m.filter.Reset()
	m.filter.Prompt = "label "
	m.filter.Placeholder = fmt.Sprintf("toggle a label on message %d: decision, blocked, done or k=v", msg.ID)
	return m.filter.Focus()
}

func (m *Model) closeLabel() {
	m.mode, m.labeling = ModeNormal, 0
	m.filter.Blur()
	m.filter.Reset()
	m.filter.Prompt = "/ "
}

func (m *Model) labelKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc":
		m.closeLabel()
		return nil
	case "enter":
		id, text := m.labeling, strings.TrimSpace(m.filter.Value())
		m.closeLabel()
		if text == "" {
			return nil
		}
		k, v, err := bus.ParseLabel(text)
		if err != nil {
			m.flash = err.Error()
			return nil
		}
		on := true
		if target, ok := m.selectedMsg(); ok && target.ID == id {
			old, has := target.Labels[k]
			on = !has || old != v
		}
		ctx, s, actor := m.ctx, m.store, m.actor
		return func() tea.Msg {
			_, err := s.Label(ctx, actor, id, text, on)
			return changedMsg{err}
		}
	}
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	return cmd
}
