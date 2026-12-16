package holotable

import (
	"strings"
	"testing"
)

func rowWith(t *testing.T, frame []string, text string) int {
	t.Helper()
	for i, row := range frame {
		if strings.Contains(row, text) {
			return i
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, strings.Join(frame, "\n"))
	return -1
}

func TestLongPressActionSheet(t *testing.T) {
	for _, size := range [][2]int{{40, 20}, {50, 30}} {
		w, h := size[0], size[1]
		m := seeded(t, w, h)
		x, y := cellOf(t, m, "Reminder: label")
		touch(t, m, longPressSteps(x, y)...)
		if m.actions == nil || m.threadOpen || m.items[m.mainCur].msg.Text[:8] != "Reminder" {
			t.Fatalf("%v: long press: sheet %v, thread %v", size, m.actions != nil, m.threadOpen)
		}
		frame := assertFrame(t, m, w, h)
		bw := min(actionsMaxW, w-4)
		bx := (w - bw) / 2
		items := []string{"Reply", "React · unavailable", "Open thread", "Copy id", "Mark read · unavailable"}
		per := 1
		if h >= tallTouchHeight {
			per = 2
		}
		top := rowWith(t, frame, "╭─ Message ")
		for i, it := range items {
			row := []rune(frame[top+1+i*per])
			got := strings.TrimSpace(string(row[bx+1 : bx+bw-1]))
			if got != it || row[bx] != '│' || row[bx+bw-1] != '│' {
				t.Fatalf("%v: sheet row %d is %q, want %q in a box %d wide at %d:\n%s", size, i, string(row), it, bw, bx, strings.Join(frame, "\n"))
			}
		}
		if bottom := top + 1 + (len(items)-1)*per + 1; !strings.HasPrefix(string([]rune(frame[bottom])[bx:]), "╰"+strings.Repeat("─", bw-2)+"╯") {
			t.Fatalf("%v: no bottom edge on row %d:\n%s", size, bottom, strings.Join(frame, "\n"))
		}

		touch(t, m, tapSteps(bx+3, top+1+2*per)...)
		if m.actions != nil || !m.threadOpen {
			t.Fatalf("%v: Open thread: sheet %v, thread %v", size, m.actions != nil, m.threadOpen)
		}
		press(m, "q")
	}
}

func TestActionSheetClosesAndCopies(t *testing.T) {
	m := seeded(t, 50, 30)
	x, y := cellOf(t, m, "Reminder: label")
	id := m.items[m.mainCur].msg.ID
	touch(t, m, longPressSteps(x, y)...)
	id = m.items[m.mainCur].msg.ID
	touch(t, m, tapSteps(1, 1)...)
	if m.actions != nil || m.focus == PaneSidebar {
		t.Fatal("a tap outside did not just close the sheet")
	}
	touch(t, m, longPressSteps(x, y)...)
	press(m, "j")
	if m.actions == nil || m.items[m.mainCur].msg.ID != id {
		t.Fatal("a key under the sheet acted")
	}
	press(m, "esc")
	if m.actions != nil {
		t.Fatal("esc did not close the sheet")
	}
	touch(t, m, longPressSteps(x, y)...)
	cx, cy := cellOf(t, m, "Copy id")
	touch(t, m, tapSteps(cx+12, cy)...)
	if m.actions != nil || !strings.HasPrefix(m.flash, "yanked ") {
		t.Fatalf("Copy id: sheet %v, flash %q", m.actions != nil, m.flash)
	}
	touch(t, m, longPressSteps(x, y)...)
	rx, ry := cellOf(t, m, "React")
	touch(t, m, tapSteps(rx, ry)...)
	if m.actions == nil {
		t.Fatal("tapping the unavailable React closed the sheet")
	}
	touch(t, m, tapSteps(cellOf(t, m, "Reply"))...)
	if m.actions != nil || m.mode != ModeInsert || !m.replying || !m.threadOpen {
		t.Fatalf("Reply: mode %v, replying %v", m.mode, m.replying)
	}
}
