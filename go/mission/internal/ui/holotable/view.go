package holotable

import (
	"cmp"
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
	clockport "mission.local/prototype/internal/ports/clock"
)

const (
	// composerRows is a composer box: a border above and below one text row.
	composerRows = 3
	// headRows is a pane's header box: its top edge, the title row, a
	// divider, one section row, and its bottom edge.
	headRows = 5
	// minWidth and minHeight are the smallest frame drawn; below them the
	// program asks for a larger terminal instead of breaking the frame.
	minWidth, minHeight = 40, 10
	// groupWindow is how close two messages by one author must be for the
	// second to join the first's group, with no header of its own.
	groupWindow = 5 * time.Minute
	// workspace is the name in the sidebar's header.
	workspace = "holotable"
)

// View draws the frame Update settled; it changes no state.
func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	// All motion, not cell motion: hover selects a message, and cell motion
	// reports motion only while a button is held.
	v.MouseMode = tea.MouseModeAllMotion
	return v
}

// listRows is the height of the thread list: the frame less the shared
// header box, the side pane's title row, and the Reply composer's dock. The
// task card has no composer.
func (m *Model) listRows() int {
	if m.view.kind == entryTasks {
		if m.sheet() {
			return max(1, m.height-1)
		}
		if _, mainW, _ := m.settled(); mainW == 0 {
			return max(1, m.height-m.headH()) // the header box carries its title
		}
		return max(1, m.height-m.headH()-1)
	}
	_, _, threadW := m.columns()
	dock := len(m.dock(max(0, threadW-m.threadEdge()), true))
	if m.sheet() {
		return max(1, m.height-1-len(m.threadPin)-dock)
	}
	return max(1, m.height-m.headH()-1-len(m.threadPin)-dock)
}

// headH is the height of every pane's header box: the main pane's, which
// grows by the task tabs' chip rows, and never less than headRows. The
// sidebar and the thread or task pane pad theirs to it, so the boxes'
// bottom edges line up across the frame.
func (m *Model) headH() int { return max(headRows, len(m.mainHead)) }

// mainRows is the height of the main list: the frame less its header, which
// grows by the tabs and chips rows, and the composer. The tasks view has no
// composer; its / filter takes the composer's rows while it is open.
func (m *Model) mainRows() int {
	head := max(headRows, len(m.mainHead))
	if m.view.kind == entryTasks {
		rows := m.height - head
		if m.mode == ModeFilter || m.mode == ModeJump || m.mode == ModeLabel {
			rows -= composerRows
		}
		if m.taskHeadShown() {
			rows -= taskHeadRows // the column headers stay put above the scrolling list
		}
		return max(1, rows)
	}
	if (m.view.kind == entryTickets || m.view.kind == entryNotes) && m.mode == ModeNormal {
		return max(1, m.height-head)
	}
	w, _ := m.dockCols()
	return max(1, m.height-head-len(m.dock(w, false)))
}

// sideRows is the height of the sidebar's list: inside its border, under
// its header.
func (m *Model) sideRows() int { return max(0, m.height-m.headH()-1) }

// sync sizes the viewports and the composer, renders each pane's lines from
// the current state, and scrolls each so its cursor is visible. Update calls
// it after every message, so scroll state never changes during View.
func (m *Model) sync() {
	m.height = m.rows - m.footRows()
	m.at = now()
	if !m.maxable() {
		m.threadMax = false
	}
	mainBottom, threadBottom := m.mainVP.YOffset()+m.mainVP.Height(), m.threadVP.YOffset()+m.threadVP.Height()
	keep := m.keepBottom
	m.keepBottom = false
	sideW, _, threadW := m.columns()
	mainW := m.mainLaid()
	// The composers first: their rows set the lists' heights.
	dockW, _ := m.dockCols()
	fitComposer(&m.composer, dockW-6-m.sendW(), m.draftRows(), &m.mainFit)
	fitComposer(&m.reply, threadW-m.threadEdge()-6-m.sendW(), m.draftRows(), &m.replyFit)

	if m.view.kind == entryTasks {
		m.syncTaskRows()
	}
	m.mainHead = nil
	if mainW+threadW > 0 {
		m.mainHead = m.mainHeadLines(m.width - sideW) // over the main and thread panes
	}

	sideW = m.sidePaneW()
	setSize(&m.sideVP, sideW-2, m.sideRows())
	lines, start, end := m.sidebarLines(sideW - 2)
	m.sideContent = lines
	m.sideVP.SetContentLines(lines)
	ensureVisible(&m.sideVP, start, end)

	setSize(&m.mainVP, mainW, m.mainRows())
	lines, m.mainStarts, start, end = m.mainLines(mainW)
	m.mainContent = lines
	m.mainVP.SetContentLines(lines)
	if m.wantMainAt != nil {
		m.mainVP.SetYOffset(start - *m.wantMainAt)
		m.wantMainAt = nil
	}
	m.scroll(&m.mainVP, &m.freeMain, false, keep, mainBottom, start, end)
	m.mainSelAt = start - m.mainVP.YOffset()

	tw := max(0, threadW-m.threadEdge())
	m.threadPin = nil
	if m.view.kind == entryTasks {
		setSize(&m.threadVP, tw, m.listRows())
		m.threadText, m.threadStarts = m.detailLines(tw), nil
		m.threadVP.SetContentLines(m.threadText)
		m.detail.off = max(0, min(m.detail.off, len(m.threadText)-m.threadVP.Height()))
		m.threadVP.SetYOffset(m.detail.off)
	} else {
		var rootEnd int
		if m.commsMission() != "" {
			m.threadPin = m.missionPin(tw, m.height*3/5)
			lines, m.threadStarts, start, end = m.missionTalk(tw)
		} else {
			lines, m.threadStarts, start, end, rootEnd = m.threadLines(tw)
		}
		if m.sheet() && len(m.thread) > 0 && rootEnd > 0 {
			lines, start, end = m.pinRoot(lines, rootEnd, tw, start, end)
		}
		setSize(&m.threadVP, tw, m.listRows())
		m.threadText = lines
		m.threadVP.SetContentLines(lines)
		if m.wantThreadAt != nil && len(m.thread) > 0 {
			m.threadVP.SetYOffset(start - *m.wantThreadAt)
			m.wantThreadAt = nil
		}
		if end > 0 || m.freeThread != nil {
			m.scroll(&m.threadVP, &m.freeThread, true, keep, threadBottom, max(0, start), end)
		}
		m.threadSelAt = start - m.threadVP.YOffset()
	}

	noteW := dockW
	if m.promptOnSheet() || m.acting != nil && m.covered() {
		_, _, noteW = m.settled()
		noteW -= m.threadEdge()
	}
	filterW := noteW - lg.Width(m.filter.Prompt) - 7
	if m.promptMark() != "" {
		filterW -= sendCols
	}
	m.filter.SetWidth(max(1, filterW))
	m.composer.Placeholder = m.placeholder()
	m.reply.Placeholder = "Reply…"
	if to := m.addressee(true); m.commsMission() != "" {
		m.reply.Placeholder = "Message " + cmp.Or(to, "the captain")
	} else if to != "" {
		m.reply.Placeholder = "Reply to " + to
	}
	if m.commsMission() == "" && m.threadDecisionWaiting() {
		m.reply.Placeholder += " · a answers"
	}

	if m.help {
		body, _ := m.helpBody()
		m.helpOff = max(0, min(m.helpOff, len(body)-m.helpRows()))
	}
	m.syncViewer()
}

func (m *Model) scroll(vp *viewport.Model, free **int, thread, keep bool, bottom, start, end int) {
	pinned := m.phone() && m.mode == ModeInsert && m.replying == thread
	if keep && (*free != nil || !pinned) {
		off := bottom - vp.Height()
		*free = &off
	}
	switch {
	case *free != nil:
		vp.SetYOffset(**free)
		off := vp.YOffset()
		*free = &off
	case pinned:
		vp.GotoBottom()
	default:
		ensureVisible(vp, start, end)
	}
}

func (m *Model) scroller(p Pane) (*viewport.Model, **int) {
	if p == PaneThread {
		return &m.threadVP, &m.freeThread
	}
	return &m.mainVP, &m.freeMain
}

func setSize(vp *viewport.Model, w, h int) {
	vp.SetWidth(max(0, w))
	vp.SetHeight(max(0, h))
}

// ensureVisible scrolls vp so lines [start, end) show, preferring the start
// when the block is taller than the view.
func ensureVisible(vp *viewport.Model, start, end int) {
	y, h := vp.YOffset(), vp.Height()
	switch {
	case end-start > h || start < y:
		vp.SetYOffset(start)
	case end > y+h:
		vp.SetYOffset(end - h)
	}
}

// window is the h lines of content that vp shows, each exactly w columns;
// rows past the content are filled by blank.
func window(content []string, vp viewport.Model, w, h int, blank string) []string {
	out := make([]string, h)
	y := vp.YOffset()
	for i := range out {
		if j := y + i; j >= 0 && j < len(content) {
			out[i] = fit(content[j], w)
		} else {
			out[i] = blank
		}
	}
	return out
}

// Render draws the whole frame: exactly width columns by height rows.
func (m *Model) Render() string {
	return strings.Join(append([]string{m.upper()}, m.foot()...), "\n")
}

func (m *Model) upper() string {
	if m.width < minWidth || m.height < minHeight {
		msg := fmt.Sprintf("holotable needs %dx%d; this terminal is %dx%d", minWidth, minHeight, m.width, m.height)
		return lg.Place(max(1, m.width), max(1, m.height), lg.Center, lg.Center, fit(msg, max(1, m.width)))
	}
	if m.viewer != nil {
		return m.viewerFrame()
	}
	sideW, mainW, threadW := m.columns()
	side := make([]string, m.height)
	if sideW > 0 {
		full := m.sidePaneW()
		side = m.sidebarPane(full, m.height)
		if sideW < full {
			for i := range side {
				side[i] = cut(side[i], full-sideW, full)
			}
		}
	}
	// Like Slack, one header box spans the main pane and the thread pane;
	// under it the two sit side by side, split by a divider that starts on
	// the row under the box, without joining its border (so the divider's
	// focus colour never changes the box's), and runs to the last row.
	headH := m.headH()
	bodyH := max(0, m.height-headH)
	var main, thread []string
	if mainW > 0 && !m.onMissions() {
		laid := m.mainLaid()
		main = m.mainPane(laid, bodyH)
		if laid > mainW {
			for i := range main {
				main[i] = cut(main[i], 0, mainW)
			}
		}
	}
	tw := threadW - m.threadEdge()
	if threadW > 0 && !m.sheet() {
		if m.view.kind == entryTasks {
			thread = m.taskPane(tw, bodyH)
		} else {
			thread = m.threadPane(tw, bodyH)
		}
	}
	head := m.mainHead
	if m.onMissions() && mainW+threadW > 0 {
		head, main, thread, headH = nil, m.missionsPane(m.width-sideW, m.missionRows())[:m.height], nil, 0
	}
	split := main != nil && thread != nil
	divider := m.pal.fg(m.dividerColor()).Render("│")
	rows := make([]string, m.height)
	for i := range rows {
		rows[i] = side[i]
		if i < headH {
			if i < len(head) {
				rows[i] += head[i]
			} else {
				rows[i] += strings.Repeat(" ", m.width-sideW)
			}
			continue
		}
		if main != nil {
			rows[i] += main[i-headH]
		}
		if split {
			rows[i] += divider
		}
		if thread != nil {
			rows[i] += thread[i-headH]
		}
	}
	if m.sheet() && threadW > 0 {
		m.overSheet(rows, threadW)
	}
	if dw := m.drawerShown(); dw > 0 {
		// The drawer slides in from the left: its right dw columns show.
		full := m.sidePaneW()
		for i, line := range m.sidebarPane(full, m.height) {
			rows[i] = cut(line, full-dw, full) + m.scrim(cut(rows[i], 0, m.width-dw), m.width-dw)
		}
	}
	frame := strings.Join(rows, "\n")
	if m.runPick != nil {
		frame = m.overlay(frame, m.runPickBox())
	}
	if m.decisions != nil {
		if box, bottom := m.decisionBox(); bottom {
			frame = m.overlayBottom(frame, box)
		} else {
			frame = m.overlay(frame, box)
		}
	}
	if m.actions != nil {
		_, _, _, box := m.actionsBox()
		frame = m.overlay(frame, strings.Join(box, "\n"))
	}
	if m.archiving != nil {
		frame = m.overlay(frame, m.archiveBox())
	}
	if m.projForm != nil {
		frame = m.overlay(frame, m.projFormBox())
	}
	if m.projImport != nil {
		frame = m.overlay(frame, m.projImportBox())
	}
	if m.help {
		frame = m.overlay(frame, m.helpBox())
	}
	return frame
}

// dividerColor is the main/side divider's colour: the focused border's
// while the thread pane or the card has focus.
func (m *Model) dividerColor() color.Color {
	if m.focus == PaneThread {
		return m.pal.frameFocus
	}
	return m.pal.frame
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

// cut is columns [from, to) of a styled line, exactly to-from wide: a wide
// glyph across from is blanked, one across to is dropped and padded.
func cut(s string, from, to int) string {
	n := to - from
	c := ansi.Cut(s, from, to)
	if over := lg.Width(c) - n; over > 0 {
		c = ansi.TruncateLeft(c, over, "")
		c = strings.Repeat(" ", max(0, n-lg.Width(c))) + c
	}
	return fit(c, n)
}

// box draws a rounded border of exactly w by h around body, with the title
// set into the top edge. The focused box carries the accent border and title.
func (m *Model) box(w, h int, title, body string, focused bool) string {
	if w < 4 || h < 2 {
		return lg.NewStyle().Width(max(0, w)).Height(max(0, h)).Render("")
	}
	ink := m.pal.muted
	if focused {
		ink = m.pal.title
	}
	es := m.pal.fg(m.frameColor(focused))
	label := ""
	if title != "" && w > 6 {
		label = " " + ansi.Truncate(title, w-6, "…") + " "
	}
	top := es.Render("╭─") + m.pal.fg(ink).Bold(focused).Render(label) +
		es.Render(strings.Repeat("─", max(0, w-3-lg.Width(label)))+"╮")
	rows := strings.Split(body, "\n")
	lines := []string{top}
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(rows) {
			line = rows[i]
		}
		lines = append(lines, es.Render("│")+" "+fit(line, w-4)+" "+es.Render("│"))
	}
	lines = append(lines, es.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(lines, "\n")
}

// frameColor is a border's colour: brighter on the focused pane.
func (m *Model) frameColor(focused bool) color.Color {
	if focused {
		return m.pal.frameFocus
	}
	return m.pal.frame
}

// titleStyle is a pane title: bright and bold inside its box; the box's
// border says which pane has focus.
func (m *Model) titleStyle(bool) lg.Style {
	return m.pal.fg(m.pal.title).Bold(true)
}

// edges are a box's horizontal edges, w columns: top, divider, bottom.
func (m *Model) edge(w int, left, right string, focused bool) string {
	return m.pal.fg(m.frameColor(focused)).Render(left + strings.Repeat("─", max(0, w-2)) + right)
}

// bottomEdge is a box's bottom edge, w columns, with note set into it at
// the right, cut with … when it does not fit.
func (m *Model) bottomEdge(w int, note string, focused bool) string {
	return m.bottomEdgeAt(w, w, note, focused)
}

// bottomEdgeAt is bottomEdge with note set at the right of the first upTo
// columns: left of the column the divider runs under, so the two never collide.
func (m *Model) bottomEdgeAt(w, upTo int, note string, focused bool) string {
	if upTo < w && note != "" {
		left := ansi.Truncate(m.bottomEdge(upTo+1, note, focused), upTo, "") // less its ╯
		return left + m.pal.fg(m.frameColor(focused)).Render(strings.Repeat("─", w-upTo-1)+"╯")
	}
	es := m.pal.fg(m.frameColor(focused))
	inner := w - 2
	if note == "" || inner < 8 {
		return m.edge(w, "╰", "╯", focused)
	}
	if lg.Width(note)+4 > inner {
		note = ansi.Truncate(note, inner-4, "…")
	}
	left := inner - lg.Width(note) - 3
	return es.Render("╰"+strings.Repeat("─", left)+" ") + note + es.Render(" ─╯")
}

// headBox is a pane's header: a rounded box w columns wide and headH rows
// high, holding the title row, a divider, then the sections, each row w-2
// columns. Blank rows pad it so the boxes' bottom edges line up across the
// frame; note, when set, sits in the bottom edge.
func (m *Model) headBox(w int, title string, sections []string, focused bool, note string) []string {
	if w < 4 {
		out := make([]string, max(headRows, 4+len(sections)))
		for i := range out {
			out[i] = strings.Repeat(" ", max(0, w))
		}
		return out
	}
	es := m.pal.fg(m.frameColor(focused))
	row := func(s string) string { return es.Render("│") + fit(s, w-2) + es.Render("│") }
	lines := []string{m.edge(w, "╭", "╮", focused), row(title), m.edge(w, "├", "┤", focused)}
	for _, sec := range sections {
		lines = append(lines, row(sec))
	}
	for len(lines) < m.headH()-1 {
		lines = append(lines, row(""))
	}
	return append(lines, m.bottomEdgeAt(w, m.noteUpTo(w), note, focused))
}

// noteUpTo is how far along a header box of w columns its notice may sit:
// left of the divider's column when the thread pane or card is beside the main
// pane.
func (m *Model) noteUpTo(w int) int {
	if _, mainW, threadW := m.columns(); mainW > 0 && threadW > 0 && mainW < w {
		return mainW
	}
	return w
}

// notice is the transient message or the outstanding error, styled, for the
// one place it shows: the bottom edge of the main pane's header box, or of
// the card's when the card covers the main pane.
func (m *Model) notice() string {
	if err := m.Err(); err != nil {
		return m.pal.fg(m.pal.alert).Render(oneRow(errorText(err)))
	}
	if m.flash != "" {
		return m.pal.fg(m.pal.grey2).Render(oneRow(m.flash))
	}
	return ""
}

func oneRow(s string) string { return strings.ReplaceAll(s, "\n", " ") }

// composerBox is a composer: a rounded box one column in from each side,
// its inside a solid fill, one row per line of body.
func (m *Model) composerBox(w int, body string, focused bool, send string) []string {
	bw := max(4, w-2)
	es := m.pal.fg(m.frameColor(focused))
	rows := []string{m.edge(bw, "╭", "╮", focused)}
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		text := fit(line, bw-4)
		if send != "" {
			mark := "  "
			if i == len(lines)-1 {
				mark = " " + send
			}
			text = fit(line, bw-4-sendCols) + mark
		}
		rows = append(rows, es.Render("│")+paint(" "+text+" ", bw-2, m.pal.solid)+es.Render("│"))
	}
	rows = append(rows, m.edge(bw, "╰", "╯", focused))
	for i := range rows {
		rows[i] = fit(" "+rows[i], w)
	}
	return rows
}

// sidebarPane is Slack's left rail in a rounded border, on the terminal's
// own background: the workspace and the acting actor, a divider in line
// with the panes' header boxes, then Inbox, Tasks and the sections. "? help"
// sits in the border's bottom edge.
func (m *Model) sidebarPane(w, h int) []string {
	focused := m.focus == PaneSidebar
	es := m.pal.fg(m.frameColor(focused))
	inner := w - 2
	row := func(s string) string { return es.Render("│") + fit(s, inner) + es.Render("│") }
	lines := []string{
		m.edge(w, "╭", "╮", focused),
		row(" " + m.titleStyle(focused).Render(workspace)),
		row(" " + m.badge(m.actor) + " " + m.pal.fg(m.pal.text).Render(ansi.Truncate(m.who(m.actor), max(1, inner-2-pillW-1), "…"))),
	}
	if m.drawer() {
		lines = append(lines[:1], m.drawerHead(w, row)...)
	}
	for len(lines) < m.headH()-1 {
		lines = append(lines, row(""))
	}
	lines = append(lines, m.edge(w, "├", "┤", focused))
	for _, r := range window(m.sideContent, m.sideVP, inner, m.sideRows(), strings.Repeat(" ", inner)) {
		lines = append(lines, es.Render("│")+r+es.Render("│"))
	}
	lines = append(lines, m.bottomEdge(w, m.pal.fg(m.pal.muted).Render("? help"), focused))
	if len(lines) > h {
		lines = append(lines[:h-1], lines[len(lines)-1])
	}
	return lines
}

// sidebarLines renders the sidebar rows and returns the selected row's span.
// A section header shows ▾ or ▸. An unread row is bold and bright, a read
// one muted, and its count is a pill at the right edge with at least one
// space before it; a long name is truncated before that space, never into
// the pill. The selected row is a full-width bar.
func (m *Model) sidebarLines(w int) ([]string, int, int) {
	lines := make([]string, 0, len(m.side))
	for i, r := range m.side {
		selected := i == m.sideCur && r.selectable()
		line := m.sideRowText(r, w, selected)
		if selected {
			line = m.selected(line, w, m.focus == PaneSidebar)
		} else {
			line = fit(line, w)
		}
		lines = append(lines, line)
	}
	return lines, m.sideCur, m.sideCur + 1
}

// selected lays the selection bar under a line w columns wide: bg5 in the
// focused pane, bg3 elsewhere, with its greys brightened to keep contrast.
func (m *Model) selected(line string, w int, focused bool) string {
	if !focused {
		// The unfocused bar is bg3, a mention's own fill, and a shade from
		// the tags' fill: those step up to bg5 so they keep a fill. On the
		// focused bar (bg5) both read as a shade darker.
		return paint(m.pal.raise(m.pal.lift(line)), w, m.pal.selDim)
	}
	return paint(m.pal.lift(line), w, m.pal.selBg)
}

// unreadText is a sidebar count: "99+" past 99, and "n+" when a channel's
// count stopped at the read limit.
func (m *Model) unreadText(r sideRow) string {
	switch {
	case r.waiting > 0:
		return fmt.Sprint(r.waiting)
	case r.unread > 99:
		return "99+"
	case r.kind == entryChannel && m.unreadMore(r.path):
		return fmt.Sprintf("%d+", r.unread)
	}
	return fmt.Sprintf("%d", r.unread)
}

// sideRowText is one sidebar row's text, exactly w columns, without its
// background.
func (m *Model) sideRowText(r sideRow, w int, selected bool) string {
	var lead, label string
	switch r.kind {
	case entryHeading:
		return m.pal.fg(m.pal.faint).Render("     " + r.label)
	case entryCommsMission:
		c, _ := m.missionCardOf(r.path)
		lead, label = "     "+m.cardMark(c)+" ", r.label
	case entryGroup:
		caret := "▾"
		if r.folded {
			caret = "▸"
		}
		lead, label = " "+caret+" ", r.label
		if r.finished {
			lead = "   " + caret + " "
		}
	case entryInbox:
		lead, label = "  @ ", r.label
	case entryThreads:
		lead, label = "  ↳ ", r.label
	case entryTasks:
		lead, label = "  ◉ ", r.label
	case entryMissions:
		lead, label = "  ◆ ", r.label
	case entryTickets:
		lead, label = "  ▤ ", r.label
	case entryScheduled:
		lead, label = "  ⏲ ", r.label
	case entryProjects:
		lead, label = "  ▣ ", r.label
	case entryClones:
		lead, label = "  ≋ ", r.label
	default:
		lead, label = "   ", r.label
	}
	if r.followed {
		lead = " ★ "
	}
	style := m.pal.fg(m.pal.muted) // a read channel: grey1
	switch {
	case r.kind == entryGroup && !r.finished:
		style = m.pal.fg(m.pal.grey2)
	case r.archived:
		style = m.pal.fg(m.pal.faint)
	case r.unread > 0:
		style = m.pal.fg(m.pal.bright).Bold(true)
	case r.kind == entryInbox || r.kind == entryThreads || r.kind == entryTasks || r.kind == entryScheduled || r.kind == entryProjects || r.kind == entryClones || r.kind == entryMissions || r.kind == entryTickets:
		style = m.pal.fg(m.pal.text)
	}
	if selected {
		style = style.Foreground(m.pal.bright)
	}
	badge := ""
	if r.waiting > 0 {
		badge = m.pill(m.pal.decision, m.pal.pillText, true, fmt.Sprint(r.waiting))
	} else if r.unread > 0 {
		badge = m.roundPill(m.unreadText(r))
	} else if r.kind == entryScheduled && r.count > 0 {
		badge = m.pill(m.pal.solid, m.pal.text, true, fmt.Sprint(r.count))
	} else if g := missionStatusGlyph(r.status); g != "" && !r.archived {
		badge = m.statusColor(r.status).Render(g) + " "
	} else if r.count > 0 {
		// Board's open-task count is plain text, not an unread pill.
		badge = m.pal.fg(m.pal.muted).Render(fmt.Sprintf("%d ", r.count))
	}
	room := w - lg.Width(lead) - 1 // one column of right margin
	if badge != "" {
		room -= lg.Width(badge) + 1 // and one space before the badge
	}
	// A private channel says so after its name; the name is cut first.
	mark := ""
	if r.private {
		mark = m.pal.fg(m.pal.muted).Render(" private")
		if room-lg.Width(mark) < 4 {
			mark = ""
		}
	}
	name := style.Render(ansi.Truncate(label, max(1, room-lg.Width(mark)), "…")) + mark
	line := lead + name
	if badge != "" {
		line = fit(line, w-1-lg.Width(badge)) + badge
	}
	return line
}

// Half circles round off a pill's ends.
const (
	pillCapLeft  = "\ue0b6"
	pillCapRight = "\ue0b4"
)

// roundPill is an unread count as a red pill with round ends.
func (m *Model) roundPill(text string) string {
	return m.pill(m.pal.badge, m.pal.pillText, true, text)
}

// Half-block ends for a tag: the fill's inner side meets the text.
const (
	tagEndLeft  = "▐"
	tagEndRight = "▌"
)

// tag draws text on a solid fill with half-block ends, the same width as a
// pill: labels, chips and the card's buttons. Round pills are kept for
// alerts and users.
func (m *Model) tag(bg, fg color.Color, bold bool, text string) string {
	ends := m.pal.fg(bg)
	return ends.Render(tagEndLeft) +
		lg.NewStyle().Background(bg).Foreground(fg).Bold(bold).Render(text) +
		ends.Render(tagEndRight)
}

// pill draws text on a solid fill with round ends, two cells wider than
// the text: unread counts, ↓ N new, role badges and mentions.
func (m *Model) pill(bg, fg color.Color, bold bool, text string) string {
	if !m.gfx.powerline {
		return m.tag(bg, fg, bold, text)
	}
	caps := m.pal.fg(bg)
	return caps.Render(pillCapLeft) +
		lg.NewStyle().Background(bg).Foreground(fg).Bold(bold).Render(text) +
		caps.Render(pillCapRight)
}

// paneHead is the main pane's title and subtitle in w columns: the channel's
// name and its path, thread and message counts, like a Slack channel header.
// The counts stay whole; the path is truncated first.
func (m *Model) paneHead(w int) (string, string) {
	if !m.opened {
		return "holotable", "loading…"
	}
	var title, sub string
	switch m.view.kind {
	case entryInbox:
		title, sub = "@ Inbox", m.inboxFilterLabel()
	case entryThreads:
		title, sub = "↳ Tags", "unread in followed threads, then ★ watched ones"
	case entryFollowThread:
		title, sub = "★ Thread #"+m.view.path, "followed thread"
	case entryNotes:
		return m.commsName(m.view.path) + m.pal.fg(m.pal.muted).Bold(false).Render(" · memory"), m.notesHint()
	case entryScheduled:
		title, sub = "⏲ Scheduled", m.keyHint("enter cancels, edits or repeats one")
	case entryTickets:
		if _, ok := m.openTicket(); ok {
			return "▤ " + m.tickets.open, m.ticketsSub()
		}
		return "▤ Tickets", m.ticketsSub()
	case entryProjects:
		return "▣ Projects", m.projectsSub()
	case entryClones:
		title, sub = "≋ Clones", clonesWindows[m.clones.window]+m.keyHint(" · w range · h l turn · + - zoom · o open agent · ? keys")
	default:
		if m.onComms() {
			return m.commsName(m.view.path) + m.pal.fg(m.pal.muted).Bold(false).Render(" · Cody"), m.commsSummary()
		}
		title = "# " + channelName(m.view.path)
		if m.view.path != channelName(m.view.path) {
			sub = m.view.path
		}
	}
	if m.loading {
		return title, "loading…"
	}
	if m.view.kind == entryClones {
		return title, sub
	}
	counts := plural(len(m.items), "message", "messages")
	if m.view.kind == entryChannel {
		counts = plural(len(m.items), "thread", "threads") + " · " + plural(len(m.posts), "message", "messages")
	}
	if sub == "" {
		return title, counts
	}
	if room := w - 1 - lg.Width(" · "+counts); room >= 4 {
		sub = ansi.Truncate(sub, room, "…")
	}
	return title, sub + " · " + counts
}

func (m *Model) placeholder() string {
	if m.onComms() {
		return "Message Cody"
	}
	if to := m.addressee(false); m.opened && to != "" {
		return "Message " + to
	}
	if m.opened && m.view.kind == entryChannel {
		return "Message #" + channelName(m.view.path)
	}
	return "Open a channel to write"
}

// mainPane is the message list and the composer, under the shared header
// box; the tasks view has no composer.
func (m *Model) mainPane(w, h int) []string {
	var lines []string
	if m.view.kind == entryTasks && m.taskHeadShown() {
		lines = append(lines, fit(m.taskHead, w))
	}
	list := window(m.mainContent, m.mainVP, w, m.mainRows(), strings.Repeat(" ", w))
	m.arrivalPill(list, len(m.arrivedMain), w)
	dw, inset := m.dockCols()
	over := func(list []string, draw func([]string)) {
		box := make([]string, len(list))
		draw(box)
		for i, row := range box {
			if row != "" {
				list[i] = fit(strings.Repeat(" ", inset)+row, w)
			}
		}
	}
	switch {
	case m.mode == ModeJump:
		over(list, func(l []string) { m.listBox(l, dw, m.jumpRows(), m.jump.sel) })
		lines = append(lines, list...)
		lines = append(lines, indent(m.composerBox(dw, m.filter.View(), true, m.promptMark()), inset, w)...)
	case m.mode == ModeFilter || m.mode == ModeLabel:
		lines = append(lines, list...)
		lines = append(lines, indent(m.composerBox(dw, m.filter.View(), true, m.promptMark()), inset, w)...)
	case m.view.kind != entryTasks && m.view.kind != entryClones && m.view.kind != entryTickets && m.view.kind != entryNotes:
		over(list, func(l []string) { m.popup(l, dw, false) })
		lines = append(lines, list...)
		lines = append(lines, indent(m.dock(dw, false), inset, w)...)
	default:
		lines = append(lines, list...)
	}
	return pad(lines, w, h)
}

// threadPane is Slack's thread flyout under the shared header box, w
// columns: a "Thread" title row with "esc close", the root and its replies,
// and the reply composer.
func (m *Model) threadPane(w, h int) []string {
	hint := "m max · "
	if m.threadMax {
		hint = "m restore · "
	}
	title := "Thread"
	if m.commsMission() != "" {
		name, state := m.missionTitle()
		title = ansi.Truncate(name, max(1, w-lg.Width(state)-14), "…") + " " + state
	}
	lines := append([]string{m.hintedTitle(title, w, m.focus == PaneThread, hint)}, m.threadPin...)
	list := window(m.threadText, m.threadVP, w, m.listRows(), strings.Repeat(" ", w))
	m.arrivalPill(list, len(m.arrivedThread), w)
	m.popup(list, w, true)
	lines = append(lines, list...)
	lines = append(lines, m.dock(w, true)...)
	return pad(lines, w, h)
}

// closeTitle is a flyout's title row, w columns: the title, bold, and
// "esc close" muted at the right when it fits, as Slack's "Thread ×".
func (m *Model) closeTitle(title string, w int, focused bool, note ...string) string {
	return m.hintedTitle(title, w, focused, "", note...)
}

func (m *Model) hintedTitle(title string, w int, focused bool, keys string, note ...string) string {
	head := " " + m.titleStyle(focused).Render(title)
	for _, n := range note {
		if n != "" {
			head += m.pal.fg(m.pal.muted).Render(" · " + n)
		}
	}
	for _, h := range []string{keys + "esc close ", "esc close "} {
		if hint := m.pal.fg(m.pal.muted).Render(h); lg.Width(head)+2+lg.Width(hint) <= w {
			head = fit(head, w-lg.Width(hint)) + hint
			break
		}
	}
	return fit(head, w)
}

// pad cuts or pads lines to exactly h rows of w columns.
func pad(lines []string, w, h int) []string {
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", max(0, w)))
	}
	return lines[:h]
}

// arrivalPill sets "↓ N new" at the right of a list's last row when n live
// posts arrived below the visible rows; G or scrolling clears it.
func (m *Model) arrivalPill(list []string, n, w int) {
	if n == 0 || len(list) == 0 {
		return
	}
	pill := m.pill(m.pal.newLine, m.pal.pillText, true, fmt.Sprintf("↓ %d new", n))
	if lg.Width(pill)+1 > w {
		return
	}
	last := len(list) - 1
	list[last] = fit(ansi.Truncate(list[last], w-lg.Width(pill)-1, ""), w-lg.Width(pill)-1) + pill + " "
}

// look is how one message is drawn.
type look struct {
	grouped  bool     // joins the group above: no avatar and no header
	selected bool     // tinted across the pane
	focused  bool     // the tint of a focused pane
	inThread bool     // drawn in the thread pane
	tail     []string // muted context after the time
	quote    string   // a quoted message, above the body
	summary  string   // the thread summary line, under the body
	mark     string
	chat     bool
	bare     bool
}

// gutter is the avatar column's width: a cell of margin, the role badge
// pill, and the one-cell gap a pill keeps before text, at every width, so
// the name and the body start in the same column. A grouped line's time
// fits in it.
func gutter(int) int { return pillW + 2 }

// message renders one message Slack style, each line exactly w columns: the
// avatar in the gutter, the bold author and muted time, then the body
// indented under the name, the labels as badges after it, and the thread
// summary. A grouped message has no avatar or header; selected, its time
// shows in the gutter.
func (m *Model) message(msg bus.Message, w int, l look) []string {
	if l.chat {
		return m.chatMessage(msg, w, l)
	}
	g := gutter(w)
	textW := max(1, w-g-1)
	blank := strings.Repeat(" ", g)
	var out []string
	if !l.grouped {
		head := m.header(msg, textW, l.tail)
		out = append(out, " "+m.avatar(msg.Author)+strings.Repeat(" ", g-1-pillW)+head[0])
		for _, line := range head[1:] {
			out = append(out, blank+line)
		}
	}
	if l.quote != "" {
		out = append(out, blank+l.quote)
	}
	body := m.revisionMarks(msg, m.collapse(msg, textW, l), textW)
	// The labels follow the text two cells on, and wrap tag by tag, one
	// cell apart, so none is cut where the pane is narrow.
	tags := m.labels(msg)
	if l.bare {
		tags = nil
	}
	if l.mark != "" {
		tags = append(tags, l.mark)
	}
	if len(tags) > 0 {
		last, sep := len(body)-1, "  "
		if lg.Width(body[last])+2+lg.Width(tags[0]) > textW {
			body, last, sep = append(body, ""), last+1, ""
		}
		for _, tag := range tags {
			if body[last] != "" && lg.Width(body[last])+lg.Width(sep)+lg.Width(tag) > textW {
				body, last, sep = append(body, ""), last+1, ""
			}
			body[last] += sep + tag
			sep = " "
		}
	}
	body = append(body, m.attachmentRows(m.chipFiles(msg), textW)...)
	body = append(body, m.imageRows(msg, textW)...)
	body = append(body, m.unfurlRows(msg, textW)...)
	body = append(body, m.reactionRows(msg, textW)...)
	for _, line := range body {
		out = append(out, blank+line)
	}
	if l.summary != "" {
		out = append(out, blank+l.summary)
	}
	if l.grouped && l.selected && g >= 6 {
		out[0] = m.pal.fg(m.pal.muted).Render(fmt.Sprintf("%*s ", g-1, hhmm(msg.CreatedAt))) + ansi.TruncateLeft(out[0], g, "")
	}
	for i, line := range out {
		if l.selected {
			out[i] = m.selected(line, w, l.focused)
		} else {
			out[i] = fit(line, w)
		}
	}
	return out
}

// wrapWords wraps plain text to w columns at word boundaries; no word that
// fits is split, so a mention such as @trooper-bus-store-1 is never broken
// at its hyphens and is highlighted whole on its line. A mention wider than
// w goes on a line of its own, truncated with …, so its pill is never split
// across lines. Any other word wider than w is cut.
//
// extra, when given, is the cells a word takes beyond its text once drawn:
// a mention pill's two round ends.
func wrapWords(text string, w int, extra ...func(string) int) []string {
	var more func(string) int
	if len(extra) > 0 {
		more = extra[0]
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		var words []word
		for _, f := range strings.Fields(para) {
			words = append(words, word{{text: f}})
		}
		for _, line := range wrapSpans(words, w, more) {
			out = append(out, joinWords(line))
		}
	}
	return out
}

// mentionCaps is the extra cells each word of msg takes when drawn: two
// for every @token in it that resolves to one of msg's mentions, since a
// mention is a pill with round ends.
func (m *Model) mentionCaps(msg bus.Message) func(string) int {
	if len(msg.Mentions) == 0 {
		return nil
	}
	return func(word string) int {
		n := 0
		for _, loc := range mentionToken.FindAllStringSubmatchIndex(word, -1) {
			if id, _ := m.mentionID(msg, word, loc[4], loc[5]); id != "" {
				n += 2
			}
		}
		return n
	}
}

// header is a message's bold author and muted time in w columns, then tail,
// whose items wrap onto further lines of w columns rather than being cut.
// The author is the full profile; in a cross-mission channel a captain,
// trooper, judge or scout also names its mission, muted, and another user's actor
// says "via user". The time always stays whole: "via user" goes first, then
// the mission, then the profile is truncated.
func (m *Model) header(msg bus.Message, w int, tail []string) []string {
	// Every message sits under a day divider, so the time is the clock alone.
	t := m.pal.fg(m.pal.muted).Render(hhmm(msg.CreatedAt))
	profile, via, mission := m.crewName(msg.Author, msg.Channel), m.via(msg.Author), missionSuffix(msg.Author, msg.Channel)
	name, mu := m.pal.fg(m.pal.bright).Bold(true), m.pal.fg(m.pal.muted)
	var head string
	switch {
	case lg.Width(profile+mission+via)+2+lg.Width(t) <= w:
		head = name.Render(profile)
		if mission+via != "" {
			head += mu.Render(mission + via)
		}
	case lg.Width(profile+mission)+2+lg.Width(t) <= w:
		head = name.Render(profile)
		if mission != "" {
			head += mu.Render(mission)
		}
	default:
		head = name.Render(ansi.Truncate(profile, max(1, w-2-lg.Width(t)), "…"))
	}
	head += "  " + t
	lines := []string{head}
	for _, x := range tail {
		last := &lines[len(lines)-1]
		sep := "  "
		if *last == "" {
			sep = ""
		}
		if lg.Width(*last)+lg.Width(sep)+lg.Width(x) > w && *last != "" {
			lines = append(lines, "")
			last, sep = &lines[len(lines)-1], ""
		}
		*last += sep + ansi.Truncate(x, w, "…")
	}
	return lines
}

// summary is a thread root's Slack thread line: the reply authors' role
// badges, "N replies" in link colour, "N new" for replies not seen yet,
// and the last reply's time, muted. A narrow pane drops the time first.
func (m *Model) summary(it item, fresh, w int) string {
	if it.replies == 0 {
		return ""
	}
	count := m.pal.fg(m.pal.link).Bold(true).Render(plural(it.replies, "reply", "replies"))
	if fresh > 0 {
		count += "  " + m.pal.fg(m.pal.newLine).Bold(true).Render(fmt.Sprintf("%d new", fresh))
	}
	line := count
	// The stack shrinks, then goes, before the reply count is ever cut.
	for most := stackMost; most > 0; most-- {
		if stack := m.badgeStack(it.participants, most); stack != "" && lg.Width(stack)+1+lg.Width(count) <= w {
			line = stack + " " + count
			break
		}
	}
	for _, last := range []string{"Last reply " + since(it.lastReply), since(it.lastReply), hhmm(it.lastReply)} {
		if cand := "  " + m.pal.fg(m.pal.muted).Render(last); lg.Width(line+cand) <= w {
			return line + cand
		}
	}
	return line
}

// ruleInset keeps the horizontal rules one column clear of the borders
// and the pane divider on either side, so they never run into them.
func ruleInset(w int, rule func(int) string) string {
	if w < 4 {
		return rule(w)
	}
	return " " + rule(w-2) + " "
}

// dayRule is a centred day divider: "──── Today ────".
func (m *Model) dayRule(t time.Time, w int) string {
	return ruleInset(w, func(w int) string { return m.dayRuleAt(t, w) })
}

func (m *Model) dayRuleAt(t time.Time, w int) string {
	label := " " + dayLabel(t) + " "
	left := max(0, (w-lg.Width(label))/2)
	right := max(0, w-lg.Width(label)-left)
	r := m.pal.fg(m.pal.line)
	return fit(r.Render(strings.Repeat("─", left))+m.pal.fg(m.pal.dayLabel).Bold(true).Render(label)+r.Render(strings.Repeat("─", right)), w)
}

// newRule is the line above the first message not seen when the channel
// opened: a red rule with "New" at its right end.
func (m *Model) newRule(w int) string {
	return ruleInset(w, m.newRuleAt)
}

func (m *Model) newRuleAt(w int) string {
	st := m.pal.fg(m.pal.newLine)
	return fit(st.Render(strings.Repeat("─", max(0, w-6)))+st.Bold(true).Render(" New "), w)
}

// repliesRule separates a thread's root from its replies: " 4 replies ───".
func (m *Model) repliesRule(n, w int) string {
	return ruleInset(w, func(w int) string { return m.repliesRuleAt(n, w) })
}

func (m *Model) repliesRuleAt(n, w int) string {
	label := " " + plural(n, "reply", "replies") + " "
	return fit(m.pal.fg(m.pal.muted).Render(label)+m.pal.fg(m.pal.line).Render(strings.Repeat("─", max(0, w-lg.Width(label)))), w)
}

// mainLines renders the open view's messages and returns the header line of
// each item and the selected item's span. In a channel the items are thread
// roots: a day divider opens each day, the New divider sits above the first
// root not seen when the channel opened, consecutive roots by one author
// within groupWindow form a group (unless the first has replies), and a root with replies carries its
// thread summary. Inbox rows name their channel.
func (m *Model) mainLines(w int) ([]string, []int, int, int) {
	switch {
	case m.opened && m.view.kind == entryTasks:
		return m.taskLines(w)
	case m.opened && m.view.kind == entryProjects:
		return m.projectLines(w)
	case m.opened && m.view.kind == entryTickets:
		return m.ticketLines(w)
	case m.opened && m.view.kind == entryClones:
		return m.clonesLines(w)
	case m.opened && m.view.kind == entryNotes:
		return m.noteLines(w)
	case m.loading || !m.opened:
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Loading…"), w)}, nil, 0, 1
	case len(m.items) == 0 && m.view.kind == entryScheduled:
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Nothing scheduled. In a channel: /later 30m TEXT"), w)}, nil, 0, 1
	}
	if m.onComms() {
		return m.commsLines(w)
	}
	inChannel := m.view.kind == entryChannel
	items := m.items
	var marks []string
	if inChannel {
		var sending []bus.Message
		sending, marks = m.outgoingRows(m.mainKey)
		items = slices.Clip(items)
		for _, msg := range sending {
			items = append(items, item{msg: msg})
		}
	}
	if len(items) == 0 {
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("No messages yet."), w)}, nil, 0, 1
	}
	focused := m.focus == PaneMain && m.mode == ModeNormal
	var lines []string
	heads := make([]int, 0, len(m.items))
	start, end := 0, 0
	newShown := false
	var prev *bus.Message
	for i := range items {
		it := items[i]
		span := len(lines)
		fresh := prev == nil
		if prev == nil || !sameDay(prev.CreatedAt, it.msg.CreatedAt) {
			if prev != nil {
				lines = append(lines, "")
			}
			lines = append(lines, m.dayRule(it.msg.CreatedAt, w))
			fresh = true
		}
		if inChannel && !newShown && m.newFrom != 0 && it.msg.ID >= m.newFrom && it.msg.Author != m.actor {
			lines = append(lines, m.newRule(w))
			newShown, fresh = true, true
		}
		// A root under a thread summary starts a new group, so it never
		// reads as part of that thread.
		grouped := inChannel && !fresh && prev.Author == it.msg.Author && items[i-1].replies == 0 &&
			it.msg.CreatedAt.Sub(prev.CreatedAt) < groupWindow && !it.msg.CreatedAt.Before(prev.CreatedAt)
		if !fresh && !grouped {
			lines = append(lines, "")
		}
		l := look{grouped: grouped, selected: i == m.mainCur && i < len(m.items), focused: focused}
		if inChannel {
			l.summary = m.summary(it, m.newReplies(it), max(1, w-gutter(w)-1))
			l.quote = m.quoteOf(it, max(1, w-gutter(w)-1))
		} else {
			l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render("#"+it.msg.Channel))
			if it.msg.Re != 0 {
				l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render("in thread"))
			}
			if m.view.kind == entryScheduled {
				l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render(fmt.Sprintf("⏲ s%d", -it.msg.ID)))
				if r := m.scheduleRepeat(-it.msg.ID); r != "" {
					l.tail = append(l.tail, m.pal.fg(m.pal.text).Render("↻ "+r))
				}
			}
		}
		if it.reason != "" {
			l.tail = append(l.tail, m.pal.fg(m.pal.text).Bold(true).Render("["+it.reason+"]"))
			state := "read"
			if it.unread {
				state = "unread"
			}
			l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render(state))
		}
		if it.unseen > 0 {
			l.tail = append(l.tail, m.roundPill(plural(it.unseen, "unread message", "unread messages")))
		}
		if it.watched {
			l.tail = append(l.tail, m.pal.fg(m.pal.accent).Render("★"))
		}
		landed := i < len(m.items)
		if landed {
			heads = append(heads, len(lines))
		} else {
			l.mark = marks[i-len(m.items)]
		}
		lines = append(lines, m.cachedMessage(it.msg, w, l)...)
		if landed && i == m.mainCur || !landed && m.sentFrom == m.mainKey {
			start, end = span, len(lines)
		}
		prev = &items[i].msg
	}
	m.mainRowLines = max(1, len(lines)/len(items))
	return lines, heads, start, end
}

// threadLines renders the thread flyout's list: a day divider, the root in
// full, an "N replies" rule, then the replies, grouped like the channel,
// with a day divider wherever the day changes. A reply that
// quotes a message shows the quote as a block above its text. It returns
// each message's header line and the selected message's span.
func (m *Model) threadLines(w int) ([]string, []int, int, int, int) {
	if w <= 0 {
		return nil, nil, 0, 0, 0
	}
	if len(m.thread) == 0 {
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Select a message and press enter."), w)}, nil, 0, 1, 0
	}
	byID := make(map[int64]bus.Message, len(m.thread))
	for _, msg := range m.thread {
		byID[msg.ID] = msg
	}
	focused := m.focus == PaneThread
	sending, marks := m.outgoingRows(m.threadKey)
	thread := append(slices.Clip(m.thread), sending...)
	var lines []string
	heads := make([]int, 0, len(m.thread))
	start, end, rootEnd := 0, 0, 0
	for i, msg := range thread {
		span := len(lines)
		grouped := false
		newDay := i == 0 || !sameDay(thread[i-1].CreatedAt, msg.CreatedAt)
		switch {
		case i == 0:
			lines = append(lines, m.dayRule(msg.CreatedAt, w))
		case i == 1:
			lines = append(lines, "", m.repliesRule(len(thread)-1, w))
			if newDay {
				lines = append(lines, m.dayRule(msg.CreatedAt, w))
			}
		case newDay:
			lines = append(lines, "", m.dayRule(msg.CreatedAt, w))
		default:
			prev := thread[i-1]
			grouped = prev.Author == msg.Author && msg.CreatedAt.Sub(prev.CreatedAt) < groupWindow && !msg.CreatedAt.Before(prev.CreatedAt)
			if !grouped {
				lines = append(lines, "")
			}
		}
		l := look{grouped: grouped, selected: i == m.threadCur, focused: focused, inThread: true}
		if msg.ReplyTo != 0 {
			l.quote = m.quote(msg.ReplyTo, byID, max(1, w-gutter(w)-1))
		}
		landed := i < len(m.thread)
		if landed {
			heads = append(heads, len(lines))
		} else {
			l.mark = marks[i-len(m.thread)]
		}
		lines = append(lines, m.cachedMessage(msg, w, l)...)
		if i == 0 {
			rootEnd = len(lines)
		}
		if landed && i == m.threadCur || !landed && m.sentFrom == m.threadKey {
			start, end = span, len(lines)
		}
	}
	return lines, heads, start, end, rootEnd
}

// quote is a Slack-style quoted block in w columns: a bar, then the quoted
// author and the first line of its text, muted. The author is truncated so
// at least quoteText columns of the text show.
func (m *Model) quote(id int64, byID map[int64]bus.Message, w int) string {
	const quoteText = 12
	bar := m.pal.fg(m.pal.muted).Render("┃ ")
	q, ok := byID[id]
	if !ok {
		return bar + m.pal.fg(m.pal.muted).Render(fmt.Sprintf("#%d", id))
	}
	name := m.crewName(q.Author, q.Channel)
	if room := w - 2 - 2 - quoteText; lg.Width(name) > room {
		name = ansi.Truncate(name, max(4, room), "…")
	}
	return bar + m.pal.fg(m.pal.text).Bold(true).Render(name+":") + m.pal.fg(m.pal.muted).Render(" "+firstLine(q.Text))
}

func (m *Model) quoteOf(it item, w int) string {
	if it.msg.ReplyTo == 0 {
		return ""
	}
	return m.quote(it.msg.ReplyTo, it.quoted, w)
}

// plural is "1 reply", "0 replies", "2 replies".
func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// now is the clock the day labels compare with; tests may pin it.
var now = clockport.Now

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Local().Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}

// clock is a message time: HH:MM today, else the date too.
func clock(t time.Time) string {
	if sameDay(t, now()) {
		return hhmm(t)
	}
	return t.Local().Format("Jan 2 15:04")
}

func hhmm(t time.Time) string { return t.Local().Format("15:04") }

// since is a last-reply time the way Slack words it: "today at 10:55",
// "yesterday at 10:55", else "Jan 2 at 10:55".
func since(t time.Time) string {
	switch {
	case sameDay(t, now()):
		return "today at " + hhmm(t)
	case sameDay(t, now().AddDate(0, 0, -1)):
		return "yesterday at " + hhmm(t)
	}
	return t.Local().Format("Jan 2") + " at " + hhmm(t)
}

// dayLabel names a day divider: Today, Yesterday, "Monday, December 7", and
// the year too when it is not this year.
func dayLabel(t time.Time) string {
	switch {
	case sameDay(t, now()):
		return "Today"
	case sameDay(t, now().AddDate(0, 0, -1)):
		return "Yesterday"
	case t.Local().Year() == now().Year():
		return t.Local().Format("Monday, January 2")
	}
	return t.Local().Format("Monday, January 2, 2006")
}

func passedOnLabel(k, v string) bool {
	if k == "kind" {
		return strings.HasPrefix(v, "delegation") || strings.HasPrefix(v, "commander-start")
	}
	return strings.HasPrefix(k, "delegation.") || strings.HasPrefix(k, "start.") || k == "mission.source"
}

// labels renders a message's labels as half-block tags, in key order:
// kind=decision is ◆ decision, step=S01 is S01, any other label is key=value.
func (m *Model) labels(msg bus.Message) []string {
	keys := make([]string, 0, len(msg.Labels))
	for k := range msg.Labels {
		keys = append(keys, k)
	}
	rank := func(k string) int {
		switch k {
		case "kind":
			return 0
		case "step":
			return 1
		}
		return 2
	}
	sort.Slice(keys, func(i, j int) bool {
		if rank(keys[i]) != rank(keys[j]) {
			return rank(keys[i]) < rank(keys[j])
		}
		return keys[i] < keys[j]
	})
	var parts []string
	for _, k := range keys {
		v := msg.Labels[k]
		switch {
		case cardLabel(msg, k), passedOnLabel(k, v):
		case k == "kind" && v == "decision" && m.decided(msg):
			parts = append(parts, m.tag(m.pal.solid, m.pal.accent, false, "✓ decided"))
		case k == "kind" && v == "decision":
			parts = append(parts, m.tag(m.pal.solid, m.pal.decision, false, "◆ decision"))
		case k == "step":
			parts = append(parts, m.tag(m.pal.solid, m.pal.accent, false, v))
		case v == "":
			parts = append(parts, m.tag(m.pal.solid, m.pal.chipText, false, k))
		case v == "failure" || v == "changes_requested":
			parts = append(parts, m.tag(m.pal.solid, m.pal.alert, false, k+"="+v))
		case k == "head" && len(v) > 7:
			parts = append(parts, m.tag(m.pal.solid, m.pal.chipText, false, k+"="+v[:7]))
		default:
			parts = append(parts, m.tag(m.pal.solid, m.pal.chipText, false, k+"="+v))
		}
	}
	return parts
}

// cardLabel is a label an event or verdict card already shows in its head.
func cardLabel(msg bus.Message, k string) bool {
	switch msg.Labels["kind"] {
	case "event":
		return k == "kind" || k == "mission.event"
	case "verdict":
		return k == "kind" || k == "verdict"
	case bus.KindReport:
		return strings.HasPrefix(k, bus.LabelReport)
	case "decision", "answer":
		return strings.HasPrefix(k, bus.ReservedLabelPrefix) || k == "run"
	}
	return false
}

// mentionToken finds @tokens the way the bus does; trailing . - _ end a
// sentence, not a name.
var mentionToken = regexp.MustCompile(`(^|[^A-Za-z0-9._/@-])@([A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)?)`)

// mentionStyle is a mention's fill and ink: aqua at low contrast for
// someone else, and a yellow fill for the acting actor.
func (m *Model) mentionStyle(self bool) lg.Style {
	if self {
		return lg.NewStyle().Background(m.pal.selfBg).Foreground(m.pal.pillText).Bold(true)
	}
	return lg.NewStyle().Background(m.pal.mentionBg).Foreground(m.pal.mentionFg).Bold(true)
}

// mentionPill is a mention drawn as a pill with round ends.
func (m *Model) mentionPill(self bool, text string) string {
	st := m.mentionStyle(self)
	return m.pill(st.GetBackground(), st.GetForeground(), true, text)
}

// mentionID resolves the @token at text[tokStart:tokEnd] to one of msg's
// mentions, or "". A token cut by wrapWords ends in …: it matches by
// prefix, and end then covers the … too, which is part of its pill.
func (m *Model) mentionID(msg bus.Message, text string, tokStart, tokEnd int) (id string, end int) {
	user, _, _ := strings.Cut(msg.Author, "/")
	cut := strings.HasPrefix(text[tokEnd:], "…")
	token := text[tokStart:tokEnd]
	if !cut {
		token = strings.TrimRight(token, ".-_")
	}
	tokEnd = tokStart + len(token)
	candidates := []string{token}
	if !strings.Contains(token, "/") {
		candidates = []string{user + "/" + token, token}
		if profile, crew := bus.CrewProfile(msg.Channel, token); crew && !cut {
			candidates = append([]string{user + "/" + profile}, candidates...)
		}
	}
	for _, c := range candidates {
		if slices.Contains(msg.Mentions, c) {
			id = c
			break
		}
		if i := slices.IndexFunc(msg.Mentions, func(mn string) bool { return strings.HasPrefix(mn, c) }); cut && i >= 0 {
			id = msg.Mentions[i]
			break
		}
	}
	if cut && id != "" {
		tokEnd += len("…")
	}
	return id, tokEnd
}

// highlight styles text with base and draws each @token that resolved to a
// mention of msg as a pill; wrapWords left room for its round ends.
func (m *Model) highlight(msg bus.Message, text string, base lg.Style) string {
	if len(msg.Mentions) == 0 {
		return m.markFound(msg, text, base)
	}
	var b strings.Builder
	last := 0
	for _, loc := range mentionToken.FindAllStringSubmatchIndex(text, -1) {
		id, tokEnd := m.mentionID(msg, text, loc[4], loc[5])
		if id == "" {
			continue
		}
		at := loc[4] - 1 // the @
		b.WriteString(m.markFound(msg, text[last:at], base))
		b.WriteString(m.mentionPill(id == m.actor, text[at:tokEnd]))
		last = tokEnd
	}
	b.WriteString(m.markFound(msg, text[last:], base))
	return b.String()
}

func (m *Model) crewChannel(channel string) string {
	if m.view.kind == entryChannel && m.view.path == channel || channel == "m/"+m.commsMission() {
		return channel
	}
	return ""
}

func (m *Model) crewName(actor, channel string) string {
	return bus.CrewName(m.crewChannel(channel), actor)
}

func (m *Model) crewText(msg bus.Message) bus.Message {
	if channel := m.crewChannel(msg.Channel); channel != "" {
		msg.Text = bus.ShortenCrewMentions(channel, msg.Author, msg.Text, msg.Mentions)
	}
	return msg
}

// shortName is the profile alone: user/profile is profile.
func shortName(actor string) string {
	if _, profile, ok := strings.Cut(actor, "/"); ok {
		return profile
	}
	return actor
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(clean(s), "\n")
	return line
}

func (m *Model) helpBody() ([]string, int) {
	keyW, descW := 0, 0
	shown := helpGroups(m.screen())
	for _, g := range shown {
		for _, b := range g.rows {
			keyW = max(keyW, lg.Width(b.Help().Key))
			descW = max(descW, lg.Width(b.Help().Desc))
		}
	}
	colW := keyW + 2 + descW
	twoCols := 2*colW+3+4 <= m.width-4
	if !twoCols {
		descW = max(1, min(descW, m.width-8-keyW))
		colW = keyW + 2 + descW
	}
	var groups [][]string
	for _, g := range shown {
		lines := []string{m.pal.fg(m.pal.title).Bold(true).Render(g.name)}
		for _, b := range g.rows {
			for i, part := range strings.Split(ansi.Wordwrap(b.Help().Desc, descW, ""), "\n") {
				label := ""
				if i == 0 {
					label = b.Help().Key
				}
				lines = append(lines, m.pal.fg(m.pal.insert).Render(fit(label, keyW))+"  "+m.pal.fg(m.pal.text).Render(part))
			}
		}
		groups = append(groups, append(lines, ""))
	}
	var body []string
	if twoCols {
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
			body = append(body, strings.TrimRight(fit(l, colW)+"   "+r, " "))
		}
		colW = 2*colW + 3
	} else {
		for _, g := range groups {
			body = append(body, g...)
		}
	}
	for len(body) > 0 && body[len(body)-1] == "" {
		body = body[:len(body)-1]
	}
	return body, colW
}

// helpRows is how many body rows the help box shows: the box loses two rows
// to its border and two to the gap and footer under the body.
func (m *Model) helpRows() int { return max(1, m.height-2-4) }

// helpBox draws the help body from helpOff, a window of helpRows rows when the
// table is taller than the terminal, with the footer pinned under it. The
// title says which rows show, so a short terminal shows there is more.
func (m *Model) helpBox() string {
	body, colW := m.helpBody()
	rows := m.helpRows()
	title := "Keys"
	if len(body) > rows {
		end := min(len(body), m.helpOff+rows)
		title = fmt.Sprintf("Keys %d–%d of %d · j/k scroll", m.helpOff+1, end, len(body))
		body = body[m.helpOff:end]
	}
	body = append(body, "", m.pal.fg(m.pal.muted).Render("? or esc closes this"))
	w := min(m.width-2, max(colW, lg.Width(title)+2)+4)
	h := min(m.height-2, len(body)+2)
	return m.box(w, h, title, strings.Join(body, "\n"), true)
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
			rows[r] = cut(rows[r], 0, x) + "\x1b[m" + b + "\x1b[m" + cut(rows[r], x+bw, m.width)
		}
	}
	return strings.Join(rows, "\n")
}
