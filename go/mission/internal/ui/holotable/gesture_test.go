package holotable

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"mission.local/prototype/internal/ports/bus"
)

var clocks sync.Map

func clockOf(m *Model) *time.Time {
	if c, ok := clocks.Load(m); ok {
		return c.(*time.Time)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := &at
	clocks.Store(m, c)
	m.gest.clock = func() time.Time { return *c }
	return c
}

func advance(m *Model, d time.Duration) {
	c := clockOf(m)
	*c = c.Add(d)
}

func touchDown(m *Model, x, y int) {
	clockOf(m)
	mouse(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func touchMove(m *Model, x, y int) {
	mouse(m, tea.MouseMotionMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func touchUp(m *Model, x, y int) {
	mouse(m, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func sgrDown(x, y int) string { return fmt.Sprintf("\x1b[<0;%d;%dM", x+1, y+1) }
func sgrMove(x, y int) string { return fmt.Sprintf("\x1b[<32;%d;%dM", x+1, y+1) }
func sgrUp(x, y int) string   { return fmt.Sprintf("\x1b[<0;%d;%dm", x+1, y+1) }

func feed(t *testing.T, m *Model, raw string) {
	t.Helper()
	var d uv.EventDecoder
	b := []byte(raw)
	for len(b) > 0 {
		n, ev := d.Decode(b)
		if n == 0 {
			t.Fatalf("undecodable input %q", b)
		}
		b = b[n:]
		switch e := ev.(type) {
		case uv.MouseClickEvent:
			mouse(m, tea.MouseClickMsg(e))
		case uv.MouseMotionEvent:
			mouse(m, tea.MouseMotionMsg(e))
		case uv.MouseReleaseEvent:
			mouse(m, tea.MouseReleaseMsg(e))
		default:
			t.Fatalf("decoded %T from %q, want a mouse event", ev, raw)
		}
	}
}

type touchStep struct {
	after time.Duration
	raw   string
}

func touch(t *testing.T, m *Model, steps ...touchStep) {
	t.Helper()
	clockOf(m)
	for _, s := range steps {
		advance(m, s.after)
		if s.raw == "" {
			mouse(m, gestureTickMsg{})
			continue
		}
		feed(t, m, s.raw)
	}
}

func tick(after time.Duration) touchStep { return touchStep{after: after} }

func tapSteps(x, y int) []touchStep {
	return []touchStep{{time.Second, sgrDown(x, y)}, {60 * time.Millisecond, sgrUp(x, y)}, tick(time.Second)}
}

func swipeSteps(x0, x1, y int, total time.Duration) []touchStep {
	steps := []touchStep{{time.Second, sgrDown(x0, y)}}
	n := abs(x1 - x0)
	dir := 1
	if x1 < x0 {
		dir = -1
	}
	for i := 1; i <= n; i++ {
		steps = append(steps, touchStep{total / time.Duration(n+1), sgrMove(x0+dir*i, y)})
	}
	return append(steps, touchStep{total / time.Duration(n+1), sgrUp(x1, y)})
}

func longPressSteps(x, y int) []touchStep {
	return []touchStep{{time.Second, sgrDown(x, y)}, tick(longPressDur), {100 * time.Millisecond, sgrUp(x, y)}}
}

type ev struct {
	ms   int
	kind byte
	x, y int
}

func TestRecognizer(t *testing.T) {
	cases := []struct {
		name string
		evs  []ev
		want []gestureKind
	}{
		{"tap", []ev{{0, 'd', 5, 5}, {120, 'u', 5, 5}}, []gestureKind{gestTap}},
		{"tap with a cell of jitter", []ev{{0, 'd', 5, 5}, {40, 'm', 6, 5}, {80, 'm', 5, 6}, {150, 'u', 6, 6}}, []gestureKind{gestTap}},
		{"jitter past the slop is nothing", []ev{{0, 'd', 5, 5}, {40, 'm', 7, 5}, {150, 'u', 7, 5}}, nil},
		{"too slow for a tap, too quick to hold", []ev{{0, 'd', 5, 5}, {400, 'u', 5, 5}}, nil},
		{"double tap", []ev{{0, 'd', 5, 5}, {80, 'u', 5, 5}, {250, 'd', 6, 5}, {320, 'u', 6, 5}}, []gestureKind{gestTap, gestDoubleTap}},
		{"two taps too far apart in time", []ev{{0, 'd', 5, 5}, {80, 'u', 5, 5}, {500, 'd', 5, 5}, {560, 'u', 5, 5}}, []gestureKind{gestTap, gestTap}},
		{"two taps too far apart in space", []ev{{0, 'd', 5, 5}, {80, 'u', 5, 5}, {200, 'd', 9, 5}, {260, 'u', 9, 5}}, []gestureKind{gestTap, gestTap}},
		{"long press fires while held", []ev{{0, 'd', 5, 5}, {499, 'p', 0, 0}, {500, 'p', 0, 0}, {900, 'u', 5, 5}}, []gestureKind{gestLongPress}},
		{"long press without a tick", []ev{{0, 'd', 5, 5}, {650, 'u', 5, 5}}, []gestureKind{gestLongPress}},
		{"held after moving is no long press", []ev{{0, 'd', 5, 5}, {100, 'm', 5, 8}, {700, 'p', 0, 0}, {800, 'u', 5, 8}}, []gestureKind{gestDrag, gestDragEnd}},
		{"swipe right", []ev{{0, 'd', 0, 9}, {50, 'm', 3, 9}, {100, 'm', 7, 10}, {150, 'u', 8, 10}}, []gestureKind{gestSwipe}},
		{"swipe left", []ev{{0, 'd', 30, 9}, {50, 'm', 26, 9}, {100, 'u', 22, 9}}, []gestureKind{gestSwipe}},
		{"five columns is no swipe", []ev{{0, 'd', 0, 9}, {50, 'm', 3, 9}, {100, 'u', 5, 9}}, nil},
		{"slow horizontal drag is no swipe", []ev{{0, 'd', 0, 9}, {400, 'm', 4, 9}, {900, 'm', 8, 9}, {1200, 'u', 8, 9}}, nil},
		{"diagonal is a vertical drag", []ev{{0, 'd', 10, 5}, {50, 'm', 16, 9}, {100, 'u', 16, 9}}, []gestureKind{gestDrag, gestDragEnd}},
		{"vertical drag", []ev{{0, 'd', 10, 15}, {30, 'm', 10, 13}, {60, 'm', 10, 11}, {90, 'u', 10, 10}}, []gestureKind{gestDrag, gestDrag, gestDragEnd}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			at := start
			r := recognizer{clock: func() time.Time { return at }}
			var got []gestureKind
			for _, e := range c.evs {
				at = start.Add(time.Duration(e.ms) * time.Millisecond)
				var g gesture
				switch e.kind {
				case 'd':
					r.press(e.x, e.y)
				case 'm':
					g = r.motion(e.x, e.y)
				case 'u':
					g = r.release(e.x, e.y)
				case 'p':
					g = r.poll()
				}
				if g.kind != gestNone {
					got = append(got, g.kind)
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Fatalf("gestures %v, want %v", got, c.want)
			}
		})
	}
}

func TestDragSpeed(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	at := start
	r := recognizer{clock: func() time.Time { return at }}
	r.press(10, 15)
	for i := 1; i <= 4; i++ {
		at = at.Add(20 * time.Millisecond)
		r.motion(10, 15-i)
	}
	at = at.Add(10 * time.Millisecond)
	if g := r.release(10, 11); g.kind != gestDragEnd || g.dy != -4 || g.speed > -flingMinSpeed {
		t.Fatalf("a quick flick: %+v, want a drag end up past %v rows/s", g, flingMinSpeed)
	}
	r.press(10, 15)
	for i := 1; i <= 4; i++ {
		at = at.Add(300 * time.Millisecond)
		r.motion(10, 15-i)
	}
	at = at.Add(300 * time.Millisecond)
	if g := r.release(10, 11); g.kind != gestDragEnd || g.speed != 0 {
		t.Fatalf("a slow drag that rested before release: %+v, want no speed", g)
	}
}

func TestPhoneTapOpensThread(t *testing.T) {
	m := seeded(t, 50, 30)
	x, y := cellOf(t, m, "Reminder: label")
	touch(t, m, tapSteps(x, y)...)
	if !m.threadOpen || m.focus != PaneThread || m.thread[0].Text[:8] != "Reminder" {
		t.Fatalf("one tap: thread open %v, focus %v", m.threadOpen, m.focus)
	}
	touch(t, m, swipeSteps(10, 20, 15, 150*time.Millisecond)...)
	if m.threadOpen || m.focus != PaneMain {
		t.Fatal("a swipe right did not close the thread")
	}
	x, y = cellOf(t, m, "Reminder: label")
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{40 * time.Millisecond, sgrMove(x+1, y)}, touchStep{60 * time.Millisecond, sgrUp(x+1, y+1)}, tick(time.Second))
	if !m.threadOpen {
		t.Fatal("a tap with a cell of jitter did not open the thread")
	}
}

func TestPhoneTapIgnoresStrayMotion(t *testing.T) {
	m := seeded(t, 50, 30)
	x, y := cellOf(t, m, "Reminder: label")
	cur := m.mainCur
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{40 * time.Millisecond, sgrMove(x+3, y)}, touchStep{60 * time.Millisecond, sgrUp(x+3, y)}, tick(time.Second))
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{400 * time.Millisecond, sgrUp(x, y)}, tick(time.Second))
	if m.threadOpen || m.mainCur != cur || m.actions != nil {
		t.Fatalf("stray motion or a slow tap acted: thread %v, row %d->%d, sheet %v", m.threadOpen, cur, m.mainCur, m.actions != nil)
	}
}

func TestWideTapSelectsThenOpens(t *testing.T) {
	m := seeded(t, 120, 40)
	press(m, "tab")
	x, y := cellOf(t, m, "Reminder: label")
	touch(t, m, tapSteps(x, y)...)
	if m.threadOpen || m.items[m.mainCur].msg.Text[:8] != "Reminder" {
		t.Fatalf("the first tap opened the thread or missed: open %v", m.threadOpen)
	}
	touch(t, m, tapSteps(x, y)...)
	if !m.threadOpen {
		t.Fatal("a tap on the selected message did not open its thread")
	}
}

func TestSwipeOpensAndClosesTheDrawer(t *testing.T) {
	m := seeded(t, 50, 30)
	touch(t, m, swipeSteps(10, 18, 15, 150*time.Millisecond)...)
	if m.focus == PaneSidebar {
		t.Fatal("a swipe away from the edge opened the drawer")
	}
	touch(t, m, swipeSteps(0, 5, 15, 150*time.Millisecond)...)
	if m.focus == PaneSidebar {
		t.Fatal("five columns opened the drawer")
	}
	touch(t, m, swipeSteps(0, 9, 15, 2*time.Second)...)
	if m.focus == PaneSidebar {
		t.Fatal("a slow drag opened the drawer")
	}
	touch(t, m, swipeSteps(0, 9, 15, 150*time.Millisecond)...)
	if m.focus != PaneSidebar || m.motion.drawer.pos != 1 {
		t.Fatalf("an edge swipe did not open the drawer: focus %v", m.focus)
	}
	assertFrame(t, m, 50, 30)
	touch(t, m, swipeSteps(25, 15, 15, 150*time.Millisecond)...)
	if m.focus != PaneMain || m.motion.drawer.pos != 0 {
		t.Fatalf("a swipe left did not close the drawer: focus %v", m.focus)
	}
}

func TestDragScrollsAndFlings(t *testing.T) {
	m := seeded(t, 40, 20)
	cur, off := m.mainCur, m.mainVP.YOffset()
	if off < 4 {
		t.Fatalf("the seed does not scroll at 40x20: offset %d", off)
	}
	x, y := 10, m.headH()+3
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{100 * time.Millisecond, sgrMove(x, y+1)}, touchStep{100 * time.Millisecond, sgrMove(x, y+2)})
	if got := m.mainVP.YOffset(); got != off-2 {
		t.Fatalf("dragging two rows down: offset %d, want %d", got, off-2)
	}
	touch(t, m, touchStep{100 * time.Millisecond, sgrMove(x, y+3)}, touchStep{300 * time.Millisecond, sgrUp(x, y+3)})
	if got := m.mainVP.YOffset(); got != off-3 || m.mainCur != cur || m.motion.fling.vel != 0 {
		t.Fatalf("slow drag: offset %d (want %d), row %d (want %d), fling %v", got, off-3, m.mainCur, cur, m.motion.fling.vel)
	}
	assertFrame(t, m, 40, 20)

	m.motion.off = false
	touch(t, m, touchStep{time.Second, sgrDown(x, y+2)}, touchStep{15 * time.Millisecond, sgrMove(x, y+1)}, touchStep{15 * time.Millisecond, sgrMove(x, y)}, touchStep{10 * time.Millisecond, sgrUp(x, y)})
	flung := m.mainVP.YOffset()
	if flung != off-1 || m.motion.fling.vel <= 0 {
		t.Fatalf("a flick up: offset %d (want %d), fling %v", flung, off-1, m.motion.fling.vel)
	}
	frames := 0
	for m.motion.moving() && frames < 200 {
		mouse(m, frameMsg{})
		frames++
	}
	if m.motion.moving() || m.mainVP.YOffset() <= flung {
		t.Fatalf("after %d frames: still moving %v, offset %d from %d", frames, m.motion.moving(), m.mainVP.YOffset(), flung)
	}
	press(m, "k")
	if m.freeMain != nil {
		t.Fatal("a key left the list free-scrolled")
	}
}

func TestLongPressNeedsStillness(t *testing.T) {
	m := seeded(t, 50, 30)
	x, y := cellOf(t, m, "Reminder: label")
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{100 * time.Millisecond, sgrMove(x, y+3)}, tick(longPressDur), touchStep{100 * time.Millisecond, sgrUp(x, y+3)})
	if m.actions != nil {
		t.Fatal("a moved press opened the action sheet")
	}
}

func longStore(t *testing.T) bus.Store {
	s := tempStore(t)
	for i := range 3 {
		post(t, s, bus.PostInput{Channel: "general", Author: "aviral/trooper-1", Text: fmt.Sprintf("short %d", i)})
	}
	var rows []string
	for i := 1; i <= 12; i++ {
		rows = append(rows, fmt.Sprintf("row %02d", i))
	}
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-x", Text: strings.Join(rows, "\n")})
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/trooper-1", Text: "last"})
	return s
}

func TestDoubleTapPinsALongMessage(t *testing.T) {
	m := open(t, longStore(t), "aviral", 50, 30)
	x, y := cellOf(t, m, "row 01")
	if !strings.Contains(strings.Join(plain(m), "\n"), "more lines") {
		t.Fatalf("the long message is not collapsed:\n%s", strings.Join(plain(m), "\n"))
	}
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{60 * time.Millisecond, sgrUp(x, y)}, touchStep{120 * time.Millisecond, sgrDown(x, y)}, touchStep{60 * time.Millisecond, sgrUp(x, y)}, tick(time.Second))
	id := m.items[m.mainCur].msg.ID
	if m.threadOpen || !m.pinned[id] || !strings.Contains(m.items[m.mainCur].msg.Text, "row 12") {
		t.Fatalf("double tap: thread open %v, pinned %v", m.threadOpen, m.pinned)
	}
	if frame := strings.Join(plain(m), "\n"); !strings.Contains(frame, "▾ collapse") {
		t.Fatalf("pinned open, it is not expanded:\n%s", frame)
	}
	x, y = cellOf(t, m, "row 01")
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{60 * time.Millisecond, sgrUp(x, y)}, touchStep{120 * time.Millisecond, sgrDown(x, y)}, touchStep{60 * time.Millisecond, sgrUp(x, y)}, tick(time.Second))
	if m.pinned[id] || m.threadOpen {
		t.Fatalf("a second double tap did not pin it collapsed: %v", m.pinned)
	}
	x, y = cellOf(t, m, "row 01")
	touch(t, m, touchStep{time.Second, sgrDown(x, y)}, touchStep{60 * time.Millisecond, sgrUp(x, y)})
	if m.threadOpen {
		t.Fatal("a single tap on a long message acted before the double-tap window passed")
	}
	touch(t, m, tick(doubleTapGap))
	if !m.threadOpen {
		t.Fatal("the single tap never acted")
	}
}
