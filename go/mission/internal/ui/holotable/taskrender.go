package holotable

import (
	"cmp"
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
var stateIcons = map[TaskState]string{
	TaskWaiting:   "◌",
	TaskReady:     "○",
	TaskClaimed:   "◉",
	TaskBlocked:   "◫",
	TaskCompleted: "✓",
	TaskFailed:    "✗",
	TaskCanceled:  "⊘",
}

// stateColor is board's state colour: ready, claimed and blocked bright;
// completed muted (grey1); failed red; waiting and canceled faint (grey0).
func (m *Model) stateColor(s TaskState) color.Color {
	switch s {
	case TaskReady, TaskClaimed, TaskBlocked:
		return m.pal.bright
	case TaskCompleted:
		return m.pal.muted
	case TaskFailed:
		return m.pal.alert
	}
	return m.pal.faint
}

// stateMark is board's StateMark: the icon and the word, in the state's
// colour; ready, claimed and blocked keep a bright word beside an icon in
// their own colour (green, yellow, orange).
func (m *Model) stateMark(s TaskState, bold bool) string {
	word := m.pal.fg(m.stateColor(s)).Bold(bold)
	icon := word
	switch s {
	case TaskReady:
		icon = m.pal.fg(m.pal.stateReady).Bold(bold)
	case TaskClaimed:
		icon = m.pal.fg(m.pal.stateClaimed).Bold(bold)
	case TaskBlocked:
		icon = m.pal.fg(m.pal.stateBlocked).Bold(bold)
	default:
		return word.Render(stateIcons[s] + " " + string(s))
	}
	return icon.Render(stateIcons[s]) + word.Render(" "+string(s))
}

// leaseStyle is the countdown's colour: yellow, red under a minute, and
// muted once it ran out.
func (m *Model) leaseStyle(c *TaskClaim, now time.Time) lg.Style {
	switch {
	case c == nil || !c.Until.After(now):
		return m.bMuted()
	case c.Until.Sub(now) < time.Minute:
		return m.pal.fg(m.pal.leaseLow)
	}
	return m.pal.fg(m.pal.lease)
}

// needStyle is board's .need-state: faint, completed muted, failed red.
func (m *Model) needStyle(s TaskState) lg.Style {
	switch s {
	case TaskCompleted:
		return m.bMuted()
	case TaskFailed:
		return m.bRed()
	}
	return m.bFaint()
}

// findTask looks a task up among every loaded task.
func (m *Model) findTask(id string) (Task, bool) {
	for _, t := range m.allTasks {
		if t.ID == id {
			return t, true
		}
	}
	for _, t := range m.tasks {
		if t.ID == id {
			return t, true
		}
	}
	return Task{}, false
}

// needs is "S01 completed S03 ready": each id, then its state now.
func (m *Model) needs(t Task, at time.Time) string {
	var parts []string
	for _, id := range t.Needs {
		part := m.bMuted().Render(shortStep(id, missionOf(t.ID)))
		if n, ok := m.findTask(id); ok {
			s := stateNow(n, at)
			part += " " + m.needStyle(s).Render(string(s))
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

// taskNow is board's "now" column: the one fact that matters for the state
// the task is in now, at most w columns. A holder shows as its role badge and
// long name, "T01 trooper-bus-store-1 · 9:28 left"; another user's "via user"
// goes before the lease is cut.
func (m *Model) taskNow(t Task, at time.Time, w int) string {
	mu := m.bMuted()
	switch stateNow(t, at) {
	case TaskClaimed:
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
	case TaskReady:
		if t.State == TaskClaimed {
			return mu.Render("lease ran out")
		}
		if t.For != "" {
			return ansi.Truncate(mu.Render("for ")+m.badge(t.For)+mu.Render(" "+m.who(t.For)), w, "…")
		}
		return ""
	case TaskWaiting:
		if t.Reason != "" {
			why := withNextCheck(firstLine(t.Reason), t.NextCheck)
			if strings.HasPrefix(why, "merging") {
				why = mergingIcon + " " + why
			}
			return ansi.Truncate(mu.Render(why), w, "…")
		}
		return ansi.Truncate(mu.Render("needs ")+m.needs(t, at), w, "…")
	case TaskBlocked:
		if t.Blocked == nil {
			return ""
		}
		if t.Blocked.Kind != "" {
			return ansi.Truncate(mu.Render(t.Blocked.Kind), w, "…")
		}
		return ansi.Truncate(mu.Render(firstLine(t.Blocked.Reason)), w, "…")
	case TaskCompleted:
		return ansi.Truncate(mu.Render(firstLine(t.Result)), w, "…")
	case TaskFailed, TaskCanceled:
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

// taskTitle is board's title column: the faint id, the first line, and the
// label chips.
func (m *Model) taskTitle(t Task) string {
	return m.bFaint().Render(t.Step) + " " + m.bBright().Render(firstLine(t.Title))
}

// wideTasks is the width from which a row keeps board's five columns on one
// line; below it the "now" fact wraps under the title and the channel hides,
// as board's narrow layout does.
const wideTasks = 90

const titleRoom, whereFloor, nowFloor = 24, 24, 12

// taskCols is the tasks list's column layout, kept so the column headers
// line up with the rows taskLines drew.
type taskCols struct {
	wide                          bool
	state, title, now, where, age int
}

// taskHeadRows is the column-header row over the tasks list.
const taskHeadRows = 1

// taskHeadShown reports whether the tasks list has rows, and so column
// headers above them.
func (m *Model) taskHeadShown() bool {
	return m.tasksSrc != nil && m.tasksLoaded && len(m.taskRows) > 0
}

// taskHeadLine is the muted column-header row over the tasks list.
func (m *Model) taskHeadLine(w int) string {
	c, h := m.taskCols, m.bFaint()
	cell := func(s string, n int) string { return fit(h.Render(s), n) }
	age := h.Render(fmt.Sprintf("%*s", c.age, "age"))
	if c.wide {
		return fit(" "+cell("  state", c.state)+"  "+cell("task", c.title)+"  "+cell("status", c.now)+"  "+
			cell("channel", c.where)+"  "+age, w)
	}
	tw := max(1, w-1-c.state-2-2-c.age-1)
	return fit(" "+cell("  state", c.state)+"  "+cell("task", tw)+"  "+age, w)
}

// taskLines renders the tasks list and returns the selected row's span.
func (m *Model) taskLines(w int) ([]string, []int, int, int) {
	if w <= 0 {
		return nil, nil, 0, 0
	}
	empty := func(s string) ([]string, []int, int, int) {
		pad := max(0, (w-lg.Width(s))/2)
		return []string{"", fit(strings.Repeat(" ", pad)+m.bFaint().Render(s), w)}, nil, 0, 1
	}
	switch {
	case m.tasksSrc == nil:
		return empty(cmp.Or(m.tasksNone, "no task source"))
	case !m.tasksLoaded && m.errs[srcTasks] != nil:
		return empty("tasks unavailable: " + errorText(m.errs[srcTasks]))
	case !m.tasksLoaded:
		return empty("loading…")
	case len(m.taskRows) == 0 && len(m.taskChips) == 0 && m.taskTab == 0:
		return empty("no open tasks")
	case len(m.taskRows) == 0:
		return empty("no tasks match")
	}
	at := m.at
	m.taskHead = ""
	defer func() { m.taskHead = m.taskHeadLine(w) }()
	focused := m.focus == PaneMain && m.mode == ModeNormal
	const stateW, ageW = 11, 3
	where := func(t Task) string { return "#" + channelName(t.Channel) }
	whereW, nowW, titleFull := 0, 0, 0
	for _, t := range m.taskRows {
		whereW = max(whereW, lg.Width(where(t)))
		nowW = max(nowW, lg.Width(m.taskNow(t, at, 36+pillW-badgeW)))
		titleFull = max(titleFull, lg.Width(m.taskTitle(t)))
	}
	titleW := w - (1 + stateW + 2 + 2 + nowW + 2 + whereW + 2 + ageW + 1)
	giveWay := func(col *int, floor, upTo int) {
		if n := min(upTo-titleW, *col-floor); n > 0 {
			*col -= n
			titleW += n
		}
	}
	giveWay(&whereW, whereFloor, max(titleFull, titleRoom))
	giveWay(&nowW, nowFloor, titleRoom)
	wide := w >= wideTasks && titleW >= 16
	m.taskCols = taskCols{wide: wide, state: stateW, title: titleW, now: nowW, where: whereW, age: ageW}
	var lines []string
	starts := make([]int, 0, len(m.taskRows))
	start, end := 0, 0
	for i, t := range m.taskRows {
		starts = append(starts, len(lines))
		cur := stateNow(t, at)
		age := m.bFaint().Render(fmt.Sprintf("%*s", ageW, ago(t.CreatedAt, at)))
		mark, title, fact := m.stateMark(cur, false), m.taskTitle(t), func(w int) string { return m.taskNow(t, at, w) }
		if t.ID == m.taskOut {
			// The card's task, left out by the tab or the chips: muted, and
			// saying so in place of its fact.
			mark = m.bFaint().Render(stateIcons[cur] + " " + string(cur))
			title = m.bFaint().Render(t.Step + " " + firstLine(t.Title))
			fact = func(w int) string { return ansi.Truncate(m.bFaint().Italic(true).Render(m.outNote), w, "…") }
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
	m.mainRowLines = max(1, len(lines)/len(m.taskRows))
	return lines, starts, start, end
}

// liveDot is board's live indicator: an accent dot and "live" while the feed
// follows, a faint one while it reconnects, and nothing without a source.
func (m *Model) liveDot() string {
	switch {
	case m.tasksSrc == nil:
		return ""
	case m.errs[srcTasks] == nil:
		return m.pal.fg(m.pal.accent).Render("●") + " " + m.bMuted().Render("live")
	}
	return m.bFaint().Render("● reconnecting")
}

// headLine is a title, faint meta, and the live dot at the right edge.
func (m *Model) headLine(w int, title, meta string, focused bool) string {
	left := " " + m.titleStyle(focused).Render(title)
	if meta != "" {
		left += "  " + m.bFaint().Render(meta)
	}
	dot := m.liveDot()
	if dot == "" {
		return fit(left, w)
	}
	dot += " "
	if lg.Width(left)+2+lg.Width(dot) > w {
		return fit(left, w)
	}
	return fit(left, w-lg.Width(dot)) + dot
}

// tabsLine is board's state tabs: plain words, the current one underlined in
// the accent. When they do not fit, a window around the current tab shows.
func (m *Model) tabsLine(w int) string {
	render := func(i int) string {
		if i == m.taskTab {
			return m.pal.fg(m.pal.accent).Bold(true).Underline(true).Render(taskTabs[i])
		}
		return m.bMuted().Render(taskTabs[i])
	}
	// Tabs are split by a muted │ with a space each side.
	width := func(from, to int) int {
		n := 0
		for i := from; i < to; i++ {
			n += len(taskTabs[i]) + 3
		}
		return n - 2
	}
	from, to := 0, len(taskTabs)
	marks := func() int { // the lead, and ‹ and › when cut
		n := 1
		if from > 0 {
			n = 2
		}
		if to < len(taskTabs) {
			n += 2
		}
		return n
	}
	for width(from, to)+marks() > w && to-from > 1 {
		// Drop from the end farther from the current tab.
		if m.taskTab-from > to-1-m.taskTab {
			from++
		} else {
			to--
		}
	}
	var parts []string
	for i := from; i < to; i++ {
		parts = append(parts, render(i))
	}
	sep := m.pal.fg(m.pal.frame).Render(" │ ")
	line := " " + strings.Join(parts, sep)
	if from > 0 {
		line = m.bFaint().Render("‹ ") + strings.Join(parts, sep)
	}
	if to < len(taskTabs) {
		line += m.bFaint().Render(" ›")
	}
	return fit(line, w)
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

// chipsWidth is the width of the chips set on one row, uncut, with a
// leading space and one space between them.
func (m *Model) chipsWidth(chips []chip) int {
	n := 0
	for _, c := range chips {
		n += 1 + lg.Width(m.chipPill(c, 1<<20))
	}
	return n
}

// chipsLines are the active filters as chips with an ×, wrapped onto as
// many rows of w columns as they need, so none is hidden and x removes the
// last one shown. Only a chip wider than a whole row is cut, its × kept.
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

// mainHeadLines is the main pane's header box: board's header, then under
// the divider its tabs and chips, for the tasks view; else the channel's
// title, then its path and counts.
//
// It spans the main pane and the thread pane or card beside it, as Slack's
// channel header does. When the card covers the main pane, the box's title
// row is the card's, "task" and "esc close", over the tasks view's tabs.
func (m *Model) mainHeadLines(w int) []string {
	focused := m.focus == PaneMain && m.mode == ModeNormal
	inner := w - 2
	note := m.notice()
	_, mainW, _ := m.settled()
	covered := mainW == 0
	if covered {
		focused = m.focus == PaneThread
	}
	if !(m.opened && m.view.kind == entryTasks) {
		title, sub := m.paneHead(inner)
		sections := []string{" " + m.pal.fg(m.pal.muted).Render(sub)}
		if len(m.msgChips) > 0 {
			sections = append(sections, m.chipsLines(m.msgChips, inner)...)
		}
		head := m.burger() + " " + m.titleStyle(focused).Render(title)
		if m.drawer() {
			head = fit(head, w-5) + m.pal.fg(m.pal.accent).Bold(true).Render("⌕") + " "
		}
		return m.headBox(w, head, sections, focused, note)
	}
	burger := m.burger()
	title := m.headLine(inner-lg.Width(burger), "tasks", "oldest first", focused)
	if covered {
		title = m.closeTitle("task", inner-lg.Width(burger), focused, m.cardNote())
	}
	title = burger + title
	// Board sets the chips on the tabs row when they fit there; else they
	// wrap onto rows of their own. The fit is measured on the chips uncut,
	// so none is cut to fit.
	tabs := m.tabsLine(inner)
	var sections []string
	both := strings.TrimRight(ansi.Strip(tabs), " ")
	switch {
	case len(m.taskChips) == 0:
		sections = []string{tabs}
	case !strings.HasSuffix(both, "›") && lg.Width(both)+m.chipsWidth(m.taskChips) <= inner:
		one := m.chipsLines(m.taskChips, inner-lg.Width(both))
		sections = []string{fit(ansi.Truncate(tabs, lg.Width(both), "")+one[0], inner)}
	default:
		sections = append([]string{tabs}, m.chipsLines(m.taskChips, inner)...)
	}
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
	case cur == TaskClaimed:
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
	if t.Owner != "" {
		actorFact("owner", t.Owner)
	}
	if t.For != "" {
		actorFact("for", t.For)
	}
	if len(t.Needs) > 0 {
		add(m.bFaint().Render(fmt.Sprintf("%-7s", "needs")) + ansi.Truncate(m.needs(t, at), max(1, textW-7), "…"))
	}
	if t.Blocked != nil && cur == TaskBlocked {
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
		fact("reason", withNextCheck(t.Reason, t.NextCheck))
	}

	offers := m.offered(t)
	if len(offers) > 0 && !m.phone() {
		blank()
		var primary []string
		for _, o := range offers {
			if o.primary {
				primary = append(primary, m.tag(m.pal.bright, m.pal.pillText, true, o.keyHint()+" "+o.label))
			}
		}
		if row := strings.Join(primary, " "); lg.Width(row) <= textW {
			if row != "" {
				add(row)
			}
		} else {
			for _, p := range primary {
				add(p)
			}
		}
		for _, o := range offers {
			if o.primary {
				continue
			}
			st := m.bDim()
			if o.danger {
				add(m.pal.fg(m.pal.line).Render(strings.Repeat("─", min(textW, 20))))
				st = m.pal.fg(m.pal.warn)
			}
			add(m.pal.fg(m.pal.insert).Render(fmt.Sprintf("%-7s", o.keyHint())) + " " + st.Render(o.label))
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
		add(m.keyHint(m.pal.fg(m.pal.insert).Render("space o")+" ") + m.pal.fg(m.pal.link).Bold(true).Render("open thread") +
			m.bFaint().Render(" in #"+channelName(t.Channel)))
	} else {
		add(m.bFaint().Render("no thread yet"))
	}
	return out
}

// cardNote says why the card's task is muted in the list, when a tab, the
// chips or a live change left it out.
func (m *Model) cardNote() string {
	if m.taskOut == m.detail.id && m.detail.id != "" {
		return m.outNote
	}
	return ""
}

// taskPane is board's thread pane for a task under the shared header box,
// w columns: a "task" title row with "esc close", then the card and the
// history. It has no composer: o opens the step's thread, where a reply
// goes. A card covering the main pane takes its title row from the header
// box instead.
func (m *Model) taskPane(w, h int) []string {
	var lines []string
	if _, mainW, _ := m.settled(); mainW > 0 {
		lines = append(lines, m.closeTitle("task", w, m.focus == PaneThread, m.cardNote()))
	}
	return pad(append(lines, m.taskCard(w, h-len(lines))...), w, h)
}

func (m *Model) taskCard(w, h int) []string {
	var note []string
	if m.acting != nil && m.covered() {
		note = m.composerBox(w, m.filter.View(), true, m.promptMark())
	} else if m.flash != "" && m.covered() {
		for _, line := range wrapWords(m.flash, max(1, w-3)) {
			note = append(note, "  "+m.pal.fg(m.pal.warn).Render(line))
		}
	}
	rows := max(0, h-len(note))
	return append(pad(window(m.threadText, m.threadVP, w, rows, strings.Repeat(" ", w)), w, rows), note...)
}
