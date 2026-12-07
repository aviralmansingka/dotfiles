package holotable

import (
	"fmt"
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
)

const (
	// composerRows is the composer box: a border above and below one text row.
	composerRows = 3
	// minWidth and minHeight are the smallest frame drawn; below them the
	// program asks for a larger terminal instead of breaking the frame.
	minWidth, minHeight = 40, 10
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
	side = max(18, min(28, w/4))
	if m.threadOpen {
		thread = max(22, min(48, w*3/10))
		if w-side-thread < 28 {
			thread = max(0, w-side-28)
		}
	}
	return side, w - side - thread, thread
}

// sync sizes the viewports and the composer, fills the viewports from the
// current state, and scrolls each so its cursor is visible. Update calls it
// after every message, so scroll state never changes during View.
func (m *Model) sync() {
	bodyH := max(0, m.height-1)
	sideW, mainW, threadW := m.columns()
	listH := max(2, bodyH-composerRows)

	setSize(&m.sideVP, sideW-4, bodyH-2)
	lines, start, end := m.sidebarLines(sideW - 4)
	m.sideVP.SetContentLines(lines)
	ensureVisible(&m.sideVP, start, end)

	setSize(&m.mainVP, mainW-4, listH-2)
	lines, m.mainStarts, start, end = m.mainLines(mainW - 4)
	m.mainVP.SetContentLines(lines)
	ensureVisible(&m.mainVP, start, end)

	setSize(&m.threadVP, max(0, threadW-4), bodyH-2)
	lines, m.threadStarts, start, end = m.threadLines(max(0, threadW-4))
	m.threadVP.SetContentLines(lines)
	ensureVisible(&m.threadVP, start, end)

	m.composer.SetWidth(max(1, mainW-4))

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

// Render draws the whole frame: exactly width columns by height rows.
func (m *Model) Render() string {
	if m.width < minWidth || m.height < minHeight {
		msg := fmt.Sprintf("holotable needs %dx%d; this terminal is %dx%d", minWidth, minHeight, m.width, m.height)
		return lg.Place(max(1, m.width), max(1, m.height), lg.Center, lg.Center, fit(msg, max(1, m.width)))
	}
	bodyH := max(0, m.height-1)
	sideW, mainW, threadW := m.columns()
	listH := max(2, bodyH-composerRows)

	cols := []string{m.box(sideW, bodyH, "Holotable", m.sideVP.View(), m.focus == PaneSidebar)}
	title := m.Location()
	if m.opened && m.view.kind == entryChannel && !m.loading {
		title += " · " + plural(len(m.items), "thread", "threads")
	}
	main := m.box(mainW, listH, title, m.mainVP.View(), m.focus == PaneMain && m.mode == ModeNormal)
	compose := m.box(mainW, composerRows, "", m.composer.View(), m.mode == ModeInsert)
	cols = append(cols, main+"\n"+compose)
	if threadW > 0 {
		title := "Thread"
		if len(m.thread) > 0 {
			title = "Thread · " + plural(len(m.thread)-1, "reply", "replies")
		}
		cols = append(cols, m.box(threadW, bodyH, title, m.threadVP.View(), m.focus == PaneThread))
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

func (m *Model) marker(selected, focused bool) string {
	switch {
	case selected && focused:
		return m.pal.fg(m.pal.accent).Render("▌")
	case selected:
		return m.pal.fg(m.pal.faint).Render("▌")
	}
	return " "
}

// sidebarLines renders Inbox, Activity and the channel tree, and returns the
// selected row's line span. A group shows ▾ or ▸, and folded it shows the
// unread count of what it hides. A long name is truncated; its unread count
// never is.
func (m *Model) sidebarLines(inner int) ([]string, int, int) {
	lines := make([]string, 0, len(m.side))
	for i, r := range m.side {
		indent := strings.Repeat("  ", r.depth)
		if r.kind == entryHeading {
			lines = append(lines, fit(" "+indent+m.pal.fg(m.pal.muted).Render(r.label), inner))
			continue
		}
		mark := m.marker(i == m.sideCur, m.focus == PaneSidebar)
		count := ""
		if r.unread > 0 {
			count = " " + m.pal.fg(m.pal.accent).Render(fmt.Sprint(r.unread))
		}
		label := r.label
		if r.foldable {
			glyph := "▾ "
			if r.folded {
				glyph = "▸ "
			}
			label = glyph + label
		}
		nameW := max(1, inner-1-len(indent)-lg.Width(count))
		style := m.pal.fg(m.pal.text)
		switch {
		case r.kind == entryGroup:
			style = m.pal.fg(m.pal.muted)
		case r.view() == m.view:
			style = m.pal.fg(m.pal.accent).Bold(true)
		case r.unread > 0:
			style = style.Bold(true)
		}
		name := style.Render(ansi.Truncate(label, nameW, "…"))
		lines = append(lines, mark+indent+fit(name, nameW)+count)
	}
	return lines, m.sideCur, m.sideCur + 1
}

// mainLines renders the open view's rows and the selected row's span. A
// channel row is a thread root: the author, time, reply count and last reply
// time, its labels as badges (on the header when they fit, else on a line
// of their own), and the first line of text. A ● marks a root that was
// unread when the channel opened or a thread with unseen replies, and
// "N new" counts those replies, which only the thread pane shows. It also returns each row's first line.
func (m *Model) mainLines(inner int) ([]string, []int, int, int) {
	switch {
	case m.loading || !m.opened:
		return []string{m.pal.fg(m.pal.muted).Render("Loading…")}, nil, 0, 1
	case len(m.items) == 0:
		return []string{m.pal.fg(m.pal.muted).Render("No messages yet.")}, nil, 0, 1
	}
	inChannel := m.view.kind == entryChannel
	focused := m.focus == PaneMain && m.mode == ModeNormal
	var lines []string
	starts := make([]int, 0, len(m.items))
	start, end := 0, 0
	for i, it := range m.items {
		starts = append(starts, len(lines))
		if i == m.mainCur {
			start = len(lines)
		}
		var keep, tail []string
		fresh := 0
		if inChannel {
			fresh = m.newReplies(it)
		}
		if it.replies > 0 {
			keep = append(keep, m.pal.fg(m.pal.accent).Render(fmt.Sprintf("↳ %d · %s", it.replies, clock(it.lastReply))))
		}
		if fresh > 0 {
			keep = append(keep, m.pal.fg(m.pal.insert).Bold(true).Render(fmt.Sprintf("%d new", fresh)))
		}
		if !inChannel {
			tail = append(tail, m.pal.fg(m.pal.muted).Render("#"+it.msg.Channel))
			if it.msg.Re != 0 {
				tail = append(tail, m.pal.fg(m.pal.muted).Render("in thread"))
			}
		}
		if it.reason != "" {
			tail = append(tail, m.pal.fg(m.pal.muted).Render(it.reason))
		}
		dot := " "
		if inChannel && (fresh > 0 || it.msg.ID > m.openBase && it.msg.Author != m.actor) {
			dot = m.pal.fg(m.pal.insert).Render("●")
		}
		w := inner - 2
		head := m.header(it.msg, w, keep, tail)
		badges := m.labels(it.msg)
		ownLine := false
		if badges != "" {
			if lg.Width(head)+2+lg.Width(badges) <= w {
				head += "  " + badges
			} else {
				ownLine = true
			}
		}
		lines = append(lines, fit(m.marker(i == m.mainCur, focused)+dot+head, inner))
		if ownLine {
			lines = append(lines, fit("  "+badges, inner))
		}
		lines = append(lines, fit("  "+m.highlight(it.msg, firstLine(it.msg.Text), m.pal.fg(m.pal.text)), inner), "")
		if i == m.mainCur {
			end = len(lines)
		}
	}
	m.mainRowLines = max(1, len(lines)/len(m.items))
	return lines, starts, start, end
}

// threadLines renders the root and replies. Labels get their own line, so a
// narrow pane wraps nothing and truncates no label; a reply that quotes a
// message shows a short quote line above its text.
func (m *Model) threadLines(inner int) ([]string, []int, int, int) {
	if inner <= 0 {
		return nil, nil, 0, 0
	}
	if len(m.thread) == 0 {
		return []string{m.pal.fg(m.pal.muted).Render("Select a message and press enter.")}, nil, 0, 1
	}
	byID := make(map[int64]bus.Message, len(m.thread))
	for _, msg := range m.thread {
		byID[msg.ID] = msg
	}
	var lines []string
	starts := make([]int, 0, len(m.thread))
	start, end := 0, 0
	for i, msg := range m.thread {
		starts = append(starts, len(lines))
		if i == m.threadCur {
			start = len(lines)
		}
		lines = append(lines, fit(m.marker(i == m.threadCur, m.focus == PaneThread)+m.header(msg, inner-1, nil, nil), inner))
		if l := m.labels(msg); l != "" {
			lines = append(lines, "  "+l)
		}
		if msg.ReplyTo != 0 {
			lines = append(lines, fit("  "+m.quote(msg.ReplyTo, byID, inner-2), inner))
		}
		text := m.highlight(msg, msg.Text, m.pal.fg(m.pal.text))
		wrapped := lg.NewStyle().Width(max(1, inner-2)).Render(text)
		for _, line := range strings.Split(wrapped, "\n") {
			lines = append(lines, "  "+strings.TrimRight(line, " "))
		}
		lines = append(lines, "")
		if i == m.threadCur {
			end = len(lines)
		}
	}
	return lines, starts, start, end
}

// quote is the short line naming the message a reply quotes, in w columns.
// The quoted author is truncated so at least quoteText columns of its text
// show.
func (m *Model) quote(id int64, byID map[int64]bus.Message, w int) string {
	const quoteText = 12
	q, ok := byID[id]
	if !ok {
		return m.pal.fg(m.pal.faint).Render(fmt.Sprintf("┃ ↪ #%d", id))
	}
	name := shortName(q.Author)
	if room := w - 4 - 2 - quoteText; lg.Width(name) > room {
		name = ansi.Truncate(name, max(4, room), "…")
	}
	return m.pal.fg(m.pal.faint).Render("┃ ↪ ") + m.pal.fg(m.pal.muted).Render(name+": "+firstLine(q.Text))
}

// header is one message's author and time in w columns, then keep, then
// tail. The time and keep (the reply count) always stay whole: the author is
// truncated first, and tail, the least important, gets only the room left.
func (m *Model) header(msg bus.Message, w int, keep, tail []string) string {
	right := m.pal.fg(m.pal.faint).Render("  " + clock(msg.CreatedAt))
	for _, k := range keep {
		right += "  " + k
	}
	name := displayName(msg.Author)
	nameW := min(lg.Width(name), max(1, w-lg.Width(right)))
	head := m.pal.fg(m.pal.author(msg.Author)).Bold(true).Render(ansi.Truncate(name, nameW, "…")) + right
	more := ""
	for _, t := range tail {
		more += "  " + t
	}
	if room := w - lg.Width(head); room >= 4 {
		head += ansi.Truncate(more, room, "…")
	}
	return head
}

// plural is "1 reply", "0 replies", "2 replies".
func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// clock is a message time: HH:MM today, else the date too.
func clock(t time.Time) string {
	t = t.Local()
	if y, mo, d := t.Date(); y == time.Now().Year() && mo == time.Now().Month() && d == time.Now().Day() {
		return t.Format("15:04")
	}
	return t.Format("Jan 2 15:04")
}

// labels renders a message's labels as badges, in key order: kind=decision
// is ◆ decision, step=S01 is S01, any other label is key=value.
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
	badge := lg.NewStyle().Background(m.pal.barBg)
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

// highlight styles text with base and marks each @token that resolved to a
// mention of msg: the acting actor's own mention stands out most.
func (m *Model) highlight(msg bus.Message, text string, base lg.Style) string {
	if len(msg.Mentions) == 0 {
		return base.Render(text)
	}
	user, _, _ := strings.Cut(msg.Author, "/")
	var b strings.Builder
	last := 0
	for _, loc := range mentionToken.FindAllStringSubmatchIndex(text, -1) {
		tokStart, tokEnd := loc[4], loc[5]
		token := strings.TrimRight(text[tokStart:tokEnd], ".-_")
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
		}
		if id == "" {
			continue
		}
		at := tokStart - 1 // the @
		b.WriteString(base.Render(text[last:at]))
		style := m.pal.fg(m.pal.accent).Bold(true)
		if id == m.actor {
			style = lg.NewStyle().Background(m.pal.insert).Foreground(m.pal.pillText).Bold(true)
		}
		b.WriteString(style.Render(text[at:tokEnd]))
		last = tokEnd
	}
	b.WriteString(base.Render(text[last:]))
	return b.String()
}

// displayName writes `user/profile` as "profile via user"; a bare user
// stays whole.
func displayName(actor string) string {
	if user, profile, ok := strings.Cut(actor, "/"); ok {
		return profile + " via " + user
	}
	return actor
}

// shortName is the profile alone, for quote lines.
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
	if m.mode == ModeInsert {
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
