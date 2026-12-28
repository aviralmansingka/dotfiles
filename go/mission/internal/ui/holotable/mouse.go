package holotable

import (
	"fmt"
	"slices"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
)

// sidePaneW is the sidebar's width: its column, or on a narrow terminal the
// drawer's full width, leaving a strip of the main pane to tap to close it.
func (m *Model) sidePaneW() int {
	if m.drawer() {
		return m.drawerW()
	}
	return m.sideW()
}

// drawerShown is how many columns of the drawer are drawn.
func (m *Model) drawerShown() int {
	if !m.drawer() {
		return 0
	}
	return eased(m.motion.drawer.pos, m.sidePaneW())
}

// toggleDrawer moves focus into the channels, or back out of them; on a
// narrow terminal the drawer follows the focus.
func (m *Model) toggleDrawer() {
	if m.focus == PaneSidebar {
		m.focus = PaneMain
	} else {
		m.focus = PaneSidebar
	}
}

// burger is the narrow header's ≡ button, with the unread total as a pill;
// nothing on a wide terminal, whose sidebar shows the counts.
func (m *Model) burger() string {
	if !m.drawer() {
		return ""
	}
	b := " " + m.pal.fg(m.pal.title).Bold(true).Render("≡")
	var n int64
	for _, r := range m.side {
		n += r.unread
	}
	if n > 99 {
		b += " " + m.roundPill("99+")
	} else if n > 0 {
		b += " " + m.roundPill(fmt.Sprint(n))
	}
	return b
}

// zone is what a mouse cell lands on.
type zone int

const (
	zoneNone   zone = iota
	zoneBurger      // the narrow header's ≡
	zoneBack        // the sheet's ‹ header row
	zoneStrip       // the dimmed channel beside the open sheet
	zoneScrim       // narrow: the main pane beside the open drawer
	zoneSide
	zoneMain
	zoneThread
	zoneMainDock   // the main pane's composer
	zoneThreadDock // the thread pane's Reply composer
	zoneProfile    // the drawer's acting profile row
	zoneSegment    // the drawer's Channels · Inbox · Threads · Tasks row
	zoneBar
	zoneSend
	zoneSearch
	zoneMission
	zoneMissionBack
	zoneMissionFind
	zoneMissionRepos
	zoneMissionDone
	zoneMissionBar
	zoneMissionAnswer
	zonePin
)

// hit is a mouse cell's zone and the row under it: an index into side,
// items or taskRows, or thread; -1 for none. In a message list, line and
// col are the content line and the column in the pane.
type hit struct {
	zone      zone
	row       int
	line, col int
	pinned    bool
}

// hitAt finds what cell (x, y) of the frame shows, from the same geometry
// Render and sync lay out: columns, headH, the panes' row counts, and the
// viewports' offsets and each item's first line.
func (m *Model) hitAt(x, y int) hit {
	none := hit{row: -1}
	if !m.watching() || x < 0 || y < 0 || x >= m.width || y >= m.height {
		return none
	}
	sideW, _, threadW := m.columns()
	headH := m.headH()
	if dw := m.drawerShown(); dw > 0 {
		if (x >= dw || m.focus != PaneSidebar) && y == 1 && x < dw+1+lg.Width(m.burger()) {
			return hit{zone: zoneBurger, row: -1}
		}
		if x >= dw {
			return hit{zone: zoneScrim, row: -1}
		}
		return m.drawerHit(x+m.sidePaneW()-dw, y)
	}
	if m.onMissions() && x >= sideW {
		return m.missionHit(x-sideW, y, m.width-sideW, m.height)
	}
	if x0 := m.mainDrawn(); m.sheet() && threadW > 0 && (x >= x0 || m.threadOpen) {
		return m.sheetHit(x-x0, y)
	}
	switch {
	case x < sideW:
		return m.sideHit(x, y, sideW)
	case y < headH:
		if !m.drawer() || y != 1 {
			return none
		}
		if x-sideW < 1+lg.Width(m.burger()) {
			return hit{zone: zoneBurger, row: -1}
		}
		if m.view.kind != entryTasks && x >= m.width-5 {
			return hit{zone: zoneSearch, row: -1}
		}
		return none
	case x < sideW+m.mainDrawn():
		top := headH
		if m.view.kind == entryTasks && m.taskHeadShown() {
			top++
		}
		rows := m.mainRows()
		switch {
		case y < top:
			return none
		case y < top+rows:
			line := m.mainVP.YOffset() + y - top
			return hit{zone: zoneMain, row: rowAt(m.mainStarts, line, len(m.mainContent)), line: line, col: x - sideW}
		case m.view.kind != entryTasks && (m.mode == ModeNormal || m.mode == ModeInsert):
			w, pad := m.dockCols()
			return m.dockHit(y-top-rows, x-sideW-pad, w, false)
		}
		return none
	case threadW > 0 && x >= sideW+m.mainDrawn()+m.threadEdge():
		if m.view.kind == entryTasks {
			return hit{zone: zoneThread, row: -1} // the card scrolls; it has no rows
		}
		top, rows := headH+1+len(m.threadPin), m.listRows()
		switch {
		case y > headH && y < top:
			return hit{zone: zonePin, row: -1, line: y - headH - 1}
		case y < top:
			return hit{zone: zoneThread, row: -1}
		case y < top+rows:
			line := m.threadVP.YOffset() + y - top
			return hit{zone: zoneThread, row: rowAt(m.threadStarts, line, len(m.threadText)), line: line, col: x - sideW - m.mainDrawn() - m.threadEdge()}
		}
		return m.dockHit(y-top-rows, x-sideW-m.mainDrawn()-m.threadEdge(), threadW-m.threadEdge(), true)
	}
	return none
}

func (m *Model) sheetHit(x, y int) hit {
	switch {
	case x < 0:
		return hit{zone: zoneStrip, row: -1}
	case y == 0:
		return hit{zone: zoneBack, row: -1}
	case m.view.kind == entryTasks || x < m.threadEdge():
		return hit{zone: zoneThread, row: -1}
	}
	top := 1 + len(m.threadPin)
	switch {
	case y < top && m.commsMission() != "":
		return hit{zone: zonePin, row: -1, line: y - 1}
	case y < top && len(m.thread) > 0:
		return hit{zone: zoneThread, row: 0, line: y - 1, col: x - m.threadEdge(), pinned: true}
	case y < top:
		return hit{zone: zoneThread, row: -1}
	case y < top+m.listRows():
		line := m.threadVP.YOffset() + y - top
		return hit{zone: zoneThread, row: rowAt(m.threadStarts, line, len(m.threadText)), line: line, col: x - m.threadEdge()}
	}
	_, _, threadW := m.columns()
	return m.dockHit(y-top-m.listRows(), x-m.threadEdge(), threadW-m.threadEdge(), true)
}

func (m *Model) dockHit(d, x, w int, thread bool) hit {
	typing := len(m.typingRow(thread, w))
	barShown := m.barShown(thread)
	if barShown {
		tall := m.touchRows() == 2
		barRow := typing
		if tall {
			barRow++
		}
		if d == barRow || tall && d == 0 {
			return hit{zone: zoneBar, row: m.barSlotAt(x, w)}
		}
		if d < barRow {
			return hit{row: -1}
		}
		d -= barRow + 1
	}
	ta, name, dz, side := &m.composer, m.mainKey, zoneMainDock, 0
	if thread {
		ta, name, dz, side = &m.reply, m.threadKey, zoneThreadDock, 1
	}
	if m.sendMark(name, "") != "" {
		pre := len(m.scheduledRows(thread, w))
		if !barShown {
			pre += typing
		}
		if e := m.editing; e != nil && e.thread == thread {
			pre++
		}
		if dr := m.drafts[name]; dr != nil {
			if dr.replyTo != 0 {
				pre++
			}
			if len(dr.labels) > 0 {
				pre++
			}
			if len(dr.files) > 0 {
				pre++
			}
		}
		if d >= pre && d < pre+ta.Height()+2 && x >= w-sendHitCols {
			return hit{zone: zoneSend, row: side}
		}
	}
	return hit{zone: dz, row: -1}
}

// sideHit is the sidebar row at (x, y) of a sidebar w columns wide.
func (m *Model) sideHit(x, y, w int) hit {
	i := m.sideVP.YOffset() + y - m.headH()
	if !m.drawer() && (x < 1 || x >= w-1) || y < m.headH() || y >= m.headH()+m.sideRows() || i >= len(m.side) || !m.side[i].selectable() {
		return hit{zone: zoneSide, row: -1}
	}
	return hit{zone: zoneSide, row: i}
}

// rowAt is the row whose lines hold content line: the last row starting at
// or above it. Lines above the first row or past the content hold none.
func rowAt(starts []int, line, n int) int {
	if line >= n {
		return -1
	}
	i, found := slices.BinarySearch(starts, line)
	if !found {
		i--
	}
	return i
}

// mouse applies a gesture, a wheel turn, or a hover. A press closes the
// help overlay.
func (m *Model) mouse(msg tea.MouseMsg) tea.Cmd {
	mo := msg.Mouse()
	if _, ok := msg.(tea.MouseClickMsg); ok && m.help {
		m.help = false
		return nil
	}
	finding := m.mode == ModeJump && m.jump.missions
	if m.mode != ModeNormal && m.mode != ModeInsert && !finding || m.projForm != nil || m.projImport != nil {
		return nil
	}
	switch msg.(type) {
	case tea.MouseClickMsg, tea.MouseReleaseMsg:
		return m.pointer(msg)
	case tea.MouseWheelMsg:
		if m.mode != ModeNormal || m.actions != nil {
			return nil
		}
		h := m.hitAt(mo.X, mo.Y)
		delta := 1
		switch mo.Button {
		case tea.MouseWheelUp:
			delta = -1
		case tea.MouseWheelDown:
		default:
			return nil
		}
		switch h.zone {
		case zoneMission:
			return m.wheelMissions(delta)
		case zoneSide:
			m.focus = PaneSidebar
		case zoneMain, zoneMainDock:
			m.focus = PaneMain
		case zoneThread, zoneThreadDock, zoneBack, zonePin:
			m.focus = PaneThread
		default:
			return nil
		}
		return m.moveBy(delta)
	case tea.MouseMotionMsg:
		if m.gest.down {
			return m.pointer(msg)
		}
		if h := m.hitAt(mo.X, mo.Y); m.mode == ModeNormal && m.actions == nil && m.hovers(h) {
			return m.moveBy(h.row - m.cur())
		}
	}
	return nil
}

// hovers reports whether h is a message other than the selected one in the
// focused list, so hovering it moves the selection there.
func (m *Model) hovers(h hit) bool {
	return h.row >= 0 && h.row != m.cur() &&
		(h.zone == zoneMain && m.focus == PaneMain || h.zone == zoneThread && m.focus == PaneThread)
}

// cur is the focused list's selected row.
func (m *Model) cur() int {
	if m.focus == PaneThread {
		return m.threadCur
	}
	return m.mainCur
}

// click focuses the pane under the pointer and selects its row. A click
// on the selected message opens its thread, on a channel opens it, as
// enter does.
func (m *Model) click(h hit) tea.Cmd {
	switch h.zone {
	case zoneBurger:
		m.toggleDrawer()
	case zoneSearch:
		m.focus = PaneMain
		if m.view.kind == entryTickets {
			return m.filterTickets()
		}
		return m.startSearch("")
	case zoneScrim:
		m.focus = PaneMain
	case zoneProfile:
		m.focus = PaneMain
		return m.startActAs()
	case zoneSegment:
		return m.selectSeg(h.row)
	case zoneBack, zoneStrip:
		if !m.threadOpen {
			return nil
		}
		m.navFrom, m.navigating = m.here(), true
		return m.toggleThread()
	case zoneSide:
		if h.row < 0 {
			return nil
		}
		m.navFrom, m.navigating = m.here(), true
		m.focus = PaneSidebar
		return tea.Batch(m.moveSide(h.row), m.open())
	case zonePin:
		m.focus = PaneThread
		if s, ok := m.comms.pinSpots[h.line]; ok {
			return m.tapSpot(s)
		}
	case zoneMain:
		if h.row >= 0 && h.row < len(m.items) {
			if m.items[h.row].card != "" {
				return m.tapCard(h)
			}
			w := m.mainLaid()
			g, textW := gutter(w), max(1, w-gutter(w)-1)
			if m.onComms() {
				textW, g = commsCols(w)
			}
			if cmd := m.clickReaction(m.mainContent, m.items[h.row].msg, h.line, h.col); cmd != nil {
				m.focus = PaneMain
				return tea.Batch(m.moveBy(h.row-m.mainCur), cmd)
			}
			if cmd := m.fileHit(m.mainContent, m.mainStarts[h.row], h.line, h.col, m.items[h.row].msg, g, textW); cmd != nil {
				m.focus = PaneMain
				return tea.Batch(m.moveBy(h.row-m.mainCur), cmd)
			}
		}
		if h.row >= 0 && (h.row == m.mainCur || m.phone() && m.view.kind != entryTasks && (!m.onComms() || h.row < len(m.items) && m.items[h.row].replies > 0)) {
			m.navFrom, m.navigating = m.here(), true
			m.focus = PaneMain
			return tea.Batch(m.moveBy(h.row-m.mainCur), m.open())
		}
		m.focus = PaneMain
		if h.row >= 0 {
			return m.moveBy(h.row - m.mainCur)
		}
	case zoneThread:
		m.focus = PaneThread
		if h.row >= 0 && h.row < len(m.thread) {
			_, _, w := m.columns()
			w = max(0, w-m.threadEdge())
			lines, start := m.threadText, m.threadStarts[h.row]
			if h.pinned {
				lines, start = m.threadPin, 0
			}
			if cmd := m.clickReaction(lines, m.thread[h.row], h.line, h.col); cmd != nil {
				return tea.Batch(m.moveBy(h.row-m.threadCur), cmd)
			}
			if cmd := m.fileHit(lines, start, h.line, h.col, m.thread[h.row], gutter(w), max(1, w-gutter(w)-1)); cmd != nil {
				return tea.Batch(m.moveBy(h.row-m.threadCur), cmd)
			}
		}
		if h.row >= 0 {
			return m.moveBy(h.row - m.threadCur)
		}
	case zoneMainDock:
		m.focus = PaneMain
		return m.insert()
	case zoneThreadDock:
		m.focus = PaneThread
		return m.insert()
	case zoneBar:
		return m.barTap(h.row)
	case zoneSend:
		return m.tapSend(h.row == 1)
	case zoneMission:
		return m.tapMission(h.row)
	case zoneMissionFind, zoneMissionRepos, zoneMissionDone:
		m.focus = PaneMain
		if m.msn.pick != nil || m.msn.note != nil {
			return nil
		}
		if h.zone == zoneMissionFind {
			return m.startMissionJump()
		}
		if h.zone == zoneMissionDone {
			m.toggleDone()
		} else {
			m.toggleRepos()
		}
	case zoneMissionAnswer:
		return m.tapMissionAnswer(h.row, h.col)
	case zoneMissionBar:
		return m.tapMissionBar(h.row)
	case zoneMissionBack:
		m.focus = PaneMain
		m.closeCard()
	}
	return nil
}
