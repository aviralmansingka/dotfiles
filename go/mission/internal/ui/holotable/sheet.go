package holotable

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *Model) pinRoot(lines []string, rootEnd, w, start, end int) ([]string, int, int) {
	cut := len(lines)
	if len(m.thread) > 1 {
		cut = rootEnd + 2
	}
	avail := m.height - 1 - len(m.dock(w, true))
	root := lines[min(1, rootEnd):rootEnd]
	root = root[:min(len(root), max(1, avail/3))]
	rule := ruleInset(w, func(w int) string { return m.pal.fg(m.pal.line).Render(strings.Repeat("─", w)) })
	m.threadPin = append(append([]string{}, root...), fit(rule, w))
	for i := range m.threadStarts {
		m.threadStarts[i] -= cut
	}
	return lines[cut:], start - cut, end - cut
}

func (m *Model) promptOnSheet() bool {
	return m.mode == ModeLabel && m.sheet() && m.threadOpen && m.view.kind != entryTasks
}

func (m *Model) sheetHead(w int) string {
	mu := m.pal.fg(m.pal.muted)
	head := " " + m.pal.fg(m.pal.accent).Bold(true).Render("‹") + " "
	if m.view.kind == entryTasks {
		head += m.titleStyle(true).Render("task")
		if note := m.cardNote(); note != "" {
			head += mu.Render(" · " + note)
		}
		return fit(head, w)
	}
	if m.flash != "" {
		return fit(head+m.pal.fg(m.pal.grey2).Render(m.flash), w)
	}
	if m.commsMission() != "" {
		title, state := m.missionTitle()
		return right(ansi.Truncate(head+title, max(1, w-lg.Width(state)-2), "…"), state+" ", w)
	}
	ch := m.view.path
	if len(m.thread) > 0 {
		ch = m.thread[0].Channel
	}
	head += m.titleStyle(true).Render("#" + channelName(ch))
	if n := len(m.thread) - 1; n >= 0 {
		head += mu.Render(" · " + plural(n, "reply", "replies"))
	}
	return fit(head, w)
}

func (m *Model) sheetPane(w, h int) []string {
	tw := w - m.threadEdge()
	blank := strings.Repeat(" ", tw)
	lines := []string{m.sheetHead(tw)}
	if m.view.kind == entryTasks {
		lines = append(lines, m.taskCard(tw, m.listRows())...)
	} else {
		lines = append(lines, m.threadPin...)
		list := window(m.threadText, m.threadVP, tw, m.listRows(), blank)
		m.arrivalPill(list, len(m.arrivedThread), tw)
		m.popup(list, tw, true)
		lines = append(lines, list...)
		dock := m.dock(tw, true)
		if m.promptOnSheet() {
			dock = append(dock[:max(0, len(dock)-composerRows)], m.composerBox(tw, m.filter.View(), true, m.promptMark())...)
		}
		lines = append(lines, dock...)
	}
	lines = pad(lines, tw, h)
	edge := m.pal.fg(m.dividerColor()).Render(strings.Repeat("│", m.threadEdge()))
	for i := range lines {
		lines[i] = edge + lines[i]
	}
	return lines
}

func (m *Model) overSheet(rows []string, threadW int) {
	x := m.mainDrawn()
	sheet := m.sheetPane(threadW, len(rows))
	for i, row := range rows {
		strip := cut(row, 0, x)
		if m.threadOpen {
			strip = m.faded(strip, x, pillEndRune)
		}
		rows[i] = strip + cut(sheet[i], 0, m.width-x)
	}
}
