package holotable

import (
	"strings"
	"testing"
)

func TestMTogglesAMaximizedThread(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {72, 30}} {
		w, h := size[0], size[1]
		m := longThread(t, w, h, 5)
		normal := strings.Join(assertFrame(t, m, w, h), "\n")
		if !strings.Contains(normal, "pinned root message") || !strings.Contains(normal, "Today") {
			t.Fatalf("%dx%d: setup frame:\n%s", w, h, normal)
		}
		sideW, mainW, threadW := m.columns()

		press(m, "m")
		maxed := strings.Join(assertFrame(t, m, w, h), "\n")
		if s, mw, tw := m.columns(); !m.threadMax || s != 0 || mw != 0 || tw != w || m.focus != PaneThread {
			t.Fatalf("%dx%d: m left columns %d/%d/%d, max %v, focus %s", w, h, s, mw, tw, m.threadMax, m.focus)
		}
		if strings.Contains(maxed, "Channels") || strings.Contains(maxed, "5 replies  Last reply") || !strings.Contains(maxed, "reply number 05") {
			t.Fatalf("%dx%d: the thread does not take the screen:\n%s", w, h, maxed)
		}
		if w >= 100 && !strings.Contains(maxed, "m restore · q close") {
			t.Fatalf("%dx%d: the thread title lacks the restore hint:\n%s", w, h, maxed)
		}

		press(m, "m")
		if s, mw, tw := m.columns(); m.threadMax || s != sideW || mw != mainW || tw != threadW {
			t.Fatalf("%dx%d: m again left columns %d/%d/%d, want %d/%d/%d", w, h, s, mw, tw, sideW, mainW, threadW)
		}
		if again := strings.Join(assertFrame(t, m, w, h), "\n"); again != normal {
			t.Fatalf("%dx%d: restoring changed the frame:\n%s\nwant:\n%s", w, h, again, normal)
		}
	}
}

func TestMTypesInTheComposerAndClosingTheThreadRestores(t *testing.T) {
	t.Parallel()
	m := longThread(t, 160, 45, 3)
	press(m, "m", "i", "m", "m")
	if !m.threadMax || m.reply.Value() != "mm" {
		t.Fatalf("typing m in the reply composer: max %v, draft %q", m.threadMax, m.reply.Value())
	}
	press(m, "esc", "q")
	if m.threadOpen || m.threadMax {
		t.Fatalf("q left the thread open %v, maximized %v", m.threadOpen, m.threadMax)
	}
	press(m, "enter")
	if !m.threadOpen || m.threadMax {
		t.Fatalf("the next thread opened maximized: open %v, max %v", m.threadOpen, m.threadMax)
	}
	if side, _, _ := m.columns(); side == 0 {
		t.Fatal("the sidebar stayed hidden")
	}
}

func TestMIsANoOpOnAPhoneWhereTheThreadIsASheet(t *testing.T) {
	t.Parallel()
	m := longThread(t, 50, 30, 5)
	if !m.sheet() {
		t.Fatal("a 50-column thread is not a sheet")
	}
	before := strings.Join(assertFrame(t, m, 50, 30), "\n")
	press(m, "m")
	if after := strings.Join(assertFrame(t, m, 50, 30), "\n"); m.threadMax || after != before {
		t.Fatalf("m changed the phone sheet:\n%s", after)
	}
}

func TestMaximizeEasesOutAndBack(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {72, 30}} {
		w, h := size[0], size[1]
		m, still := longThread(t, w, h, 5), longThread(t, w, h, 5)
		ticks := moving(m)
		side0, _, thread0 := m.columns()
		for _, grow := range []bool{true, false} {
			press(m, "m")
			press(still, "m")
			if s, _, tw := m.columns(); *ticks == 0 || (grow && (s != side0 || tw != thread0)) {
				t.Fatalf("%dx%d: m snapped to %d/%d or scheduled no frame", w, h, s, tw)
			}
			var widths, sides []int
			n := frames(t, m, func() {
				whole(t, m)
				s, _, tw := m.columns()
				widths, sides = append(widths, tw), append(sides, s)
			})
			if n > 15 {
				t.Fatalf("%dx%d: %d frames is slower than 250ms", w, h, n)
			}
			mid := 0
			for i, tw := range widths {
				if tw > thread0 && tw < w {
					mid++
				}
				if i > 0 && (grow && (tw < widths[i-1] || sides[i] > sides[i-1]) || !grow && (tw > widths[i-1] || sides[i] < sides[i-1])) {
					t.Fatalf("%dx%d grow %v: not monotonic: thread %v side %v", w, h, grow, widths, sides)
				}
			}
			if mid < 3 {
				t.Fatalf("%dx%d grow %v: too few intermediate widths %v", w, h, grow, widths)
			}
			settles(t, m, still, ticks)
		}
	}
}

func TestMaximizeReversesFromWhereItIs(t *testing.T) {
	t.Parallel()
	m, still := longThread(t, 160, 45, 5), longThread(t, 160, 45, 5)
	ticks := moving(m)
	_, _, thread0 := m.columns()
	press(m, "m")
	for range 3 {
		m.Update(frameMsg{})
	}
	_, _, at := m.columns()
	if at <= thread0 || at >= 160 {
		t.Fatalf("three frames in, the thread is %d columns", at)
	}
	press(m, "m")
	if _, _, tw := m.columns(); tw != at {
		t.Fatalf("reversing jumped from %d to %d columns", at, tw)
	}
	prev := at
	frames(t, m, func() {
		whole(t, m)
		_, _, tw := m.columns()
		if tw > prev+(160-thread0)/4 || tw < thread0 {
			t.Fatalf("reversing jumped from %d to %d columns", prev, tw)
		}
		prev = tw
	})
	settles(t, m, still, ticks)
}

func TestKeysWorkWhileMaximizing(t *testing.T) {
	t.Parallel()
	m, still := longThread(t, 160, 45, 5), longThread(t, 160, 45, 5)
	ticks := moving(m)
	press(m, "m")
	m.Update(frameMsg{})
	press(m, "k", "k")
	press(still, "m", "k", "k")
	if m.threadCur != still.threadCur {
		t.Fatalf("k mid-animation selected %d, want %d", m.threadCur, still.threadCur)
	}
	frames(t, m, func() { whole(t, m) })
	settles(t, m, still, ticks)
}

func TestReducedMotionSnapsTheMaximize(t *testing.T) {
	t.Parallel()
	m := longThread(t, 160, 45, 5)
	ticks := moving(m)
	m.motion.still()
	press(m, "m")
	if s, mw, tw := m.columns(); *ticks != 0 || m.motion.ticking || s != 0 || mw != 0 || tw != 160 {
		t.Fatalf("with motion off m scheduled %d ticks and left %d/%d/%d", *ticks, s, mw, tw)
	}
}
