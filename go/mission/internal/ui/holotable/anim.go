package holotable

import (
	"math"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/harmonica"
)

// MotionEnv turns the animations off when set to "off", as does
// "animations": false in the actor's state.
const MotionEnv = "MISSION_HOLOTABLE_MOTION"

const frameRate = 60

// springy is critically damped: a transition settles in about a third of a
// second, with no overshoot past the drawn edge.
var springy = harmonica.NewSpring(harmonica.FPS(frameRate), 30, 1)

var snappy = harmonica.NewSpring(harmonica.FPS(frameRate), 45, 1)

// spring eases pos toward to, 0 closed to 1 open.
type spring struct {
	pos, vel, to float64
	k            *harmonica.Spring
}

func (s *spring) step() {
	k := &springy
	if s.k != nil {
		k = s.k
	}
	s.pos, s.vel = k.Update(s.pos, s.vel, s.to)
	if math.Abs(s.pos-s.to) < 1e-3 && math.Abs(s.vel) < 1e-2 {
		s.pos, s.vel = s.to, 0
	}
}

func (s *spring) moving() bool { return s.pos != s.to || s.vel != 0 }

// aim sets the spring's target; with motion off it lands there at once.
func (s *spring) aim(open bool, off bool) {
	s.to = 0
	if open {
		s.to = 1
	}
	if off {
		s.pos, s.vel = s.to, 0
	}
}

// foldKey is a long message in a pane: the root shows in the main pane and
// atop its thread, each with its own selection.
type foldKey struct {
	id     int64
	thread bool
}

// motion is the drawer, the thread pane, and the long messages' unfolding.
// One frame tick runs while any of them moves.
type motion struct {
	off            bool
	drawer, thread spring
	max            spring
	folds          map[foldKey]*spring
	fling          fling
	ticking        bool
}

type frameMsg struct{}

func newMotion() motion {
	return motion{off: os.Getenv(MotionEnv) == "off", folds: map[foldKey]*spring{}, max: spring{k: &snappy}}
}

// fold is how far k's message is unfolded, aiming it at open. A message
// first drawn starts where it is aimed.
func (mo *motion) fold(k foldKey, open bool) float64 {
	s, ok := mo.folds[k]
	if !ok {
		s = &spring{}
		mo.folds[k] = s
		s.aim(open, true)
	}
	s.aim(open, mo.off)
	return s.pos
}

func (mo *motion) springs(each func(*spring)) {
	each(&mo.drawer)
	each(&mo.thread)
	each(&mo.max)
	for _, s := range mo.folds {
		each(s)
	}
}

func (mo *motion) moving() bool {
	moving := mo.fling.vel != 0
	mo.springs(func(s *spring) { moving = moving || s.moving() })
	return moving
}

func (mo *motion) step() {
	mo.ticking = false
	mo.springs((*spring).step)
}

// still lands every spring on its target.
func (mo *motion) still() {
	mo.off = true
	mo.springs(func(s *spring) { s.pos, s.vel = s.to, 0 })
}

// aim points the drawer and the thread pane at what the focus and the open
// thread ask for.
func (m *Model) aim() {
	if m.drawer() && m.focus == PaneSidebar && m.motion.drawer.to == 0 {
		m.seg = segOf(m.view)
	}
	m.motion.drawer.aim(m.drawer() && m.focus == PaneSidebar, m.motion.off)
	m.motion.thread.aim(m.threadOpen, m.motion.off)
	m.motion.max.aim(m.threadMax, m.motion.off)
}

// frame is the next animation tick, while something moves and none is
// pending.
func (m *Model) frame() tea.Cmd {
	if m.motion.ticking || !m.motion.moving() || m.tick == nil {
		return nil
	}
	m.motion.ticking = true
	return m.tick(time.Second/frameRate, func(time.Time) tea.Msg { return frameMsg{} })
}

// eased is n scaled by f, rounded to a whole column or row.
func eased(f float64, n int) int { return int(math.Round(f * float64(n))) }
