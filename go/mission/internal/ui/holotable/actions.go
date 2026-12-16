package holotable

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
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
	id    int64
	items []sheetItem
}

func (m *Model) touchRows() int {
	if m.height >= tallTouchHeight {
		return 2
	}
	return 1
}

func (m *Model) openActions() {
	msg, ok := m.selectedMsg()
	if !ok {
		return
	}
	inMain := m.focus == PaneMain
	items := []sheetItem{
		{"Reply", func() tea.Cmd { return m.startReply(false) }},
		{"React", nil},
		{"Open thread", nil},
		{"Copy id", func() tea.Cmd { return m.yank(false) }},
	}
	if inMain {
		items[2].act = m.open
	}
	if len(msg.Attachments) > 0 {
		items = append(items, sheetItem{"Open attachment", nil})
	}
	mark := sheetItem{label: "Mark read"}
	if inMain && m.view.kind == entryInbox {
		mark.act = func() tea.Cmd { return m.markInbox(actMarkRead) }
	}
	m.actions = &actionSheet{id: msg.ID, items: append(items, mark)}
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
	box := m.box(w, h, fmt.Sprintf("Message %d", s.id), strings.Join(body, "\n"), true)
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
