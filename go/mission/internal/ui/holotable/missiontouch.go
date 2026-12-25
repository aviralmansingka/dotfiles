package holotable

import (
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
)

func (m *Model) onMissions() bool { return m.view.kind == entryMissions && m.opened }

func (m *Model) openCard(c MissionCard) {
	m.msn.sel, m.msn.open, m.msn.step, m.msn.edits, m.msn.free = c.Handle, c.Handle, focusStep(c), false, nil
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
	return hit{zone: zoneMission, row: m.missionRowAt(x, y, w, h)}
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
			_, owners := m.stepList(c, lw-2)
			return at(owners, i)
		}
		return -1
	}
	if y < 0 || y >= h || !m.msn.loaded {
		return -1
	}
	if m.phone() {
		cards, owners, sel := m.phoneCards(w)
		return at(owners, y+m.scrolledTo(sel-1, len(cards), h))
	}
	lanes := m.visibleLanes()
	cw := w / len(lanes)
	if x/cw >= len(lanes) {
		return -1
	}
	_, owners := m.laneColumn(lanes[x/cw], cw)
	return at(owners, y)
}

func (m *Model) tapMission(row int) tea.Cmd {
	m.focus = PaneMain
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
