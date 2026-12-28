package holotable

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type barButton struct {
	label string
	main  bool
	act   func() tea.Cmd
}

func (m *Model) button(label string, main bool, act action) barButton {
	return barButton{label, main, func() tea.Cmd { return m.do(act) }}
}

func (m *Model) barButtons() []barButton {
	if !m.phone() || m.mode != ModeNormal || !m.opened || m.help || m.viewer != nil {
		return nil
	}
	more := barButton{"More", false, run(m.openMenu)}
	msg, picked := m.selectedMsg()
	switch m.screen() {
	case screenChannel, screenThread:
		if !picked || m.onComms() {
			return nil
		}
		if m.focus == PaneThread && m.threadDecisionWaiting() {
			return []barButton{m.button("Answer", true, actAnswer), m.button("Reply", false, actReply), more}
		}
		return []barButton{m.button("Reply", true, actReply), {"React", false, run(m.openReactions)}, more}
	case screenInbox:
		if !picked {
			return []barButton{{"Filter", false, m.openInboxFilters}}
		}
		if _, _, checkpoint := checkpointOf(msg); checkpoint || msg.Labels["kind"] == "decision" && !m.decided(msg) {
			return []barButton{m.button("Answer", true, actAnswer), m.button("Done", false, actDone), more}
		}
		return []barButton{m.button("Done", true, actDone), m.button("Snooze", false, actSnooze), more}
	case screenTags:
		if picked {
			return []barButton{m.button("Reply", true, actReply), m.button("Open", false, actOpen), more}
		}
	case screenScheduled:
		if _, ok := m.selectedSchedule(); ok {
			return []barButton{{"Edit", true, func() tea.Cmd { return m.startSchedEdit(false) }}, {"Time", false, func() tea.Cmd { return m.startSchedEdit(true) }}, more}
		}
	case screenNotes:
		back := barButton{"Chat", false, m.back}
		if n, ok := m.selectedNote(); ok && n.Source != 0 {
			return []barButton{{"Open message", true, m.openNote}, back, more}
		} else if ok {
			return []barButton{back, more}
		}
		return []barButton{back}
	case screenTasks:
		filter := m.button("Filter", false, actFind)
		t, ok := m.linkTask()
		if !ok {
			return []barButton{filter}
		}
		out := []barButton{m.button("Open "+t.Step, true, actOpen)}
		if t.Thread != 0 {
			out = append(out, barButton{"Thread", false, m.goLink})
		}
		return append(out, filter)
	case screenTaskCard:
		return m.taskButtons(more)
	case screenClones:
		return []barButton{m.button("Open day", true, actOpen), m.button("‹ Day", false, actLeft), m.button("Day ›", false, actRight), m.button("Range", false, actWindow)}
	case screenClonesDay:
		switch r, ok := m.laneRow(); {
		case ok && r.kind == rowLane:
			return []barButton{m.button("Open agent", true, actOpenAgent), m.button("‹ Turn", false, actLeft), m.button("Turn ›", false, actRight), more}
		case ok:
			return []barButton{m.button("Unfold", true, actOpen), more}
		}
		return []barButton{m.button("Range", false, actWindow)}
	case screenTickets:
		finished := barButton{"Finished", false, m.toggleFinishedTickets}
		if m.tickets.finished {
			finished.label = "Unfinished"
		}
		if t, ok := m.selectedTicket(); ok {
			return []barButton{m.button("Open", true, actOpen), {"Copy link", false, func() tea.Cmd { return m.clip(t.URL) }}, finished}
		}
		return []barButton{finished}
	case screenTicket:
		t, _ := m.openTicket()
		return []barButton{{"Copy link", true, func() tea.Cmd { return m.clip(t.URL) }}, m.button("Back", false, actEscape)}
	case screenBoard, screenMission, screenEdits:
		return m.missionButtons(more)
	case screenProjects:
		r, ok := m.projRow()
		var out []barButton
		if ok && r.path != "" {
			out = append(out, m.button("Open", true, actOpen))
		}
		if m.projects != nil {
			out = append(out, m.button("New", len(out) == 0, actNew))
		}
		if ok && r.path == "" {
			out = append(out, m.button("Fold", false, actOpen))
		}
		if len(out) > 0 {
			return append(out, more)
		}
	}
	return nil
}

func (m *Model) taskButtons(more barButton) []barButton {
	t, ok := m.linkTask()
	if !ok {
		return nil
	}
	var out []barButton
	if m.detail.loaded {
		for _, mv := range m.offered(t) {
			label := strings.TrimSuffix(strings.ToUpper(mv.label[:1])+mv.label[1:], "…")
			b := barButton{strings.ReplaceAll(label, " the ", " "), len(out) == 0 && !mv.danger, func() tea.Cmd { return m.taskAction(mv.key) }}
			if mv.danger {
				out = append(out, b)
				continue
			}
			at := slices.IndexFunc(out, func(o barButton) bool { return strings.HasPrefix(o.label, "Cancel") })
			if at < 0 {
				at = len(out)
			}
			out = slices.Insert(out, at, b)
		}
	}
	if t.Thread != 0 {
		out = append(out, barButton{"Thread", false, m.goLink})
	}
	if len(out) > 3 {
		out = append(out[:2], more)
	}
	return out
}

func (m *Model) buttonRows() int {
	if m.rows >= tallTouchHeight {
		return 3
	}
	return 1
}

func (m *Model) docked() bool { return m.screen() == screenChannel || m.screen() == screenThread }

func (m *Model) footButtons() []barButton {
	if m.popupOpen() || m.docked() {
		return nil
	}
	return m.barButtons()
}

func (m *Model) footRows() int {
	if len(m.footButtons()) == 0 {
		return 0
	}
	if n := m.buttonRows(); n > 1 {
		return n + 1
	}
	return 1
}

func (m *Model) foot() []string {
	n := m.rows - m.height
	if n <= 0 {
		return nil
	}
	rows := make([]string, 0, n)
	if n > 1 {
		rows = append(rows, fit("", m.width))
	}
	return pad(append(rows, m.buttonLines(m.footButtons(), m.width)...), m.width, n)
}

func (m *Model) barShown(thread bool) bool {
	return m.docked() && thread == (m.focus == PaneThread) && (!thread || m.threadOpen) && len(m.barButtons()) > 0
}

func barWidths(bar []barButton, w int) []int {
	parts := 0
	for _, b := range bar {
		parts++
		if b.main {
			parts++
		}
	}
	room := w - len(bar) - 1
	var out []int
	for i, b := range bar {
		n := room / parts
		if b.main {
			n *= 2
		}
		if i == len(bar)-1 {
			for _, o := range out {
				room -= o
			}
			n = room
		}
		out = append(out, n)
	}
	return out
}

func buttonAt(bar []barButton, x, w int) int {
	left := 1
	for i, n := range barWidths(bar, w) {
		if x < left+n+1 {
			return i
		}
		left += n + 1
	}
	return len(bar) - 1
}

func (m *Model) buttonLines(bar []barButton, w int) []string {
	if len(bar) == 0 {
		return nil
	}
	widths := barWidths(bar, w)
	corners := [4]string{"▟", "▙", "▜", "▛"}
	if m.gfx.powerline {
		corners = [4]string{"\U0001fb41", "\U0001fb4c", "\U0001fb52", "\U0001fb5d"}
	}
	rows := make([]string, m.buttonRows())
	for r := range rows {
		line := " "
		for i, b := range bar {
			bg, fg := m.pal.solid, m.pal.bright
			if b.main {
				bg, fg = m.pal.stateBlocked, m.pal.pillText
			}
			fill := lg.NewStyle().Background(bg).Foreground(fg).Bold(true)
			inner := max(0, widths[i]-2)
			switch {
			case len(rows) > 1 && r == 0:
				line += m.pal.fg(bg).Render(corners[0]+strings.Repeat("█", inner)+corners[1]) + " "
			case len(rows) > 1 && r == len(rows)-1:
				line += m.pal.fg(bg).Render(corners[2]+strings.Repeat("█", inner)+corners[3]) + " "
			case len(rows) > 1:
				line += fill.Render(center(ansi.Truncate(b.label, widths[i], "…"), widths[i])) + " "
			default:
				line += m.pill(bg, fg, true, center(ansi.Truncate(b.label, inner, "…"), inner)) + " "
			}
		}
		rows[r] = fit(line, w)
	}
	return rows
}

func center(s string, w int) string {
	return fit(strings.Repeat(" ", max(0, (w-lg.Width(s))/2))+s, w)
}

func (m *Model) tapButton(i int) tea.Cmd {
	bar := m.barButtons()
	if i < 0 || i >= len(bar) {
		return nil
	}
	m.navFrom, m.navigating = m.here(), true
	return bar[i].act()
}

func (m *Model) headHit(x, y int) hit {
	switch {
	case y == 1 && x < 1+lg.Width(m.burger()):
		return hit{zone: zoneBurger, row: -1}
	case y == 1 && m.view.kind != entryTasks && x >= m.width-5:
		return hit{zone: zoneSearch, row: -1}
	case y == 1:
		return hit{zone: zoneTitle, row: -1}
	case y == 3 && m.view.kind == entryTasks && len(m.mainHead) > 3:
		if tab := m.tabAt(x, []rune(ansi.Strip(m.mainHead[3]))); tab >= 0 {
			return hit{zone: zoneTab, row: tab}
		}
	}
	return hit{row: -1}
}

func (m *Model) tabAt(x int, line []rune) int {
	last := 0
	for i, name := range taskTabs {
		at := strings.Index(string(line), " "+name+" ")
		if at < 0 {
			continue
		}
		at = len([]rune(string(line)[:at]))
		if x >= at && x <= at+len(name)+1 {
			return i
		}
		last = max(last, at+len(name)+1)
	}
	switch {
	case x > last && slices.Contains(line, '›'):
		return min(len(taskTabs)-1, m.taskTab+1)
	case x <= 2 && slices.Contains(line, '‹'):
		return max(0, m.taskTab-1)
	}
	return -1
}

func (m *Model) tapClones(h hit) tea.Cmd {
	m.focus = PaneMain
	if _, on := m.clonesDay(); !on {
		if h.row >= 0 {
			again := h.row == m.clones.gy
			m.clones.gy = h.row
			if day := m.gridDayAt(h.col); day >= 0 {
				again = again && day == m.clones.gx
				m.clones.gx = day
			}
			if again {
				return m.do(actOpen)
			}
		}
		return nil
	}
	if h.row < 0 {
		return nil
	}
	again := h.row == m.clones.cursor
	m.clones.cursor, m.clones.turnSel = h.row, -1
	if r, ok := m.laneRow(); ok && r.kind == rowFolded && again {
		return m.do(actOpen)
	}
	return nil
}

func (m *Model) gridCols(w int) (nameW, cw int) {
	if m.phone() {
		return 7, max(4, (w-9)/clonesDays)
	}
	return 18, max(6, min(14, (w-28)/clonesDays))
}

func (m *Model) gridDayAt(col int) int {
	nameW, cw := m.gridCols(m.mainLaid())
	if d := (col - nameW - 1) / cw; col > nameW && d < clonesDays {
		return d
	}
	return -1
}

func (m *Model) keyHint(s string) string {
	if m.phone() {
		return ""
	}
	return s
}
