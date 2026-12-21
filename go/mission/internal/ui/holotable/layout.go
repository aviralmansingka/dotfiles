package holotable

import "math"

type tier int

const (
	tierPhone tier = iota
	tierNarrow
	tierWide
)

type breakpoint struct {
	minW    int
	drawer  bool
	listMin int
	cardMin int
}

const landscapeRows = 20

var breakpoints = [...]breakpoint{
	tierPhone:  {minW: 0, drawer: true, listMin: math.MaxInt, cardMin: math.MaxInt},
	tierNarrow: {minW: 60, drawer: true, listMin: 40, cardMin: 100},
	tierWide:   {minW: 100, listMin: 28, cardMin: 100},
}

const (
	sideMinW, sideMaxW     = 18, 30
	threadMinW, threadMaxW = 22, 48
	cardMinW, cardMaxW     = 40, 52
)

func (m *Model) tier() tier {
	t := tierPhone
	for i, b := range breakpoints {
		if m.width >= b.minW {
			t = tier(i)
		}
	}
	if t == tierWide && m.height <= landscapeRows {
		t = tierNarrow
	}
	return t
}

func (m *Model) bp() breakpoint { return breakpoints[m.tier()] }

func (m *Model) drawer() bool { return m.bp().drawer }

func (m *Model) card() bool { return m.opened && m.view.kind == entryTasks }

func (m *Model) sideW() int {
	if m.drawer() {
		return 0
	}
	return max(sideMinW, min(sideMaxW, m.width/4))
}

func (m *Model) besideW() int {
	if m.card() {
		return max(cardMinW, min(cardMaxW, m.width*3/10))
	}
	return max(threadMinW, min(threadMaxW, m.width*3/10))
}

func (m *Model) sheet() bool {
	b := m.bp()
	if !b.drawer {
		return false
	}
	area := m.width - m.sideW()
	if m.card() {
		return area < b.cardMin
	}
	return area-m.besideW() < b.listMin
}

func (m *Model) columns() (side, main, thread int) { return m.split(m.motion.thread.pos) }

func (m *Model) mainDrawn() int {
	_, mainW, threadW := m.columns()
	if m.sheet() && mainW > 0 && threadW > 0 {
		return mainW - eased(m.motion.thread.pos, threadW)
	}
	return mainW
}

func (m *Model) settled() (side, main, thread int) {
	if m.threadOpen {
		return m.split(1)
	}
	return m.split(0)
}

func (m *Model) split(open float64) (side, main, thread int) {
	w := m.width
	if m.sheet() {
		if open == 0 {
			return 0, w, 0
		}
		return 0, w, w - m.stripW()
	}
	if m.threadMax && open > 0 {
		thread = eased(open, w)
		return 0, w - thread, thread
	}
	b := m.bp()
	side = m.sideW()
	switch {
	case open == 0:
	case m.card() && w-side < b.cardMin:
		thread = w - side
	default:
		thread = m.besideW()
		if w-side-thread < b.listMin {
			thread = max(0, w-side-b.listMin)
		}
	}
	thread = eased(open, thread)
	return side, w - side - thread, thread
}

func (m *Model) threadEdge() int {
	if _, mainW, _ := m.columns(); mainW == 0 {
		return 0
	}
	return 1
}

func (m *Model) stripW() int { return max(3, m.width/10) }

func (m *Model) covered() bool {
	_, mainW, _ := m.settled()
	return m.threadOpen && (mainW == 0 || m.sheet())
}
