package holotable

import (
	"slices"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
)

func (m *Model) onMissions() bool { return m.view.kind == entryMissions && m.opened }

func (m *Model) openCard(c MissionCard) {
	m.msn.sel, m.msn.open, m.msn.step, m.msn.edits, m.msn.free = c.Handle, c.Handle, focusStep(c), false, nil
	m.msn.showPast, m.msn.showNext = false, false
	m.keepMissionSel()
}

func (m *Model) closeCard() { m.msn.open, m.msn.free = "", nil }

func (m *Model) toggleRepos() {
	if m.msn.repo == "" {
		return
	}
	m.msn.all, m.msn.free = !m.msn.all, nil
	m.keepMissionSel()
	m.rebuildSide()
}

func (m *Model) toggleDone() {
	m.msn.showDone, m.msn.free = !m.msn.showDone, nil
	m.keepMissionSel()
}

func (m *Model) scrolledTo(auto, n, room int) int {
	if m.msn.free != nil {
		auto = *m.msn.free
	}
	return max(0, min(auto, n-room))
}

func (m *Model) tapMissionJump(x, y int) tea.Cmd {
	if len(m.jump.shown) == 0 || !m.watching() {
		return nil
	}
	side, _, _ := m.columns()
	first, n, inner := listBoxLayout(m.jumpRows(), m.width-side, m.height-1, m.jump.sel)
	row := y - (m.height - 2 - n)
	if x < side+2 || x >= side+2+inner || row < 0 || row >= n {
		return nil
	}
	return m.pickJump(m.jump.shown[first+row])
}

func (m *Model) missionHit(x, y, w, h int) hit {
	if bar := m.missionBar(); bar != nil {
		if y >= h-missionBarH {
			return hit{zone: zoneMissionBar, row: missionBarAt(bar, x, w)}
		}
		h -= missionBarH - 1
	}
	if y == 1 && x >= w-5 {
		return hit{zone: zoneMissionFind, row: -1}
	}
	if y == 1 && m.drawer() {
		if m.msn.open != "" {
			return hit{zone: zoneMissionBack, row: -1}
		}
		if x < 1+lg.Width(m.burger()) {
			return hit{zone: zoneBurger, row: -1}
		}
	}
	if m.msn.open == "" {
		if y == 1 {
			return hit{zone: zoneMissionRepos, row: -1}
		}
		top := len(m.missionHeader(w))
		if y == top-2 {
			return hit{zone: zoneMissionDone, row: -1}
		}
		y, h = y-top, h-top-1
	}
	if row, button := m.answerRowAt(x, y, w, h); row >= 0 {
		return hit{zone: zoneMissionAnswer, row: row, col: button}
	}
	return hit{zone: zoneMission, row: m.missionRowAt(x, y, w, h)}
}

func (m *Model) boardOwners(x, w, h int) (owners []int, at int) {
	if m.phone() {
		cards, owners, sel := m.phoneCards(w)
		return owners, m.scrolledTo(sel-1, len(cards), h)
	}
	lanes := m.visibleLanes()
	cw := w / len(lanes)
	if x/cw >= len(lanes) {
		return nil, 0
	}
	_, owners = m.laneColumn(lanes[x/cw], cw)
	return owners, 0
}

func (m *Model) answerRowAt(x, y, w, h int) (row, button int) {
	if m.msn.open != "" || !m.msn.loaded || y < 0 || y >= h {
		return -1, 0
	}
	owners, at := m.boardOwners(x, w, h)
	i := y + at
	if i >= len(owners) || owners[i] < 0 {
		return -1, 0
	}
	end := i
	for end < len(owners) && owners[end] == owners[i] {
		end++
	}
	c := m.boardOrder()[owners[i]]
	g, waits := pendingGate(c)
	if left := end - 1 - i; !waits || left < 1 || left > missionBarH {
		return -1, 0
	}
	cw := w
	if !m.phone() {
		lane := w / len(m.visibleLanes())
		x, cw = x%lane, lane-1
	}
	return owners[i], missionBarAt(m.gateButtons(c, g), x-1, cw-2)
}

func (m *Model) missionRowAt(x, y, w, h int) int {
	at := func(owners []int, i int) int {
		if i < 0 || i >= len(owners) {
			return -1
		}
		return owners[i]
	}
	if c, ok := m.openMission(); ok {
		if m.msn.edits || y >= h-2 {
			return -1
		}
		in, head := w-4, len(m.missionHead(c, w-4))
		i := y - 1 - head
		if i < 0 {
			return -1
		}
		if m.phone() {
			body, owners := m.phoneMission(c, in)
			return at(owners, i+m.scrolledTo(0, len(body), missionRoom(h, head)))
		}
		if lw := stepCols(in); x < lw+2 {
			_, owners := m.stepList(c, lw-2, m.msn.step)
			return at(owners, i)
		}
		return -1
	}
	if y < 0 || y >= h || !m.msn.loaded {
		return -1
	}
	if !m.phone() {
		if low := m.lanesBottom(w); y >= low && h-low >= peekLeast {
			return slices.IndexFunc(m.boardOrder(), func(c MissionCard) bool { return c.Handle == m.msn.sel })
		}
	}
	owners, from := m.boardOwners(x, w, h)
	return at(owners, y+from)
}

func (m *Model) tapMission(row int) tea.Cmd {
	m.focus = PaneMain
	if row == modelRow && m.msn.pick == nil && m.msn.note == nil {
		m.startPick()
		return nil
	}
	if row == pastRow || row == nextRow {
		m.toggleSteps(row)
		return nil
	}
	if row < 0 || m.msn.pick != nil || m.msn.note != nil {
		return nil
	}
	if _, ok := m.openMission(); ok {
		m.msn.step = row
		return nil
	}
	c := m.boardOrder()[row]
	if m.phone() || c.Handle == m.msn.sel {
		m.openCard(c)
	} else {
		m.msn.sel = c.Handle
	}
	return nil
}

func (m *Model) dragMissions(g gesture) {
	w, h := m.width, m.height
	if m.missionBar() != nil {
		h -= missionBarH - 1
	}
	if m.dragBase == nil {
		if m.hitAt(g.x, g.y).zone != zoneMission || !m.phone() || m.msn.edits {
			return
		}
		base := m.missionOffset(w, h)
		m.dragBase = &base
	}
	off := *m.dragBase - g.dy
	m.msn.free = &off
	off = m.missionOffset(w, h)
	if g.kind == gestDragEnd {
		m.dragBase = nil
	}
}

func (m *Model) missionOffset(w, h int) int {
	if c, ok := m.openMission(); ok {
		body, _ := m.phoneMission(c, w-4)
		return m.scrolledTo(0, len(body), missionRoom(h, len(m.missionHead(c, w-4))))
	}
	cards, _, sel := m.phoneCards(w)
	return m.scrolledTo(sel-1, len(cards), h-len(m.missionHeader(w))-1)
}

func (m *Model) wheelMissions(delta int) tea.Cmd {
	m.focus, m.msn.free = PaneMain, nil
	if m.msn.pick != nil || m.msn.note != nil || m.msn.edits {
		return nil
	}
	if c, ok := m.openMission(); ok {
		m.msn.step = max(0, min(len(c.Steps)-1, m.msn.step+delta))
	} else {
		m.moveCard(0, delta)
	}
	return nil
}
