package holotable

import (
	"math"
	"time"

	tea "charm.land/bubbletea/v2"
)

const (
	tapMaxDur      = 300 * time.Millisecond
	tapSlop        = 1
	doubleTapGap   = 300 * time.Millisecond
	longPressDur   = 500 * time.Millisecond
	swipeMinCols   = 6
	swipeMaxDur    = 800 * time.Millisecond
	swipeRatio     = 2
	edgeCols       = 1
	flingWindow    = 120 * time.Millisecond
	flingMinSpeed  = 12.0
	flingStopSpeed = 3.0
	flingDecay     = 0.9
)

type gestureKind int

const (
	gestNone gestureKind = iota
	gestTap
	gestDoubleTap
	gestLongPress
	gestSwipe
	gestDrag
	gestDragEnd
)

type gesture struct {
	kind   gestureKind
	x, y   int
	dx, dy int
	speed  float64
}

type sample struct {
	y  int
	at time.Time
}

type recognizer struct {
	clock    func() time.Time
	down     bool
	x0, y0   int
	t0       time.Time
	dx, dy   int
	strayed  bool
	vertical bool
	held     bool
	samples  []sample
	tapAt    time.Time
	tapX     int
	tapY     int
	tapped   bool
}

func newRecognizer() recognizer { return recognizer{clock: time.Now} }

func (r *recognizer) press(x, y int) {
	*r = recognizer{clock: r.clock, tapAt: r.tapAt, tapX: r.tapX, tapY: r.tapY, tapped: r.tapped,
		down: true, x0: x, y0: y, t0: r.clock()}
	r.samples = []sample{{y, r.t0}}
}

func (r *recognizer) motion(x, y int) gesture {
	if !r.down || r.held {
		return gesture{}
	}
	at := r.clock()
	r.dx, r.dy = x-r.x0, y-r.y0
	if !r.strayed && (abs(r.dx) > tapSlop || abs(r.dy) > tapSlop) {
		r.strayed = true
		r.vertical = abs(r.dx) < swipeRatio*abs(r.dy)
	}
	r.samples = append(r.samples, sample{y, at})
	for len(r.samples) > 2 && at.Sub(r.samples[1].at) >= flingWindow {
		r.samples = r.samples[1:]
	}
	if r.vertical {
		return gesture{kind: gestDrag, x: r.x0, y: r.y0, dx: r.dx, dy: r.dy}
	}
	return gesture{}
}

func (r *recognizer) release(x, y int) gesture {
	if !r.down {
		return gesture{}
	}
	end := r.motion(x, y)
	r.down = false
	at := r.clock()
	held := at.Sub(r.t0)
	g := gesture{x: r.x0, y: r.y0, dx: r.dx, dy: r.dy}
	switch {
	case r.held:
		return gesture{}
	case end.kind == gestDrag:
		g.kind, g.speed = gestDragEnd, r.speed(at)
	case r.strayed:
		if abs(r.dx) >= swipeMinCols && abs(r.dx) >= swipeRatio*abs(r.dy) && held <= swipeMaxDur {
			g.kind = gestSwipe
		}
	case held >= longPressDur:
		g.kind = gestLongPress
	case held < tapMaxDur:
		g.kind = gestTap
		if r.tapped && r.t0.Sub(r.tapAt) <= doubleTapGap && abs(r.x0-r.tapX) <= tapSlop && abs(r.y0-r.tapY) <= tapSlop {
			g.kind, r.tapped = gestDoubleTap, false
		} else {
			r.tapAt, r.tapX, r.tapY, r.tapped = at, r.x0, r.y0, true
		}
	}
	return g
}

func (r *recognizer) speed(at time.Time) float64 {
	first := r.samples[0]
	dt := at.Sub(first.at).Seconds()
	if dt <= 0 || at.Sub(r.samples[len(r.samples)-1].at) >= flingWindow {
		return 0
	}
	return float64(r.samples[len(r.samples)-1].y-first.y) / dt
}

func (r *recognizer) poll() gesture {
	if !r.down || r.held || r.strayed || r.clock().Sub(r.t0) < longPressDur {
		return gesture{}
	}
	r.held = true
	return gesture{kind: gestLongPress, x: r.x0, y: r.y0}
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

type gestureTickMsg struct{}

type pendingTap struct {
	h  hit
	at time.Time
}

type fling struct {
	pane     Pane
	pos, vel float64
}

func (m *Model) gestureTick(d time.Duration) tea.Cmd {
	if m.tick == nil {
		return nil
	}
	return m.tick(d, func(time.Time) tea.Msg { return gestureTickMsg{} })
}

func (m *Model) pointer(msg tea.MouseMsg) tea.Cmd {
	mo := msg.Mouse()
	switch msg.(type) {
	case tea.MouseClickMsg:
		if mo.Button != tea.MouseLeft {
			return nil
		}
		m.motion.fling.vel, m.dragBase = 0, nil
		m.gest.press(mo.X, mo.Y)
		return m.gestureTick(longPressDur)
	case tea.MouseMotionMsg:
		return m.gesture(m.gest.motion(mo.X, mo.Y))
	case tea.MouseReleaseMsg:
		return tea.Batch(m.gesture(m.gest.release(mo.X, mo.Y)), m.pollGestures())
	}
	return nil
}

func (m *Model) pollGestures() tea.Cmd {
	cmd := m.gesture(m.gest.poll())
	if p := m.pendingTap; p != nil && !m.gest.down && m.gest.clock().Sub(p.at) >= doubleTapGap {
		m.pendingTap = nil
		cmd = tea.Batch(cmd, m.tap(p.h))
	}
	return cmd
}

func (m *Model) gesture(g gesture) tea.Cmd {
	if g.kind == gestNone {
		return nil
	}
	m.tapped = g.kind == gestTap || g.kind == gestDoubleTap
	if m.viewer != nil {
		return m.viewerGesture(g)
	}
	if cmd, ok := m.popupGesture(g); ok {
		return cmd
	}
	switch g.kind {
	case gestTap:
		return m.tapAt(g.x, g.y)
	case gestDoubleTap:
		return m.doubleTap(g.x, g.y)
	case gestLongPress:
		return m.longPress(m.hitAt(g.x, g.y))
	case gestSwipe:
		return m.swipe(g)
	case gestDrag:
		m.drag(g)
	case gestDragEnd:
		m.drag(g)
		m.startFling(-g.speed)
	}
	return nil
}

func (m *Model) tapAt(x, y int) tea.Cmd {
	if m.actions != nil {
		return m.actionsTap(x, y)
	}
	if m.tapCompletion(x, y) {
		return nil
	}
	h := m.hitAt(x, y)
	if m.mode == ModeNormal && m.long(h) {
		m.pendingTap = &pendingTap{h: h, at: m.gest.clock()}
		return m.gestureTick(doubleTapGap)
	}
	return m.tap(h)
}

func (m *Model) rowID(h hit) (id int64, shown bool) {
	switch {
	case h.row < 0 || m.view.kind == entryTasks || h.zone == zoneMain && h.row < len(m.items) && m.items[h.row].card != "":
	case h.zone == zoneMain && h.row < len(m.items):
		id = m.items[h.row].msg.ID
		return id, m.expanded(id, m.onComms() || m.focus == PaneMain && h.row == m.mainCur)
	case h.zone == zoneThread && h.row < len(m.thread):
		id = m.thread[h.row].ID
		return id, m.expanded(id, m.focus == PaneThread && h.row == m.threadCur)
	}
	return 0, false
}

func (m *Model) long(h hit) bool {
	id, _ := m.rowID(h)
	return m.longIDs[id]
}

func (m *Model) tap(h hit) tea.Cmd {
	m.freeMain, m.freeThread = nil, nil
	if m.mode == ModeInsert {
		switch {
		case h.zone == zoneSend:
			return m.tapSend(h.row == 1)
		case h.zone == zoneMainDock && !m.replying, h.zone == zoneThreadDock && m.replying:
			return nil
		}
		m.stopWriting()
	}
	if m.mode != ModeNormal {
		return nil
	}
	return m.click(h)
}

func (m *Model) doubleTap(x, y int) tea.Cmd {
	m.pendingTap = nil
	h := m.hitAt(x, y)
	if m.actions != nil || m.mode != ModeNormal || !m.long(h) {
		return m.tapAt(x, y)
	}
	id, shown := m.rowID(h)
	cmd := m.selectHit(h)
	m.pin(id, shown)
	return cmd
}

func (m *Model) selectHit(h hit) tea.Cmd {
	switch h.zone {
	case zoneMain:
		m.focus = PaneMain
		return m.moveBy(h.row - m.mainCur)
	case zoneThread:
		m.focus = PaneThread
		if m.view.kind == entryTasks {
			return nil
		}
		return m.moveBy(h.row - m.threadCur)
	case zoneMission:
		m.focus = PaneMain
		if _, opened := m.openMission(); opened {
			m.msn.step = h.row
		} else {
			m.msn.sel = m.boardOrder()[h.row].Handle
		}
	}
	return nil
}

func (m *Model) longPress(h hit) tea.Cmd {
	if h.zone == zoneSend && m.actions == nil && (m.mode == ModeNormal || m.mode == ModeInsert) {
		return m.openLater(h.row == 1)
	}
	if m.mode != ModeNormal || m.actions != nil || h.zone != zoneMain && h.zone != zoneThread && h.zone != zoneMission || m.msn.pick != nil {
		return nil
	}
	m.pendingTap = nil
	var cmd tea.Cmd
	if h.row >= 0 {
		cmd = m.selectHit(h)
	}
	if h.zone == zoneThread && m.commsMission() != "" {
		title, items := m.messageMenu()
		return tea.Batch(cmd, m.choose(title, items...))
	}
	m.openMenu()
	return cmd
}

func (m *Model) swipe(g gesture) tea.Cmd {
	if m.actions != nil || m.mode != ModeNormal {
		return nil
	}
	right := g.dx > 0
	from := m.hitAt(g.x, g.y).zone
	switch {
	case m.drawer() && m.focus == PaneSidebar:
		if !right {
			m.focus = PaneMain
		}
	case right && m.threadOpen && (from == zoneThread || from == zonePin || from == zoneBack || from == zoneThreadDock):
		m.navFrom, m.navigating = m.here(), true
		return m.toggleThread()
	case right && m.drawer() && g.x <= edgeCols:
		m.focus = PaneSidebar
	case right && from == zoneMission && m.msn.pick == nil && m.msn.note == nil:
		m.closeCard()
	case right && from == zoneMain && m.view.kind == entryTickets:
		m.closeTicket()
	case right && from == zoneMain && m.view.kind == entryNotes:
		return m.back()
	case right && from == zoneMain && m.screen() == screenClonesDay && m.clones.window != 0:
		return m.back()
	}
	return nil
}

func (m *Model) dragPane(x, y int) (Pane, bool) {
	switch m.hitAt(x, y).zone {
	case zoneMain:
		return PaneMain, m.view.kind != entryTasks
	case zoneThread, zonePin:
		return PaneThread, m.view.kind != entryTasks
	}
	return 0, false
}

func (m *Model) drag(g gesture) {
	if m.onMissions() {
		m.dragMissions(g)
		return
	}
	p, ok := m.dragPane(g.x, g.y)
	if !ok {
		return
	}
	vp, free := m.scroller(p)
	if m.dragBase == nil {
		base := vp.YOffset()
		m.dragBase = &base
	}
	off := *m.dragBase - g.dy
	*free = &off
	if g.kind == gestDragEnd {
		m.dragBase = nil
	}
}

func (m *Model) startFling(speed float64) {
	p, ok := m.dragPane(m.gest.x0, m.gest.y0)
	if !ok || m.motion.off || math.Abs(speed) < flingMinSpeed {
		return
	}
	vp, free := m.scroller(p)
	if *free == nil {
		return
	}
	m.motion.fling = fling{pane: p, pos: float64(vp.YOffset()), vel: speed}
}

func (m *Model) stepFling() {
	f := &m.motion.fling
	if f.vel == 0 {
		return
	}
	vp, free := m.scroller(f.pane)
	f.pos += f.vel / frameRate
	f.vel *= flingDecay
	off := int(math.Round(f.pos))
	*free = &off
	vp.SetYOffset(off)
	if math.Abs(f.vel) < flingStopSpeed || vp.YOffset() != off {
		f.vel = 0
	}
}
