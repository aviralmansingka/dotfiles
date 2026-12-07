package holotable

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

const (
	// itemLines is the height of one main-pane row: header, text, gap.
	itemLines = 3
	// composerRows is the composer box: a border above and below one text row.
	composerRows = 3
	// minWidth and minHeight are the smallest frame drawn; below them the
	// program asks for a larger terminal instead of breaking the frame.
	minWidth, minHeight = 40, 10
)

// View renders the frame in the alternate screen.
func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	return v
}

// bodySize is the area above the status bar.
func (m *Model) bodySize() (int, int) { return m.width, max(0, m.height-1) }

// columns splits the width into sidebar, main, and thread pane. The thread
// pane narrows first so the main pane keeps a readable width.
func (m *Model) columns() (side, main, thread int) {
	w := m.width
	side = max(18, min(28, w/4))
	if m.threadOpen {
		thread = max(22, min(48, w*3/10))
		if w-side-thread < 28 {
			thread = max(0, w-side-28)
		}
	}
	return side, w - side - thread, thread
}

// Render draws the whole frame: exactly width columns by height rows.
func (m *Model) Render() string {
	if m.width < minWidth || m.height < minHeight {
		msg := fmt.Sprintf("holotable needs %dx%d; this terminal is %dx%d", minWidth, minHeight, m.width, m.height)
		return lg.Place(max(1, m.width), max(1, m.height), lg.Center, lg.Center, fit(msg, max(1, m.width)))
	}
	_, bodyH := m.bodySize()
	sideW, mainW, threadW := m.columns()
	cols := []string{m.sidebar(sideW, bodyH), m.mainColumn(mainW, bodyH)}
	if threadW > 0 {
		cols = append(cols, m.threadPane(threadW, bodyH))
	}
	frame := lg.JoinHorizontal(lg.Top, cols...) + "\n" + m.statusBar(m.width)
	if m.help {
		frame = m.overlay(frame, m.helpBox())
	}
	return frame
}

// fit truncates a styled line to w columns and pads it to exactly w.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	if pad := w - lg.Width(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

// box draws a rounded border of exactly w by h with the title set into the
// top edge. The focused box carries the accent border and title.
func (m *Model) box(w, h int, title string, body []string, focused bool) string {
	if w < 4 || h < 2 {
		return lg.NewStyle().Width(max(0, w)).Height(max(0, h)).Render("")
	}
	edge, ink := m.pal.border, m.pal.muted
	if focused {
		edge, ink = m.pal.borderFocus, m.pal.accent
	}
	es := m.pal.fg(edge)
	label := ""
	if title != "" && w > 6 {
		label = " " + ansi.Truncate(title, w-6, "…") + " "
	}
	top := es.Render("╭─") + m.pal.fg(ink).Bold(focused).Render(label) +
		es.Render(strings.Repeat("─", max(0, w-3-lg.Width(label)))+"╮")
	lines := []string{top}
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		lines = append(lines, es.Render("│")+" "+fit(line, w-4)+" "+es.Render("│"))
	}
	lines = append(lines, es.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(lines, "\n")
}

// scroll keeps the cursor's block of lines inside a view of h rows and returns
// the visible lines. Blocks are laid out top to bottom.
func scroll(blocks [][]string, c *cursor, h int) []string {
	var lines []string
	start, end := 0, 0
	for i, b := range blocks {
		if i == c.pos {
			start, end = len(lines), len(lines)+len(b)
		}
		lines = append(lines, b...)
	}
	switch {
	case end-start > h || start < c.off:
		c.off = start
	case end > c.off+h:
		c.off = end - h
	}
	c.off = max(0, min(c.off, len(lines)-h))
	if c.off > len(lines) {
		c.off = len(lines)
	}
	return lines[c.off:min(len(lines), c.off+h)]
}

func (m *Model) marker(selected, focused bool) string {
	switch {
	case selected && focused:
		return m.pal.fg(m.pal.accent).Render("▌")
	case selected:
		return m.pal.fg(m.pal.faint).Render("▌")
	}
	return " "
}

// sidebar lists Inbox, Activity, and the channels as a placeholder tree: a
// parent path is a dim heading and its channels sit indented below it.
func (m *Model) sidebar(w, h int) string {
	focused := m.focus == PaneSidebar
	inner := w - 4
	var blocks [][]string
	shown := map[string]bool{}
	for i, e := range m.side {
		var block []string
		if e.kind == entryChannel && i > 0 && m.side[i-1].kind != entryChannel {
			block = append(block, "", m.pal.fg(m.pal.muted).Render("CHANNELS"))
		}
		indent, name := "", e.label()
		if e.kind == entryChannel {
			if parent, leaf, ok := cutLast(e.path); ok {
				if !shown[parent] {
					shown[parent] = true
					block = append(block, m.pal.fg(m.pal.faint).Render(" "+parent+"/"))
				}
				indent, name = "  ", leaf
			}
			name = "# " + name
		}
		style := m.pal.fg(m.pal.text)
		if i == m.current {
			style = style.Bold(true)
		}
		row := m.marker(i == m.sideCur.pos, focused) + indent + style.Render(name)
		if e.unread > 0 {
			count := m.pal.fg(m.pal.accent).Render(fmt.Sprint(e.unread))
			if gap := inner - lg.Width(row) - lg.Width(count); gap > 0 {
				row += strings.Repeat(" ", gap) + count
			}
		}
		blocks = append(blocks, append(block, row))
	}
	return m.box(w, h, "Holotable", scroll(blocks, &m.sideCur, h-2), focused)
}

func cutLast(path string) (string, string, bool) {
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return "", path, false
	}
	return path[:i], path[i+1:], true
}

// mainColumn stacks the message list over the composer row.
func (m *Model) mainColumn(w, h int) string {
	listH := max(2, h-composerRows)
	focused := m.focus == PaneMain && m.mode == ModeNormal
	inner := w - 4
	var blocks [][]string
	e := m.side[m.current]
	for i, it := range m.items {
		head := m.marker(i == m.mainCur.pos, focused) + m.header(it.msg, e.kind != entryChannel)
		if it.replies > 0 {
			head += m.pal.fg(m.pal.accent).Render(fmt.Sprintf("  ↳ %d", it.replies))
		}
		if it.reason != "" {
			head += m.pal.fg(m.pal.muted).Render("  " + it.reason)
		}
		text := m.pal.fg(m.pal.text).Render(firstLine(it.msg.Text))
		blocks = append(blocks, []string{head, "  " + text, ""})
	}
	var body []string
	if len(blocks) == 0 {
		body = []string{m.pal.fg(m.pal.muted).Render("No messages yet.")}
	} else {
		body = scroll(blocks, &m.mainCur, listH-2)
	}
	title := m.Location()
	if e.kind == entryChannel {
		title += fmt.Sprintf(" · %d threads", len(m.items))
	}
	list := m.box(w, listH, title, body, focused)

	prompt := m.pal.fg(m.pal.faint).Render("› ") + m.pal.fg(m.pal.muted).Render("press i to write · sending is not wired yet")
	if m.mode == ModeInsert {
		prompt = m.pal.fg(m.pal.insert).Render("› ▏") + m.pal.fg(m.pal.muted).Render("composer is inactive for now · esc returns")
	}
	compose := m.box(w, composerRows, "", []string{fit(prompt, inner)}, m.mode == ModeInsert)
	return list + "\n" + compose
}

// header is one message's author line: author, time, optional channel, labels.
func (m *Model) header(msg bus.Message, withChannel bool) string {
	s := m.pal.fg(m.pal.author(msg.Author)).Bold(true).Render(displayName(msg.Author))
	s += m.pal.fg(m.pal.faint).Render("  " + msg.CreatedAt.Local().Format("15:04"))
	if withChannel {
		s += m.pal.fg(m.pal.muted).Render("  #" + msg.Channel)
	}
	if msg.Labels["kind"] == "decision" {
		s += m.pal.fg(m.pal.insert).Render("  ◆ decision")
	}
	if st := msg.Labels["step"]; st != "" {
		s += m.pal.fg(m.pal.muted).Render("  " + st)
	}
	return s
}

// displayName drops the user from `user/profile`; a bare user stays whole.
func displayName(actor string) string {
	if _, profile, ok := strings.Cut(actor, "/"); ok {
		return profile
	}
	return actor
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// threadPane shows the selected message's thread: the root, then replies.
func (m *Model) threadPane(w, h int) string {
	focused := m.focus == PaneThread
	inner := w - 4
	var blocks [][]string
	for i, msg := range m.thread {
		block := []string{m.marker(i == m.threadCur.pos, focused) + m.header(msg, false)}
		wrapped := lg.NewStyle().Width(max(1, inner-2)).Render(msg.Text)
		for _, line := range strings.Split(wrapped, "\n") {
			block = append(block, "  "+m.pal.fg(m.pal.text).Render(strings.TrimRight(line, " ")))
		}
		blocks = append(blocks, append(block, ""))
	}
	var body []string
	title := "Thread"
	if len(blocks) == 0 {
		body = []string{m.pal.fg(m.pal.muted).Render("Select a message and press enter.")}
	} else {
		title = fmt.Sprintf("Thread · %d replies", len(m.thread)-1)
		body = scroll(blocks, &m.threadCur, h-2)
	}
	return m.box(w, h, title, body, focused)
}

// statusBar is the last row: mode, location, identity, and the help hint.
func (m *Model) statusBar(w int) string {
	pillBg := m.pal.accent
	if m.mode == ModeInsert {
		pillBg = m.pal.insert
	}
	bar := lg.NewStyle().Background(m.pal.barBg).Foreground(m.pal.barFg)
	pill := lg.NewStyle().Background(pillBg).Foreground(m.pal.pillText).Bold(true).Padding(0, 1).Render(m.mode.String())
	middle := " " + m.Location() + "  ·  " + m.focus.String()
	if m.err != nil {
		middle = " " + errorText(m.err)
	}
	right := "as " + m.actor + "  ? help "
	gap := w - lg.Width(pill) - lg.Width(right)
	if gap < 1 {
		return fit(pill+bar.Render(fit(" "+right, max(0, w-lg.Width(pill)))), w)
	}
	return pill + bar.Render(fit(middle, gap)+right)
}

// helpBox renders the keymap table: one row per binding, grouped, in two
// columns when the terminal is wide enough.
func (m *Model) helpBox() string {
	keyW := 0
	for _, b := range Keymap {
		keyW = max(keyW, lg.Width(b.KeyLabel()))
	}
	var groups [][]string
	descW := 0
	for _, g := range keyGroups() {
		lines := []string{m.pal.fg(m.pal.accent).Bold(true).Render(g)}
		for _, b := range Keymap {
			if b.Group != g {
				continue
			}
			descW = max(descW, lg.Width(b.Desc))
			lines = append(lines, m.pal.fg(m.pal.insert).Render(fit(b.KeyLabel(), keyW))+"  "+m.pal.fg(m.pal.text).Render(b.Desc))
		}
		groups = append(groups, append(lines, ""))
	}
	colW := keyW + 2 + descW
	var body []string
	if 2*colW+3+4 <= m.width-4 {
		var left, right []string
		for i, g := range groups {
			if i < (len(groups)+1)/2 {
				left = append(left, g...)
			} else {
				right = append(right, g...)
			}
		}
		for i := 0; i < max(len(left), len(right)); i++ {
			l, r := "", ""
			if i < len(left) {
				l = left[i]
			}
			if i < len(right) {
				r = right[i]
			}
			body = append(body, fit(l, colW)+"   "+r)
		}
		colW = 2*colW + 3
	} else {
		for _, g := range groups {
			body = append(body, g...)
		}
	}
	body = append(body[:len(body)-1], m.pal.fg(m.pal.muted).Render("? esc q close this help"))
	if len(body)+2 > m.height-2 {
		// A short terminal drops the blank rows between groups first.
		kept := body[:0]
		for _, line := range body {
			if line != "" {
				kept = append(kept, line)
			}
		}
		body = kept
	}
	w := min(m.width-2, colW+4)
	h := min(m.height-2, len(body)+2)
	return m.box(w, h, "Keys", body, true)
}

// overlay centres box over frame, splicing each covered row so the frame
// keeps its size and the styling on either side of the box.
func (m *Model) overlay(frame, box string) string {
	rows, boxRows := strings.Split(frame, "\n"), strings.Split(box, "\n")
	bw := lg.Width(box)
	x := max(0, (m.width-bw)/2)
	y := max(0, (len(rows)-len(boxRows))/2)
	for i, b := range boxRows {
		if r := y + i; r < len(rows) {
			rows[r] = ansi.Truncate(rows[r], x, "") + "\x1b[m" + b + "\x1b[m" + ansi.TruncateLeft(rows[r], x+bw, "")
		}
	}
	return strings.Join(rows, "\n")
}
