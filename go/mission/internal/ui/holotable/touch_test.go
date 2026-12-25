package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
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
		items := []string{"r Reply", "+ React", "t Open thread", "R Quote reply", "E Edit", "D Delete", "L Label…", "y Copy…", "Z Show raw text", "f Watch thread"}
		per := 1
		if h >= tallTouchHeight {
			per = 2
		}
		top := rowWith(t, frame, "╭─ Message ")
		for i, it := range items {
			row := []rune(frame[top+1+i*per])
			got := strings.Join(strings.Fields(string(row[bx+1:bx+bw-1])), " ")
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
		press(m, "esc")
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
	cx, cy := cellOf(t, m, "Copy…")
	touch(t, m, tapSteps(cx+12, cy)...)
	touch(t, m, tapSteps(cellOf(t, m, "Message id"))...)
	if m.actions != nil || !strings.HasPrefix(m.flash, "yanked ") {
		t.Fatalf("Copy id: sheet %v, flash %q", m.actions != nil, m.flash)
	}
	for _, want := range []bool{true, false} {
		touch(t, m, longPressSteps(x, y)...)
		touch(t, m, tapSteps(cellOf(t, m, "React"))...)
		assertFrame(t, m, 50, 30)
		if frame := strings.Join(plain(m), "\n"); m.actions == nil || !strings.Contains(frame, "thumbs up") || strings.Contains(frame, "thumbs up ✓") == want {
			t.Fatalf("React opened no emoji sheet, or marked it wrongly:\n%s", frame)
		}
		touch(t, m, tapSteps(cellOf(t, m, "thumbs up"))...)
		if m.actions != nil || reacted(m, id, "thumbs_up") != want {
			t.Fatalf("thumbs up: sheet %v, reacted %v, want %v", m.actions != nil, reacted(m, id, "thumbs_up"), want)
		}
	}
	touch(t, m, longPressSteps(x, y)...)
	touch(t, m, tapSteps(cellOf(t, m, "Reply"))...)
	if m.actions != nil || m.mode != ModeInsert || !m.replying || !m.threadOpen {
		t.Fatalf("Reply: mode %v, replying %v", m.mode, m.replying)
	}
}

func TestPhoneActionBar(t *testing.T) {
	for _, c := range []struct {
		w, h int
		bar  string
	}{
		{40, 20, "  Reply   ·  React  · Thread  ·  More   "},
		{50, 30, "   Reply    ·   React    ·  Thread   ·    More    "},
	} {
		m := seeded(t, c.w, c.h)
		frame := assertFrame(t, m, c.w, c.h)
		at := rowWith(t, frame, "Reply")
		if frame[at] != c.bar || !strings.HasPrefix(frame[at+1], " ╭") {
			t.Fatalf("%dx%d: bar %q, want %q right above the composer:\n%s", c.w, c.h, frame[at], c.bar, strings.Join(frame, "\n"))
		}
		rule := strings.Repeat("─", c.w)
		if tall := c.h >= tallTouchHeight; (frame[at-1] == rule) != tall {
			t.Fatalf("%dx%d: rule above the bar %v, want %v", c.w, c.h, frame[at-1] == rule, tall)
		}

		touch(t, m, tapSteps(c.w*5/8, at)...)
		if !m.threadOpen || m.focus != PaneThread {
			t.Fatalf("%dx%d: Thread did not open the thread", c.w, c.h)
		}
		frame = assertFrame(t, m, c.w, c.h)
		if rowWith(t, frame, "React") != at {
			t.Fatalf("%dx%d: the thread's bar moved:\n%s", c.w, c.h, strings.Join(frame, "\n"))
		}
		press(m, "esc")
		touch(t, m, tapSteps(c.w*3/8, at)...)
		if frame := strings.Join(plain(m), "\n"); m.actions == nil || m.threadOpen || !strings.Contains(frame, "tada") {
			t.Fatalf("%dx%d: React opened no emoji sheet:\n%s", c.w, c.h, frame)
		}
		press(m, "esc")
		touch(t, m, tapSteps(c.w-2, at)...)
		if m.actions == nil {
			t.Fatalf("%dx%d: More opened no sheet", c.w, c.h)
		}
		press(m, "esc")
		touch(t, m, tapSteps(1, at)...)
		if m.mode != ModeInsert || !m.replying {
			t.Fatalf("%dx%d: Reply: mode %v", c.w, c.h, m.mode)
		}
		if frame := strings.Join(plain(m), "\n"); strings.Contains(frame, "React") {
			t.Fatalf("%dx%d: the bar shows while writing:\n%s", c.w, c.h, frame)
		}
	}
}

func TestNoActionBarWide(t *testing.T) {
	m := seeded(t, 120, 40)
	press(m, "tab")
	if frame := strings.Join(plain(m), "\n"); strings.Contains(frame, "React") || strings.Contains(frame, "➤") {
		t.Fatalf("the wide frame shows phone controls:\n%s", frame)
	}
}

func TestPhoneSendTap(t *testing.T) {
	m := seeded(t, 50, 30)
	sx, sy := cellOf(t, m, "➤")
	touch(t, m, tapSteps(sx, sy)...)
	if m.mode != ModeInsert || m.replying {
		t.Fatalf("➤ on an empty draft: mode %v, want writing in the channel", m.mode)
	}
	press(m, "Sent by tap.")
	touch(t, m, tapSteps(sx, sy)...)
	if m.composer.Value() != "" || m.mode != ModeNormal || !hasText(t, m.store, "Sent by tap.") {
		t.Fatalf("➤ did not send and leave the composer: draft %q mode %v", m.composer.Value(), m.mode)
	}
	press(m, "i", "Typed then left.", "esc")
	sx, sy = cellOf(t, m, "➤")
	touch(t, m, tapSteps(sx+1, sy+1)...)
	if m.mode != ModeNormal || !hasText(t, m.store, "Typed then left.") {
		t.Fatalf("➤ outside the composer: mode %v", m.mode)
	}
	touch(t, m, tapSteps(4, sy)...)
	if m.mode != ModeInsert {
		t.Fatal("a tap on the composer did not focus it")
	}
	x, y := cellOf(t, m, "Weekly")
	touch(t, m, tapSteps(x, y)...)
	if m.mode != ModeNormal || !m.threadOpen {
		t.Fatalf("a tap on a message while writing: mode %v, thread %v", m.mode, m.threadOpen)
	}
}

func hasText(t *testing.T, s bus.Store, text string) bool {
	t.Helper()
	msgs, err := s.Read(context.Background(), bus.ReadFilter{Channel: "general"})
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range msgs {
		if msg.Text == text {
			return true
		}
	}
	return false
}

func TestPhoneComposerGrowsToFourRows(t *testing.T) {
	m := seeded(t, 40, 20)
	press(m, "i")
	for range 6 {
		press(m, "line", "alt+enter")
	}
	frame := assertFrame(t, m, 40, 20)
	if m.composer.Height() != phoneDraftRows {
		t.Fatalf("the phone draft is %d rows, want %d", m.composer.Height(), phoneDraftRows)
	}
	at := rowWith(t, frame, "➤")
	if at != 20-2 || !strings.HasSuffix(strings.TrimRight(frame[at], " "), "➤ │") {
		t.Fatalf("➤ is not at the right of the last draft row:\n%s", strings.Join(frame, "\n"))
	}
	last := frame[20-2-phoneDraftRows-1]
	if !strings.Contains(last, "kind=decision.") {
		t.Fatalf("the last message is not above the composer (%q):\n%s", last, strings.Join(frame, "\n"))
	}
}

func TestHeightShrinkKeepsTheBottom(t *testing.T) {
	m := seeded(t, 50, 30)
	press(m, "G", "k")
	frame := plain(m)
	bar := rowWith(t, frame, "Reply   ")
	above := frame[bar-2]
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 22})
	frame = assertFrame(t, m, 50, 22)
	if got := frame[rowWith(t, frame, "Reply   ")-1]; got != above {
		t.Fatalf("the list's last row was %q, now %q:\n%s", above, got, strings.Join(frame, "\n"))
	}

	m = seeded(t, 50, 30)
	press(m, "gg", "i")
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 16})
	frame = assertFrame(t, m, 50, 16)
	top := rowWith(t, frame, "╭")
	for top < len(frame) && !strings.HasPrefix(frame[top], " ╭") {
		top++
	}
	if !strings.Contains(frame[top-1], "on kind=decision.") {
		t.Fatalf("writing, the newest message is not right above the composer:\n%s", strings.Join(frame, "\n"))
	}
}

func reacted(m *Model, id int64, name string) bool {
	for _, it := range m.items {
		if it.msg.ID == id {
			return slices.Contains(it.msg.Reactions[name], m.actor)
		}
	}
	return false
}

func TestActionSheetOpensAttachments(t *testing.T) {
	m := seeded(t, 50, 30)
	x, y := cellOf(t, m, "s01.tape")
	touch(t, m, longPressSteps(x, y)...)
	if m.actions == nil {
		t.Fatal("no sheet on the message with files")
	}
	touch(t, m, tapSteps(cellOf(t, m, "Open attachment"))...)
	if m.actions != nil || m.picking == nil || !strings.HasPrefix(m.flash, "open:") {
		t.Fatalf("Open attachment did not ask which file: sheet %v, flash %q", m.actions != nil, m.flash)
	}
}
