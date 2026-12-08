package holotable

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

const (
	// composerRows is a composer box: a border above and below one text row.
	composerRows = 3
	// headRows is a pane's header: a title, a muted subtitle, and a rule.
	headRows = 3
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
	return v
}

// columns splits the width into sidebar, main, and thread pane. The thread
// pane narrows first so the main pane keeps a readable width.
func (m *Model) columns() (side, main, thread int) {
	w := m.width
	side = max(18, min(30, w/4))
	if m.threadOpen && m.opened && m.view.kind == entryTasks {
		// Board's task pane goes full width below 900px; here the card takes
		// the whole main area when the list would be too narrow beside it.
		if w-side < 100 {
			return side, 0, w - side
		}
		thread = max(40, min(52, w*3/10))
		return side, w - side - thread, thread
	}
	if m.threadOpen {
		thread = max(22, min(48, w*3/10))
		if w-side-thread < 28 {
			thread = max(0, w-side-28)
		}
	}
	return side, w - side - thread, thread
}

// listRows is the height of the main and thread lists: the body less the
// pane header and the composer.
func (m *Model) listRows() int { return max(1, m.height-1-m.headH()-composerRows) }

// headH is the height of every pane's header, rule included: the main
// pane's, which grows by the task tabs' chip rows, and never less than
// headRows. The sidebar and the thread or task pane pad theirs to it, so the
// header rules line up across the frame.
func (m *Model) headH() int { return max(headRows, len(m.mainHead)) }

// padHead pads a pane's header rows, before its rule, with blank rows of w
// columns to headH.
func (m *Model) padHead(lines []string, w int) []string {
	for len(lines) < m.headH()-1 {
		lines = append(lines, strings.Repeat(" ", max(0, w)))
	}
	return lines
}

// mainRows is the height of the main list: the body less its header, which
// grows by the tabs and chips rows, and the composer.
func (m *Model) mainRows() int { return max(1, m.height-1-len(m.mainHead)-composerRows) }

// sync sizes the viewports and the composer, renders each pane's lines from
// the current state, and scrolls each so its cursor is visible. Update calls
// it after every message, so scroll state never changes during View.
func (m *Model) sync() {
	m.at = now()
	bodyH := max(0, m.height-1)
	sideW, mainW, threadW := m.columns()

	if m.view.kind == entryTasks {
		m.syncTaskRows()
	}
	m.mainHead = nil
	if mainW > 0 {
		m.mainHead = m.mainHeadLines(mainW)
	}

	setSize(&m.sideVP, sideW-1, bodyH-m.headH())
	lines, start, end := m.sidebarLines(sideW - 1)
	m.sideContent = lines
	m.sideVP.SetContentLines(lines)
	ensureVisible(&m.sideVP, start, end)

	setSize(&m.mainVP, mainW, m.mainRows())
	lines, m.mainStarts, start, end = m.mainLines(mainW)
	m.mainContent = lines
	m.mainVP.SetContentLines(lines)
	ensureVisible(&m.mainVP, start, end)

	tw := max(0, threadW-1) // the thread pane's first column is its edge
	setSize(&m.threadVP, tw, m.listRows())
	if m.view.kind == entryTasks {
		m.threadText, m.threadStarts = m.detailLines(tw), nil
		m.threadVP.SetContentLines(m.threadText)
		m.detail.off = max(0, min(m.detail.off, len(m.threadText)-m.threadVP.Height()))
		m.threadVP.SetYOffset(m.detail.off)
	} else {
		lines, m.threadStarts, start, end = m.threadLines(tw)
		m.threadText = lines
		m.threadVP.SetContentLines(lines)
		ensureVisible(&m.threadVP, start, end)
	}

	m.composer.SetWidth(max(1, mainW-6))
	m.filter.SetWidth(max(1, mainW-9))
	m.composer.Placeholder = m.placeholder()

	body, _ := m.helpBody()
	m.helpOff = max(0, min(m.helpOff, len(body)-m.helpRows()))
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
	if m.width < minWidth || m.height < minHeight {
		msg := fmt.Sprintf("holotable needs %dx%d; this terminal is %dx%d", minWidth, minHeight, m.width, m.height)
		return lg.Place(max(1, m.width), max(1, m.height), lg.Center, lg.Center, fit(msg, max(1, m.width)))
	}
	bodyH := max(0, m.height-1)
	sideW, mainW, threadW := m.columns()
	side := m.sidebarPane(sideW, bodyH)
	var main, thread []string
	if mainW > 0 {
		main = m.mainPane(mainW, bodyH)
	}
	if threadW > 0 {
		if m.view.kind == entryTasks {
			thread = m.taskPane(threadW, bodyH)
		} else {
			thread = m.threadPane(threadW, bodyH)
		}
	}
	rows := make([]string, bodyH)
	for i := range rows {
		rows[i] = side[i]
		if main != nil {
			rows[i] += main[i]
		}
		if thread != nil {
			rows[i] += thread[i]
		}
	}
	frame := strings.Join(rows, "\n") + "\n" + m.statusBar(m.width)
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

// box draws a rounded border of exactly w by h around body, with the title
// set into the top edge. The focused box carries the accent border and title.
func (m *Model) box(w, h int, title, body string, focused bool) string {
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

// rule is a pane header's bottom edge; the focused pane's is the accent.
func (m *Model) rule(w int, focused bool) string {
	c := m.pal.border
	if focused {
		c = m.pal.borderFocus
	}
	return m.pal.fg(c).Render(strings.Repeat("─", max(0, w)))
}

// titleStyle is a pane title: accent when the pane has focus.
func (m *Model) titleStyle(focused bool) lg.Style {
	if focused {
		return m.pal.fg(m.pal.accent).Bold(true)
	}
	return m.pal.fg(m.pal.bright).Bold(true)
}

// composerBox is a composer: a rounded box one column in from each side.
func (m *Model) composerBox(w int, body string, focused bool) []string {
	var out []string
	for _, line := range strings.Split(m.box(max(4, w-2), composerRows, "", body, focused), "\n") {
		out = append(out, fit(" "+line, w))
	}
	return out
}

// sidebarPane is Slack's left rail on its own background: the workspace and
// the acting actor, then Inbox, Tasks and the sections.
//
// Its last column is an edge line, so the rail reads as a rail; on the
// header rule's row the edge continues the rule.
func (m *Model) sidebarPane(w, h int) []string {
	lines := m.sidebarBody(w-1, h)
	edge := m.pal.fg(m.pal.sideEdge)
	for i := range lines {
		if i == m.headH()-1 {
			lines[i] += edge.Render("─")
		} else {
			lines[i] += edge.Render("│")
		}
	}
	return lines
}

// sidebarBody is the sidebar without its edge, w columns wide.
func (m *Model) sidebarBody(w, h int) []string {
	bg := m.pal.sideBg
	focused := m.focus == PaneSidebar
	lines := []string{
		paint(" "+m.titleStyle(focused).Render(workspace), w, bg),
		paint(" "+m.badge(m.actor)+" "+m.pal.fg(m.pal.text).Render(ansi.Truncate(m.who(m.actor), max(1, w-2-badgeW-1), "…")), w, bg),
	}
	for len(lines) < m.headH()-1 {
		lines = append(lines, paint("", w, bg))
	}
	lines = append(lines, paint(m.rule(w, focused), w, bg))
	lines = append(lines, window(m.sideContent, m.sideVP, w, max(0, h-m.headH()), paint("", w, bg))...)
	return lines[:h]
}

// sidebarLines renders the sidebar rows and returns the selected row's span.
// A section header shows ▾ or ▸. An unread row is bold and bright, a read
// one muted, and its count is a pill at the right edge with at least one
// space before it; a long name is truncated before that space, never into
// the pill. The selected row is a full-width bar.
func (m *Model) sidebarLines(w int) ([]string, int, int) {
	lines := make([]string, 0, len(m.side))
	for i, r := range m.side {
		bg := m.pal.sideBg
		selected := i == m.sideCur
		if selected && r.selectable() {
			bg = m.pal.selDim
			if m.focus == PaneSidebar {
				bg = m.pal.selBg
			}
		}
		lines = append(lines, paint(m.sideRowText(r, w, selected), w, bg))
	}
	return lines, m.sideCur, m.sideCur + 1
}

// unreadText is a sidebar count: "99+" past 99, and "n+" when a channel's
// count stopped at the read limit.
func (m *Model) unreadText(r sideRow) string {
	switch {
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
		return ""
	case entryGroup:
		caret := "▾"
		if r.folded {
			caret = "▸"
		}
		lead, label = " "+caret+" ", r.label
	case entryInbox:
		lead, label = "  @ ", r.label
	case entryThreads:
		lead, label = "  ↳ ", r.label
	case entryTasks:
		lead, label = "  ◉ ", r.label
	default:
		lead, label = "   ", r.label
	}
	style := m.pal.fg(m.pal.barFg)
	switch {
	case r.kind == entryGroup:
		style = m.pal.fg(m.pal.muted)
	case r.unread > 0:
		style = m.pal.fg(m.pal.bright).Bold(true)
	case r.kind == entryInbox || r.kind == entryThreads || r.kind == entryTasks:
		style = m.pal.fg(m.pal.text)
	}
	if selected {
		style = style.Foreground(m.pal.bright)
	}
	badge := ""
	if r.unread > 0 {
		badge = lg.NewStyle().Background(m.pal.badge).Foreground(m.pal.pillText).Bold(true).Render(" " + m.unreadText(r) + " ")
	} else if r.count > 0 {
		// Board's open-task count is plain text, not an unread pill.
		badge = m.pal.fg(m.pal.muted).Render(fmt.Sprintf("%d ", r.count))
	}
	room := w - lg.Width(lead) - 1 // one column of right margin
	if badge != "" {
		room -= lg.Width(badge) + 1 // and one space before the badge
	}
	name := style.Render(ansi.Truncate(label, max(1, room), "…"))
	line := lead + name
	if badge != "" {
		line = fit(line, w-1-lg.Width(badge)) + badge
	}
	return line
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
		title, sub = "@ Inbox", "mentions and follows"
	case entryThreads:
		title, sub = "↳ Threads", "replies in threads you follow or posted in"
	default:
		title = "# " + channelName(m.view.path)
		if m.view.path != channelName(m.view.path) {
			sub = m.view.path
		}
	}
	if m.loading {
		return title, "loading…"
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
	if m.opened && m.view.kind == entryChannel {
		return "Message #" + channelName(m.view.path)
	}
	if m.opened && m.view.kind == entryTasks {
		return "start a task…"
	}
	return "Open a channel to write"
}

// mainPane is the channel header, the message list, and the composer.
func (m *Model) mainPane(w, h int) []string {
	lines := append([]string{}, m.mainHead...)
	list := window(m.mainContent, m.mainVP, w, m.mainRows(), strings.Repeat(" ", w))
	m.arrivalPill(list, len(m.arrivedMain), w)
	lines = append(lines, list...)
	if m.mode == ModeFilter {
		lines = append(lines, m.composerBox(w, m.filter.View(), true)...)
	} else {
		lines = append(lines, m.composerBox(w, m.composer.View(), m.mode == ModeInsert)...)
	}
	return lines[:h]
}

// threadPane is Slack's thread flyout: a "Thread" header naming the channel,
// the root and its replies, and a reply composer, behind a left edge.
func (m *Model) threadPane(w, h int) []string {
	edge := m.pal.fg(m.pal.border).Render("│")
	inner := w - 1
	focused := m.focus == PaneThread
	head := " " + m.titleStyle(focused).Render("Thread")
	if hint := m.pal.fg(m.pal.muted).Render("q close "); lg.Width(head)+2+lg.Width(hint) <= inner {
		head = fit(head, inner-lg.Width(hint)) + hint
	}
	// The reply count stays whole; the channel name is truncated first.
	sub := ""
	if len(m.thread) > 0 {
		count := " · " + plural(len(m.thread)-1, "reply", "replies")
		sub = "# " + ansi.Truncate(channelName(m.thread[0].Channel), max(1, inner-1-2-lg.Width(count)), "…") + count
	}
	lines := []string{
		fit(head, inner),
		fit(" "+m.pal.fg(m.pal.muted).Render(sub), inner),
	}
	lines = m.padHead(lines, inner)
	lines = append(lines, m.rule(inner, focused))
	list := window(m.threadText, m.threadVP, inner, m.listRows(), strings.Repeat(" ", inner))
	m.arrivalPill(list, len(m.arrivedThread), inner)
	lines = append(lines, list...)
	lines = append(lines, m.composerBox(inner, m.pal.fg(m.pal.muted).Render("Reply…"), false)...)
	for i := range lines {
		lines[i] = edge + lines[i]
	}
	return lines[:h]
}

// arrivalPill sets "↓ N new" at the right of a list's last row when n live
// posts arrived below the visible rows; G or scrolling clears it.
func (m *Model) arrivalPill(list []string, n, w int) {
	if n == 0 || len(list) == 0 {
		return
	}
	pill := lg.NewStyle().Background(m.pal.newLine).Foreground(m.pal.pillText).Bold(true).Render(fmt.Sprintf(" ↓ %d new ", n))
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
	tail     []string // muted context after the time
	quote    string   // a quoted message, above the body
	summary  string   // the thread summary line, under the body
}

// gutter is the avatar column's width: room for a three-cell role badge and
// a gap, and for a time on a grouped line when the pane is wide enough.
func gutter(w int) int {
	if w >= 40 {
		return 6
	}
	return 5
}

// message renders one message Slack style, each line exactly w columns: the
// avatar in the gutter, the bold author and muted time, then the body
// indented under the name, the labels as badges after it, and the thread
// summary. A grouped message has no avatar or header; selected, its time
// shows in the gutter.
func (m *Model) message(msg bus.Message, w int, l look) []string {
	g := gutter(w)
	textW := max(1, w-g-1)
	blank := strings.Repeat(" ", g)
	var out []string
	if !l.grouped {
		out = append(out, " "+m.avatar(msg.Author)+strings.Repeat(" ", g-1-badgeW)+m.header(msg, textW, l.tail))
	}
	if l.quote != "" {
		out = append(out, blank+l.quote)
	}
	var body []string
	for _, line := range wrapWords(msg.Text, textW) {
		body = append(body, m.highlight(msg, line, m.pal.fg(m.pal.text)))
	}
	if badges := m.labels(msg); badges != "" {
		if last := len(body) - 1; lg.Width(body[last])+2+lg.Width(badges) <= textW {
			body[last] += "  " + badges
		} else {
			body = append(body, badges)
		}
	}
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
			bg := m.pal.hoverDim
			if l.focused {
				bg = m.pal.hoverBg
			}
			out[i] = paint(line, w, bg)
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
func wrapWords(text string, w int) []string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if strings.HasPrefix(word, "@") && lg.Width(word) > w && w > 1 {
				if line != "" {
					out = append(out, line)
				}
				out, line = append(out, ansi.Truncate(word, w, "…")), ""
				continue
			}
			for lg.Width(word) > w {
				if line != "" {
					out, line = append(out, line), ""
				}
				head := ansi.Truncate(word, w, "")
				if head == "" { // a wide rune in a one-column pane
					_, size := utf8.DecodeRuneInString(word)
					head = word[:size]
				}
				out = append(out, head)
				word = word[len(head):]
			}
			switch {
			case line == "":
				line = word
			case lg.Width(line)+1+lg.Width(word) <= w:
				line += " " + word
			default:
				out, line = append(out, line), word
			}
		}
		out = append(out, line)
	}
	return out
}

// initials are the first letters of the profile's first n words, or its
// first n letters when it is one word.
func initials(actor string, n int) string {
	name := shortName(actor)
	words := strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' })
	var rs []rune
	for _, w := range words {
		if len(rs) < n {
			rs = append(rs, []rune(w)[0])
		}
	}
	if len(words) == 1 {
		rs = []rune(words[0])
	}
	for len(rs) < n {
		rs = append(rs, ' ')
	}
	return strings.ToUpper(string(rs[:n]))
}

// header is a message's bold author and muted time in w columns, then tail.
// The author is the full profile; in a cross-mission channel a trooper,
// judge or scout also names its mission, muted, and another user's actor
// says "via user". The time always stays whole: "via user" goes first, then
// the mission, then the profile is truncated, and tail gets only the room
// that is left.
func (m *Model) header(msg bus.Message, w int, tail []string) string {
	// Every message sits under a day divider, so the time is the clock alone.
	t := m.pal.fg(m.pal.muted).Render(hhmm(msg.CreatedAt))
	profile, via, mission := shortName(msg.Author), m.via(msg.Author), missionSuffix(msg.Author, msg.Channel)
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
	more := ""
	for _, x := range tail {
		more += "  " + x
	}
	if room := w - lg.Width(head); more != "" && room >= 4 {
		head += ansi.Truncate(more, room, "…")
	}
	return head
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

// dayRule is a centred day divider: "──── Today ────".
func (m *Model) dayRule(t time.Time, w int) string {
	label := " " + dayLabel(t) + " "
	left := max(0, (w-lg.Width(label))/2)
	right := max(0, w-lg.Width(label)-left)
	r := m.pal.fg(m.pal.border)
	return fit(r.Render(strings.Repeat("─", left))+m.pal.fg(m.pal.text).Bold(true).Render(label)+r.Render(strings.Repeat("─", right)), w)
}

// newRule is the line above the first message not seen when the channel
// opened: a red rule with "New" at its right end.
func (m *Model) newRule(w int) string {
	st := m.pal.fg(m.pal.newLine)
	return fit(st.Render(strings.Repeat("─", max(0, w-6)))+st.Bold(true).Render(" New "), w)
}

// repliesRule separates a thread's root from its replies: " 4 replies ───".
func (m *Model) repliesRule(n, w int) string {
	label := " " + plural(n, "reply", "replies") + " "
	return fit(m.pal.fg(m.pal.muted).Render(label)+m.pal.fg(m.pal.border).Render(strings.Repeat("─", max(0, w-lg.Width(label)))), w)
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
	case m.loading || !m.opened:
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Loading…"), w)}, nil, 0, 1
	case len(m.items) == 0:
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("No messages yet."), w)}, nil, 0, 1
	}
	inChannel := m.view.kind == entryChannel
	focused := m.focus == PaneMain && m.mode == ModeNormal
	var lines []string
	heads := make([]int, 0, len(m.items))
	start, end := 0, 0
	newShown := false
	var prev *bus.Message
	for i := range m.items {
		it := m.items[i]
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
		grouped := inChannel && !fresh && prev.Author == it.msg.Author && m.items[i-1].replies == 0 &&
			it.msg.CreatedAt.Sub(prev.CreatedAt) < groupWindow && !it.msg.CreatedAt.Before(prev.CreatedAt)
		if !fresh && !grouped {
			lines = append(lines, "")
		}
		l := look{grouped: grouped, selected: i == m.mainCur, focused: focused}
		if inChannel {
			l.summary = m.summary(it, m.newReplies(it), max(1, w-gutter(w)-1))
		} else {
			l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render("#"+it.msg.Channel))
			if it.msg.Re != 0 {
				l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render("in thread"))
			}
		}
		if it.reason != "" {
			l.tail = append(l.tail, m.pal.fg(m.pal.muted).Render(it.reason))
		}
		heads = append(heads, len(lines))
		lines = append(lines, m.message(it.msg, w, l)...)
		if i == m.mainCur {
			start, end = span, len(lines)
		}
		prev = &m.items[i].msg
	}
	m.mainRowLines = max(1, len(lines)/len(m.items))
	return lines, heads, start, end
}

// threadLines renders the thread flyout's list: a day divider, the root in
// full, an "N replies" rule, then the replies, grouped like the channel,
// with a day divider wherever the day changes. A reply that
// quotes a message shows the quote as a block above its text. It returns
// each message's header line and the selected message's span.
func (m *Model) threadLines(w int) ([]string, []int, int, int) {
	if w <= 0 {
		return nil, nil, 0, 0
	}
	if len(m.thread) == 0 {
		return []string{fit(" "+m.pal.fg(m.pal.muted).Render("Select a message and press enter."), w)}, nil, 0, 1
	}
	byID := make(map[int64]bus.Message, len(m.thread))
	for _, msg := range m.thread {
		byID[msg.ID] = msg
	}
	focused := m.focus == PaneThread
	var lines []string
	heads := make([]int, 0, len(m.thread))
	start, end := 0, 0
	for i, msg := range m.thread {
		span := len(lines)
		grouped := false
		newDay := i == 0 || !sameDay(m.thread[i-1].CreatedAt, msg.CreatedAt)
		switch {
		case i == 0:
			lines = append(lines, m.dayRule(msg.CreatedAt, w))
		case i == 1:
			lines = append(lines, "", m.repliesRule(len(m.thread)-1, w))
			if newDay {
				lines = append(lines, m.dayRule(msg.CreatedAt, w))
			}
		case newDay:
			lines = append(lines, "", m.dayRule(msg.CreatedAt, w))
		default:
			prev := m.thread[i-1]
			grouped = prev.Author == msg.Author && msg.CreatedAt.Sub(prev.CreatedAt) < groupWindow && !msg.CreatedAt.Before(prev.CreatedAt)
			if !grouped {
				lines = append(lines, "")
			}
		}
		l := look{grouped: grouped, selected: i == m.threadCur, focused: focused}
		if msg.ReplyTo != 0 {
			l.quote = m.quote(msg.ReplyTo, byID, max(1, w-gutter(w)-1))
		}
		heads = append(heads, len(lines))
		lines = append(lines, m.message(msg, w, l)...)
		if i == m.threadCur {
			start, end = span, len(lines)
		}
	}
	return lines, heads, start, end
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
	name := shortName(q.Author)
	if room := w - 2 - 2 - quoteText; lg.Width(name) > room {
		name = ansi.Truncate(name, max(4, room), "…")
	}
	return bar + m.pal.fg(m.pal.text).Bold(true).Render(name+":") + m.pal.fg(m.pal.muted).Render(" "+firstLine(q.Text))
}

// plural is "1 reply", "0 replies", "2 replies".
func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// now is the clock the day labels compare with; tests may pin it.
var now = time.Now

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

// labels renders a message's labels as subtle badges, in key order:
// kind=decision is ◆ decision, step=S01 is S01, any other label is key=value.
func (m *Model) labels(msg bus.Message) string {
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
	badge := lg.NewStyle().Background(m.pal.barBg).Padding(0, 1)
	var parts []string
	for _, k := range keys {
		v := msg.Labels[k]
		switch {
		case k == "kind" && v == "decision":
			parts = append(parts, badge.Foreground(m.pal.insert).Render("◆ decision"))
		case k == "step":
			parts = append(parts, badge.Foreground(m.pal.accent).Render(v))
		default:
			parts = append(parts, badge.Foreground(m.pal.muted).Render(k+"="+v))
		}
	}
	return strings.Join(parts, " ")
}

// mentionToken finds @tokens the way the bus does; trailing . - _ end a
// sentence, not a name.
var mentionToken = regexp.MustCompile(`(^|[^A-Za-z0-9._/@-])@([A-Za-z0-9][A-Za-z0-9._-]*(?:/[A-Za-z0-9][A-Za-z0-9._-]*)?)`)

// mentionStyle is a mention pill: Slack's blue tint for someone else, and
// its stronger yellow for the acting actor.
func (m *Model) mentionStyle(self bool) lg.Style {
	if self {
		return lg.NewStyle().Background(m.pal.selfBg).Foreground(m.pal.pillText).Bold(true)
	}
	return lg.NewStyle().Background(m.pal.mentionBg).Foreground(m.pal.link).Bold(true)
}

// highlight styles text with base and marks each @token that resolved to a
// mention of msg as a pill.
func (m *Model) highlight(msg bus.Message, text string, base lg.Style) string {
	if len(msg.Mentions) == 0 {
		return base.Render(text)
	}
	user, _, _ := strings.Cut(msg.Author, "/")
	var b strings.Builder
	last := 0
	for _, loc := range mentionToken.FindAllStringSubmatchIndex(text, -1) {
		tokStart, tokEnd := loc[4], loc[5]
		// A mention cut by wrapWords ends in …: it matches by prefix,
		// and the … is part of its pill.
		cut := strings.HasPrefix(text[tokEnd:], "…")
		token := text[tokStart:tokEnd]
		if !cut {
			token = strings.TrimRight(token, ".-_")
		}
		tokEnd = tokStart + len(token)
		candidates := []string{token}
		if !strings.Contains(token, "/") {
			candidates = []string{user + "/" + token, token}
		}
		id := ""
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
		if id == "" {
			continue
		}
		at := tokStart - 1 // the @
		b.WriteString(base.Render(text[last:at]))
		b.WriteString(m.mentionStyle(id == m.actor).Render(text[at:tokEnd]))
		last = tokEnd
	}
	b.WriteString(base.Render(text[last:]))
	return b.String()
}

// shortName is the profile alone: user/profile is profile.
func shortName(actor string) string {
	if _, profile, ok := strings.Cut(actor, "/"); ok {
		return profile
	}
	return actor
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// statusBar is the last row: mode, location and focused pane, identity, and
// the help hint. The location is truncated first; the focused pane's name,
// the identity and the hint stay whole.
func (m *Model) statusBar(w int) string {
	pillBg := m.pal.accent
	if m.mode != ModeNormal {
		pillBg = m.pal.insert
	}
	bar := lg.NewStyle().Background(m.pal.barBg).Foreground(m.pal.barFg)
	pill := lg.NewStyle().Background(pillBg).Foreground(m.pal.pillText).Bold(true).Padding(0, 1).Render(m.mode.String())
	right := "  as " + m.actor + "  ? help "
	focus := "  ·  " + m.focus.String()
	loc := m.Location()
	if m.flash != "" {
		loc = m.flash
	}
	if err := m.Err(); err != nil {
		loc = errorText(err)
	}
	gap := w - lg.Width(pill) - lg.Width(right)
	if gap < lg.Width(focus)+3 {
		return fit(pill+bar.Render(fit(right, max(0, w-lg.Width(pill)))), w)
	}
	middle := " " + ansi.Truncate(loc, gap-lg.Width(focus)-1, "…") + focus
	return pill + bar.Render(fit(middle, gap)+right)
}

// helpBody renders the keymap table: one row per binding, grouped, in two
// columns when the terminal is wide enough. It returns the rows and the
// width of the widest one.
func (m *Model) helpBody() ([]string, int) {
	keyW, descW := 0, 0
	for _, b := range Keymap {
		keyW = max(keyW, lg.Width(b.Help().Key))
		descW = max(descW, lg.Width(b.Help().Desc))
	}
	var groups [][]string
	for _, g := range keyGroups() {
		lines := []string{m.pal.fg(m.pal.accent).Bold(true).Render(g)}
		for _, b := range Keymap {
			if b.Group == g {
				lines = append(lines, m.pal.fg(m.pal.insert).Render(fit(b.Help().Key, keyW))+"  "+m.pal.fg(m.pal.text).Render(b.Help().Desc))
			}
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
	body = append(body, "", m.pal.fg(m.pal.muted).Render(helpFooter()))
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
			rows[r] = ansi.Truncate(rows[r], x, "") + "\x1b[m" + b + "\x1b[m" + ansi.TruncateLeft(rows[r], x+bw, "")
		}
	}
	return strings.Join(rows, "\n")
}
