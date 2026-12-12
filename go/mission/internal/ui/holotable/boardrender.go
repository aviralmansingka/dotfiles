package holotable

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"time"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Board's greys, on the holotable palette: board's bright, dim, muted and
// faint map to bright, text, grey2 and muted. Board's faint is darker than
// the palette's faint reads on a warm grey terminal, so it takes muted.
func (m *Model) bBright() lg.Style { return m.pal.fg(m.pal.bright) }
func (m *Model) bDim() lg.Style    { return m.pal.fg(m.pal.text) }
func (m *Model) bMuted() lg.Style  { return m.pal.fg(m.pal.grey2) }
func (m *Model) bFaint() lg.Style  { return m.pal.fg(m.pal.muted) }
func (m *Model) bRed() lg.Style    { return m.pal.fg(m.pal.alert) }

// stateIcons are board's lucide marks as terminal glyphs.
var stateIcons = map[BoardState]string{
	BoardWaiting:   "◌",
	BoardReady:     "○",
	BoardClaimed:   "◉",
	BoardBlocked:   "◫",
	BoardCompleted: "✓",
	BoardFailed:    "✗",
	BoardCanceled:  "⊘",
}

// stateColor is board's state colour: ready, claimed and blocked bright;
// completed muted (grey1); failed red; waiting and canceled faint (grey0).
func (m *Model) stateColor(s BoardState) color.Color {
	switch s {
	case BoardReady, BoardClaimed, BoardBlocked:
		return m.pal.bright
	case BoardCompleted:
		return m.pal.muted
	case BoardFailed:
		return m.pal.alert
	}
	return m.pal.faint
}

// stateMark is board's StateMark: the icon and the word, in the state's
// colour; ready, claimed and blocked keep a bright word beside an icon in
// their own colour (green, yellow, orange).
func (m *Model) stateMark(s BoardState, bold bool) string {
	word := m.pal.fg(m.stateColor(s)).Bold(bold)
	icon := word
	switch s {
	case BoardReady:
		icon = m.pal.fg(m.pal.stateReady).Bold(bold)
	case BoardClaimed:
		icon = m.pal.fg(m.pal.stateClaimed).Bold(bold)
	case BoardBlocked:
		icon = m.pal.fg(m.pal.stateBlocked).Bold(bold)
	default:
		return word.Render(stateIcons[s] + " " + string(s))
	}
	return icon.Render(stateIcons[s]) + word.Render(" "+string(s))
}

// leaseStyle is the countdown's colour: yellow, red under a minute, and
// muted once it ran out.
func (m *Model) leaseStyle(c *BoardClaim, now time.Time) lg.Style {
	switch {
	case c == nil || !c.Until.After(now):
		return m.bMuted()
	case c.Until.Sub(now) < time.Minute:
		return m.pal.fg(m.pal.leaseLow)
	}
	return m.pal.fg(m.pal.lease)
}

// needStyle is board's .need-state: faint, completed muted, failed red.
func (m *Model) needStyle(s BoardState) lg.Style {
	switch s {
	case BoardCompleted:
		return m.bMuted()
	case BoardFailed:
		return m.bRed()
	}
	return m.bFaint()
}

// findStep looks a task up among every loaded task.
func (m *Model) findStep(id string) (BoardStep, bool) {
	for _, t := range m.allSteps {
		if t.ID == id {
			return t, true
		}
	}
	for _, t := range m.boardSteps {
		if t.ID == id {
			return t, true
		}
	}
	return BoardStep{}, false
}

// needs is "S01 completed S03 ready": each id, then its state now.
func (m *Model) needs(t BoardStep, at time.Time) string {
	var parts []string
	for _, id := range t.Needs {
		part := m.bMuted().Render(shortStep(id, missionOf(t.ID)))
		if n, ok := m.findStep(id); ok {
			s := stateNow(n, at)
			part += " " + m.needStyle(s).Render(string(s))
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

// boardNow is board's "now" column: the one fact that matters for the state
// the task is in now, at most w columns. A holder shows as its role badge and
// long name, "T01 trooper-bus-store-1 · 9:28 left"; another user's "via user"
// goes before the lease is cut.
func (m *Model) boardNow(t BoardStep, at time.Time, w int) string {
	mu := m.bMuted()
	switch stateNow(t, at) {
	case BoardClaimed:
		left := lease(t.Claim, at)
		ls := m.leaseStyle(t.Claim, at).Render(left)
		b := m.badge(t.Claim.Actor) + " "
		for _, name := range []string{m.who(t.Claim.Actor), shortName(t.Claim.Actor)} {
			if lg.Width(b)+lg.Width(name)+3+lg.Width(left) <= w {
				return b + mu.Render(name+" · ") + ls
			}
		}
		if room := w - lg.Width(b) - 3 - lg.Width(left); room >= 4 {
			return b + mu.Render(ansi.Truncate(shortName(t.Claim.Actor), room, "…")+" · ") + ls
		}
		return mu.Render(ansi.Truncate(shortName(t.Claim.Actor), max(1, w-3-lg.Width(left)), "…")+" · ") + ls
	case BoardReady:
		if t.State == BoardClaimed {
			return mu.Render("lease ran out")
		}
		if t.For != "" {
			return ansi.Truncate(mu.Render("for ")+m.badge(t.For)+mu.Render(" "+m.who(t.For)), w, "…")
		}
		return ""
	case BoardWaiting:
		return ansi.Truncate(mu.Render("needs ")+m.needs(t, at), w, "…")
	case BoardBlocked:
		if t.Blocked == nil {
			return ""
		}
		if t.Blocked.Kind != "" {
			return ansi.Truncate(mu.Render(t.Blocked.Kind), w, "…")
		}
		return ansi.Truncate(mu.Render(firstLine(t.Blocked.Reason)), w, "…")
	case BoardCompleted:
		return ansi.Truncate(mu.Render(firstLine(t.Result)), w, "…")
	case BoardFailed, BoardCanceled:
		return ansi.Truncate(mu.Render(firstLine(t.Reason)), w, "…")
	}
	return ""
}

// labelChips are a task's labels as chips, key=value, in key order.
func (m *Model) labelChips(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if !strings.HasPrefix(k, "board.") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, m.tag(m.pal.solid, m.pal.chipText, false, k+"="+labels[k]))
	}
	return strings.Join(parts, " ")
}

// boardTitle is board's title column: the faint id, the first line, and the
// label chips.
func (m *Model) boardTitle(t BoardStep) string {
	return m.bFaint().Render(t.Step) + " " + m.bBright().Render(firstLine(t.Title))
}

// wideBoard is the width from which a row keeps board's five columns on one
// line; below it the "now" fact wraps under the title and the channel hides,
// as board's narrow layout does.
const wideBoard = 90

// boardCols is the Board list's column layout, kept so the column headers
// line up with the rows boardLines drew.
type boardCols struct {
	wide                          bool
	state, title, now, where, age int
}

// boardHeadRows is the column-header row over the Board list.
const boardHeadRows = 1

// boardHeadShown reports whether the Board list has rows, and so column
// headers above them.
func (m *Model) boardHeadShown() bool {
	return m.boardSrc != nil && m.boardLoaded && len(m.boardRows) > 0
}

// boardHeadLine is the muted column-header row over the Board list.
func (m *Model) boardHeadLine(w int) string {
	c, h := m.boardCols, m.bFaint()
	cell := func(s string, n int) string { return fit(h.Render(s), n) }
	age := h.Render(fmt.Sprintf("%*s", c.age, "age"))
	if c.wide {
		return fit(" "+cell("  state", c.state)+"  "+cell("task", c.title)+"  "+cell("status", c.now)+"  "+
			cell("channel", c.where)+"  "+age, w)
	}
	tw := max(1, w-1-c.state-2-2-c.age-1)
	return fit(" "+cell("  state", c.state)+"  "+cell("task", tw)+"  "+age, w)
}

// boardLines renders the Board list and returns the selected row's span.
func (m *Model) boardLines(w int) ([]string, []int, int, int) {
	if w <= 0 {
		return nil, nil, 0, 0
	}
	empty := func(s string) ([]string, []int, int, int) {
		pad := max(0, (w-lg.Width(s))/2)
		return []string{"", fit(strings.Repeat(" ", pad)+m.bFaint().Render(s), w)}, nil, 0, 1
	}
	switch {
	case m.boardSrc == nil:
		return empty("no Board source: run with --demo")
	case !m.boardLoaded:
		return empty("loading…")
	case len(m.boardRows) == 0 && len(m.boardChips) == 0:
		return empty("no steps")
	case len(m.boardRows) == 0:
		return empty("no steps match")
	}
	at := m.at
	m.boardHead = ""
	defer func() { m.boardHead = m.boardHeadLine(w) }()
	focused := m.focus == PaneMain && m.mode == ModeNormal
	const stateW, ageW = 11, 3
	where := func(t BoardStep) string { return "#" + channelName(t.Channel) }
	whereW, nowW := 0, 0
	for _, t := range m.boardRows {
		whereW = max(whereW, lg.Width(where(t)))
		nowW = max(nowW, lg.Width(m.boardNow(t, at, 36+pillW-badgeW)))
	}
	titleW := w - (1 + stateW + 2 + 2 + nowW + 2 + whereW + 2 + ageW + 1)
	if titleW < 24 {
		nowW = max(12, nowW-(24-titleW))
		titleW = w - (1 + stateW + 2 + 2 + nowW + 2 + whereW + 2 + ageW + 1)
	}
	wide := w >= wideBoard && titleW >= 16
	m.boardCols = boardCols{wide: wide, state: stateW, title: titleW, now: nowW, where: whereW, age: ageW}
	var lines []string
	start, end := 0, 0
	for i, t := range m.boardRows {
		cur := stateNow(t, at)
		age := m.bFaint().Render(fmt.Sprintf("%*s", ageW, ago(t.CreatedAt, at)))
		mark, title, fact := m.stateMark(cur, false), m.boardTitle(t), func(w int) string { return m.boardNow(t, at, w) }
		if t.ID == m.boardOut {
			// The card's task, left out by the chips: muted, and
			// saying so in place of its fact.
			mark = m.bFaint().Render(stateIcons[cur] + " " + string(cur))
			title = m.bFaint().Render(t.Step + " " + firstLine(t.Title))
			fact = func(w int) string { return ansi.Truncate(m.bFaint().Italic(true).Render(m.cardNote()), w, "…") }
		}
		// Every task is two rows: the columns, then its tags under the task
		// column (and, when narrow, the status after them).
		tags := m.labelChips(t.Labels)
		var row []string
		if wide {
			row = []string{
				" " + fit(mark, stateW) + "  " + fit(title, titleW) + "  " +
					fit(fact(nowW), nowW) + "  " + fit(m.bFaint().Render(where(t)), whereW) + "  " + age,
				strings.Repeat(" ", 1+stateW+2) + ansi.Truncate(tags, titleW, "…"),
			}
		} else {
			tw := max(1, w-1-stateW-2-2-ageW-1)
			second := tags
			if f := fact(max(1, tw)); f != "" {
				if second != "" {
					second += "  "
				}
				second += f
			}
			row = []string{
				" " + fit(mark, stateW) + "  " + fit(title, tw) + "  " + age,
				strings.Repeat(" ", 1+stateW+2) + ansi.Truncate(second, max(1, w-1-stateW-2), "…"),
			}
		}
		if i == m.mainCur {
			start, end = len(lines), len(lines)+len(row)
		}
		for _, line := range row {
			if i == m.mainCur {
				line = m.selected(line, w, focused)
			} else {
				line = fit(line, w)
			}
			lines = append(lines, line)
		}
	}
	m.mainRowLines = max(1, len(lines)/len(m.boardRows))
	return lines, nil, start, end
}

// liveDot is board's live indicator: an accent dot and "live" while the feed
// follows, a faint one while it reconnects.
func (m *Model) liveDot(ok bool) string {
	if ok {
		return m.pal.fg(m.pal.accent).Render("●") + " " + m.bMuted().Render("live")
	}
	return m.bFaint().Render("● reconnecting")
}

// headLine is a title, faint meta, and the live dot at the right edge.
func (m *Model) headLine(w int, title, meta string, focused, ok bool) string {
	left := " " + m.titleStyle(focused).Render(title)
	if meta != "" {
		left += "  " + m.bFaint().Render(meta)
	}
	dot := m.liveDot(ok) + " "
	if lg.Width(left)+2+lg.Width(dot) > w {
		return fit(left, w)
	}
	return fit(left, w-lg.Width(dot)) + dot
}

// chipPill is one filter chip with its ×, a tag with half-block ends, its text cut with … only when
// the chip is wider than w columns; the × always stays.
func (m *Model) chipPill(c chip, w int) string {
	fill := lg.NewStyle().Background(m.pal.solid).Foreground(m.pal.text)
	caps := m.pal.fg(m.pal.solid)
	x := fill.Foreground(m.pal.muted).Render("×") + caps.Render(tagEndRight)
	text := chipText(c) + " "
	if 1+lg.Width(text)+lg.Width(x) > w {
		text = ansi.Truncate(text, max(1, w-lg.Width(x)-2), "…") + " "
	}
	return caps.Render(tagEndLeft) + fill.Render(text) + x
}

func (m *Model) chipsLines(chips []chip, w int) []string {
	var lines []string
	line := ""
	for _, c := range chips {
		p := m.chipPill(c, w-1)
		switch {
		case line == "":
			line = " " + p
		case lg.Width(line)+1+lg.Width(p) <= w:
			line += " " + p
		default:
			lines, line = append(lines, fit(line, w)), " "+p
		}
	}
	if line != "" {
		lines = append(lines, fit(line, w))
	}
	return lines
}

func (m *Model) mainHeadLines(w int) []string {
	focused := m.focus == PaneMain && m.mode == ModeNormal
	inner := w - 2
	note := m.notice()
	_, mainW, _ := m.columns()
	covered := mainW == 0
	if covered {
		focused = m.focus == PaneThread
	}
	if !(m.opened && m.view.kind == entryBoard) {
		title, sub := m.paneHead(inner)
		sections := []string{" " + m.pal.fg(m.pal.muted).Render(sub)}
		if len(m.msgChips) > 0 {
			sections = append(sections, m.chipsLines(m.msgChips, inner)...)
		}
		return m.headBox(w, " "+m.titleStyle(focused).Render(title), sections, focused, note)
	}
	title := m.headLine(inner, "Board", "oldest first", focused, m.errs[srcBoard] == nil && m.boardSrc != nil)
	if covered {
		title = m.closeTitle("task", inner, focused, m.cardNote())
	}
	sections := m.chipsLines(m.boardChips, inner)
	return m.headBox(w, title, sections, focused, note)
}

// eventTime is an event's time: HH:MM today, else the date too.
func eventTime(t time.Time) string { return clock(t) }

// detailLines renders board's task card for the right pane, then the event
// history and the thread link.
func (m *Model) detailLines(w int) []string {
	if w <= 0 {
		return nil
	}
	if !m.detail.loaded {
		return []string{fit(" "+m.bFaint().Render("loading…"), w)}
	}
	t := m.detail.task
	at := m.at
	cur := stateNow(t, at)
	textW := max(1, w-2)
	var out []string
	add := func(s string) { out = append(out, fit(" "+s, w)) }
	blank := func() { out = append(out, "") }

	// The root's text: the id and the title.
	for i, line := range wrapWords(t.Step+" "+firstLine(t.Title), textW) {
		if i == 0 {
			rest := strings.TrimPrefix(line, t.Step)
			add(m.bFaint().Render(t.Step) + m.bBright().Bold(true).Render(rest))
		} else {
			add(m.bBright().Bold(true).Render(line))
		}
	}
	if chips := m.labelChips(t.Labels); chips != "" {
		add(chips)
	}
	blank()

	// The head line: the mark, then the holder and lease, or the lapse.
	// A part's badge, when it has one, goes before its text.
	type part struct {
		pre, badge, text string
		st               lg.Style
	}
	var parts []part
	switch {
	case cur == BoardClaimed:
		parts = []part{{"by ", m.badge(t.Claim.Actor), m.who(t.Claim.Actor), m.bMuted()}, {"", "", lease(t.Claim, at), m.leaseStyle(t.Claim, at)}}
	case lapsed(t, at):
		parts = []part{{"", m.badge(t.Claim.Actor), m.who(t.Claim.Actor) + "'s lease ran out", m.bMuted()}}
	}
	head := m.stateMark(cur, true)
	for _, p := range parts {
		b := m.bMuted().Render(p.pre)
		if p.badge != "" {
			b += p.badge + " "
		}
		if lg.Width(head)+3+lg.Width(b)+len([]rune(p.text)) <= textW {
			head += m.bFaint().Render(" · ") + b + p.st.Render(p.text)
			continue
		}
		add(head)
		lines := wrapWords(p.text, max(1, textW-2-lg.Width(b)))
		for i, line := range lines {
			lead := "  " + strings.Repeat(" ", lg.Width(b))
			if i == 0 {
				lead = m.bFaint().Render("· ") + b
			}
			if i < len(lines)-1 {
				add(lead + p.st.Render(line))
			} else {
				head = lead + p.st.Render(line)
			}
		}
	}
	add(head)
	blank()

	// The facts.
	fact := func(k, v string) {
		const keyW = 7
		lines := wrapWords(v, max(1, textW-keyW))
		for i, line := range lines {
			lead := strings.Repeat(" ", keyW)
			if i == 0 {
				lead = m.bFaint().Render(fmt.Sprintf("%-*s", keyW, k))
			}
			add(lead + m.bDim().Render(line))
		}
	}
	// An actor fact: the badge, then the long name.
	actorFact := func(k, actor string) {
		add(m.bFaint().Render(fmt.Sprintf("%-7s", k)) + m.badge(actor) + " " +
			m.bDim().Render(ansi.Truncate(m.who(actor), max(1, textW-7-pillW-1), "…")))
	}
	actorFact("owner", t.Owner)
	if t.For != "" {
		actorFact("for", t.For)
	}
	if len(t.Needs) > 0 {
		add(m.bFaint().Render(fmt.Sprintf("%-7s", "needs")) + ansi.Truncate(m.needs(t, at), max(1, textW-7), "…"))
	}
	if t.Blocked != nil && cur == BoardBlocked {
		held := t.Blocked.Reason
		if t.Blocked.Kind != "" {
			held = "[" + t.Blocked.Kind + "] " + held
		}
		fact("held", held)
	}
	if t.Result != "" {
		fact("result", t.Result)
	}
	if t.Reason != "" {
		fact("reason", t.Reason)
	}

	if cur == BoardClaimed && t.Claim != nil && t.Claim.Actor == m.actor {
		blank()
		for _, line := range wrapWords(elsewhereHint, textW) {
			add(m.bFaint().Italic(true).Render(line))
		}
	}

	// The history: every event, oldest first, in vb tail's words.
	blank()
	label := "history "
	add(m.bFaint().Render(label) + m.pal.fg(m.pal.line).Render(strings.Repeat("─", max(0, textW-len(label)))))
	timeW := 0
	for _, e := range m.detail.events {
		timeW = max(timeW, lg.Width(eventTime(e.At)))
	}
	// Each event: its time, the badge of who did it in the avatar column,
	// then vb tail's words.
	mission := missionOf(t.ID)
	for _, e := range m.detail.events {
		text := "task " + eventLine(e, func(id string) string { return shortStep(id, mission) }, m.who)
		indent := timeW + 1 + pillW + 1
		lines := wrapWords(text, max(1, textW-indent))
		for i, line := range lines {
			lead := strings.Repeat(" ", indent)
			if i == 0 {
				b := strings.Repeat(" ", pillW)
				if e.By != "" {
					b = m.avatar(e.By)
				}
				lead = m.bFaint().Render(fmt.Sprintf("%*s", timeW, eventTime(e.At))) + " " + b + " "
			}
			add(lead + m.bDim().Render(line))
		}
	}

	// The link to the step's thread.
	blank()
	if t.Thread != 0 {
		add(m.pal.fg(m.pal.insert).Render("o") + " " + m.pal.fg(m.pal.link).Bold(true).Render("open thread") +
			m.bFaint().Render(" in #"+channelName(t.Channel)))
	} else {
		add(m.bFaint().Render("no thread yet"))
	}
	return out
}

func (m *Model) cardNote() string {
	if m.boardOut == m.detail.id && m.detail.id != "" {
		return "not in this filter"
	}
	return ""
}

// boardPane is board's thread pane for a task under the shared header box,
// w columns: a "task" title row with "q close", then the card and the
// history. It has no composer: o opens the step's thread, where a reply
// goes. A card covering the main pane takes its title row from the header
// box instead.
func (m *Model) boardPane(w, h int) []string {
	var lines []string
	if _, mainW, _ := m.columns(); mainW > 0 {
		lines = append(lines, m.closeTitle("task", w, m.focus == PaneThread, m.cardNote()))
	}
	lines = append(lines, window(m.threadText, m.threadVP, w, h-len(lines), strings.Repeat(" ", w))...)
	return pad(lines, w, h)
}
