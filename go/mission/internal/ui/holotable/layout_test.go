package holotable

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestBreakpointTable(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		w, h   int
		tier   tier
		side   int
		sheet  bool
		thread [3]int
	}{
		{40, 30, tierPhone, 0, true, [3]int{}},
		{59, 30, tierPhone, 0, true, [3]int{}},
		{60, 30, tierNarrow, 0, true, [3]int{}},
		{62, 30, tierNarrow, 0, false, [3]int{0, 40, 22}},
		{72, 30, tierNarrow, 0, false, [3]int{0, 50, 22}},
		{99, 30, tierNarrow, 0, false, [3]int{0, 70, 29}},
		{100, 30, tierWide, 25, false, [3]int{25, 45, 30}},
		{160, 45, tierWide, 30, false, [3]int{30, 82, 48}},
		{120, 20, tierNarrow, 0, false, [3]int{0, 84, 36}},
		{120, 21, tierWide, 30, false, [3]int{30, 54, 36}},
	} {
		t.Run(fmt.Sprintf("%dx%d", c.w, c.h), func(t *testing.T) {
			m := seeded(t, c.w, c.h)
			if m.tier() != c.tier {
				t.Fatalf("tier %d, want %d", m.tier(), c.tier)
			}
			frame := strings.Join(assertFrame(t, m, c.w, c.h), "\n")
			if side, _, _ := m.columns(); side != c.side {
				t.Fatalf("sidebar %d, want %d", side, c.side)
			}
			if drawn := strings.Contains(frame, "≡"); drawn != m.drawer() {
				t.Fatalf("≡ drawn %v with the drawer %v", drawn, m.drawer())
			}
			press(m, "enter")
			if !m.threadOpen || m.focus != PaneThread {
				t.Fatal("enter did not open the thread")
			}
			assertFrame(t, m, c.w, c.h)
			if m.sheet() != c.sheet {
				t.Fatalf("sheet %v, want %v", m.sheet(), c.sheet)
			}
			if side, main, thread := m.columns(); !c.sheet && [3]int{side, main, thread} != c.thread {
				t.Fatalf("columns %d/%d/%d, want %v", side, main, thread, c.thread)
			}
			press(m, "esc")
			assertFrame(t, m, c.w, c.h)
		})
	}
}

func TestTaskCardFollowsTheTable(t *testing.T) {
	for _, c := range []struct {
		w, h  int
		sheet bool
		cover bool
	}{
		{40, 30, true, false},
		{59, 30, true, false},
		{60, 30, true, false},
		{99, 30, true, false},
		{100, 30, false, true},
		{160, 45, false, false},
	} {
		t.Run(fmt.Sprintf("%dx%d", c.w, c.h), func(t *testing.T) {
			m, _, _ := tasksAt(t, c.w, c.h)
			press(m, "enter")
			assertFrame(t, m, c.w, c.h)
			_, mainW, _ := m.settled()
			if m.sheet() != c.sheet || !c.sheet && (mainW == 0) != c.cover {
				t.Fatalf("sheet %v, covering %v", m.sheet(), mainW == 0)
			}
		})
	}
}

func TestShortTerminalsUseTheNarrowLayout(t *testing.T) {
	t.Parallel()
	m := seeded(t, 140, 40)
	if m.drawer() {
		t.Fatal("a tall wide terminal has a drawer")
	}
	m.Update(tea.WindowSizeMsg{Width: 140, Height: landscapeRows})
	if m.tier() != tierNarrow {
		t.Fatalf("a landscape phone is tier %d", m.tier())
	}
	assertFrame(t, m, 140, landscapeRows)
}
