package holotable

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	segChannels = iota
	segInbox
	segThreads
	segTasks
)

var segKinds = [...]entryKind{entryChannel, entryInbox, entryThreads, entryTasks}

var segLabels = [][len(segKinds)]string{
	{"Channels", "Inbox", "Threads", "Tasks"},
	{"Chan", "Inbox", "Thr", "Tasks"},
	{"#", "@", "↳", "◉"},
}

func segOf(v view) int {
	for i, k := range segKinds {
		if i > segChannels && v.kind == k {
			return i
		}
	}
	return segChannels
}

func (m *Model) drawerW() int { return min(40, max(30, m.width*85/100)) }

func (m *Model) segUnread(i int) int64 {
	switch i {
	case segInbox:
		return int64(m.inbox)
	case segThreads:
		return int64(m.threadsUnread)
	}
	return 0
}

func (m *Model) segCell(i int, label string) string {
	cell := m.pal.fg(m.pal.muted).Render(label)
	if i == m.seg {
		cell = m.tag(m.pal.bright, m.pal.pillText, true, label)
	}
	if n := m.segUnread(i); n > 0 {
		cell += " " + m.roundPill(m.unreadText(sideRow{unread: n}))
	}
	return cell
}

func (m *Model) segRow(w int) (string, []int) {
	for _, labels := range segLabels {
		for _, sep := range []string{" · ", " "} {
			var b strings.Builder
			ends := make([]int, 0, len(labels))
			for i, label := range labels {
				if i > 0 {
					b.WriteString(m.pal.fg(m.pal.faint).Render(sep))
				}
				b.WriteString(m.segCell(i, label))
				ends = append(ends, lg.Width(b.String()))
			}
			if row := b.String(); lg.Width(row) <= w {
				return row, ends
			}
		}
	}
	return "", nil
}

func (m *Model) segAt(x int) int {
	_, ends := m.segRow(m.drawerW() - 3)
	for i, end := range ends {
		if x < 2+end {
			return i
		}
	}
	return segTasks
}

func (m *Model) segRowY() int { return m.headH() - 2 }

func (m *Model) selectSeg(i int) tea.Cmd {
	m.seg = max(segChannels, min(segTasks, i))
	if m.seg == segChannels {
		m.focus = PaneSidebar
		return nil
	}
	m.navFrom, m.navigating = m.here(), true
	return m.goView(view{kind: segKinds[m.seg]})
}

func (m *Model) segKey(act action, msg tea.KeyPressMsg) (tea.Cmd, bool) {
	if !m.drawer() || m.focus != PaneSidebar {
		return nil, false
	}
	switch act {
	case actTabPrev:
		return m.selectSeg(m.seg - 1), true
	case actTabNext:
		return m.selectSeg(m.seg + 1), true
	case actTabN:
		if msg.Code >= '1' && msg.Code <= '4' {
			return m.selectSeg(int(msg.Code - '1')), true
		}
		return nil, true
	}
	return nil, false
}

func (m *Model) drawerHead(w int, row func(string) string) []string {
	inner := w - 2
	lines := []string{
		row(" " + m.titleStyle(true).Render(workspace)),
		row(" " + m.badge(m.actor) + " " + m.pal.fg(m.pal.text).Render(ansi.Truncate(m.who(m.actor), max(1, inner-2-pillW-1), "…"))),
	}
	for len(lines) < m.segRowY()-1 {
		lines = append(lines, row(""))
	}
	segs, _ := m.segRow(inner - 1)
	return append(lines, row(" "+segs))
}

func (m *Model) drawerHit(x, y int) hit {
	switch {
	case y == 2:
		return hit{zone: zoneProfile, row: -1}
	case y == m.segRowY():
		return hit{zone: zoneSegment, row: m.segAt(x)}
	}
	return m.sideHit(x, y, m.drawerW())
}

func scrimRune(r rune) rune {
	if r >= 0x2500 && r <= 0x259f {
		return ' '
	}
	return pillEndRune(r)
}

func pillEndRune(r rune) rune {
	if strings.ContainsRune(pillCapLeft+pillCapRight+tagEndLeft+tagEndRight, r) {
		return ' '
	}
	return r
}

func (m *Model) scrim(row string, w int) string {
	return m.faded(row, w, scrimRune)
}

func (m *Model) faded(row string, w int, blank func(rune) rune) string {
	return m.pal.fg(m.pal.faint).Render(fit(strings.Map(blank, ansi.Strip(row)), w))
}
