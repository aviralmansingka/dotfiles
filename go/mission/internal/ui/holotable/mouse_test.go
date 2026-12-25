package holotable

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
)

// cellOf finds text in the plain frame: its first cell's column and row.
func cellOf(t *testing.T, m *Model, text string) (x, y int) {
	t.Helper()
	for y, row := range plain(m) {
		if i := strings.Index(row, text); i >= 0 {
			return lg.Width(row[:i]), y
		}
	}
	t.Fatalf("%q is not on screen:\n%s", text, strings.Join(plain(m), "\n"))
	return 0, 0
}

// mouse delivers one mouse message and the loads it starts.
func mouse(m *Model, msg tea.Msg) {
	_, cmd := m.Update(msg)
	drain(m, cmd)
}

func clickAt(m *Model, x, y int) {
	c := clockOf(m)
	*c = c.Add(time.Second)
	touchDown(m, x, y)
	*c = c.Add(50 * time.Millisecond)
	touchUp(m, x, y)
	*c = c.Add(time.Second)
	mouse(m, gestureTickMsg{})
}

func clickOn(t *testing.T, m *Model, text string) {
	t.Helper()
	x, y := cellOf(t, m, text)
	clickAt(m, x, y)
}

// At phone size the sidebar is gone: the main pane takes the width, and a ≡
// at the top left of its header carries the unread total.
func TestNarrowLayoutHidesTheSidebar(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{50, 30}, {40, 20}} {
		m := seeded(t, size[0], size[1])
		frame := assertFrame(t, m, size[0], size[1])
		if side, mainW, _ := m.columns(); side != 0 || mainW != size[0] {
			t.Fatalf("%v: columns %d/%d, want the main pane full width", size, side, mainW)
		}
		if !strings.HasPrefix(frame[1], "│ ≡") {
			t.Fatalf("%v: no ≡ at the header's top left: %q", size, frame[1])
		}
		if all := strings.Join(frame, "\n"); strings.Contains(all, "? help") || strings.Contains(all, "# bus-store") {
			t.Fatalf("%v: the sidebar is drawn:\n%s", size, all)
		}
		press(m, "enter") // the thread, and back
		assertFrame(t, m, size[0], size[1])
		press(m, "esc", "gc")
		assertFrame(t, m, size[0], size[1])
	}
}

func TestWideLayoutKeepsTheSidebar(t *testing.T) {
	t.Parallel()
	m := seeded(t, 160, 45)
	frame := strings.Join(assertFrame(t, m, 160, 45), "\n")
	if !strings.Contains(frame, "? help") || !strings.Contains(frame, "# bus-store") || strings.Contains(frame, "≡") {
		t.Fatalf("the wide frame lost its sidebar or shows ≡:\n%s", frame)
	}
	press(m, "enter")
	if frame := strings.Join(plain(m), "\n"); !strings.Contains(frame, "esc close") || strings.Contains(frame, "‹") {
		t.Fatalf("the wide thread pane changed its title:\n%s", frame)
	}
}

// The drawer opens by key or by tapping ≡, lists the channels, and picking
// one opens it and closes the drawer; esc or a tap beside it closes it.
func TestNarrowChannelDrawer(t *testing.T) {
	t.Parallel()
	m := seeded(t, 50, 30)
	press(m, "gc")
	frame := strings.Join(assertFrame(t, m, 50, 30), "\n")
	if m.motion.drawer.pos != 1 || !strings.Contains(frame, "# bus-store") || !strings.Contains(frame, "Inbox") || !strings.Contains(frame, "Tasks") {
		t.Fatalf("ctrl+b did not open the drawer:\n%s", frame)
	}
	press(m, "esc")
	if m.motion.drawer.pos != 0 || m.focus != PaneMain || strings.Contains(strings.Join(plain(m), "\n"), "# bus-store") {
		t.Fatal("esc did not close the drawer")
	}

	// By key: from #general, j passes the dotfiles section to bus-store.
	press(m, "gc", "jj", "enter")
	if m.view.path != "m/dotfiles/bus-store" || m.motion.drawer.pos != 0 || m.focus != PaneMain {
		t.Fatalf("enter in the drawer: view %q, drawer %v, focus %v", m.view.path, m.motion.drawer.pos, m.focus)
	}

	// By tap: ≡, then a channel.
	clickOn(t, m, "≡")
	if m.motion.drawer.pos != 1 {
		t.Fatal("tapping ≡ did not open the drawer")
	}
	assertFrame(t, m, 50, 30)
	clickOn(t, m, "# holotable-comms")
	if m.view.path != "m/dotfiles/holotable-comms" || m.motion.drawer.pos != 0 || m.focus != PaneMain || !m.engaged {
		t.Fatalf("tapping a channel: view %q, drawer %v, focus %v", m.view.path, m.motion.drawer.pos, m.focus)
	}
	if !strings.Contains(plain(m)[1], "# holotable-comms") {
		t.Fatalf("the header does not show the picked channel: %q", plain(m)[1])
	}

	// A tap beside the drawer closes it and changes nothing else.
	clickOn(t, m, "≡")
	clickAt(m, 49, 20)
	if m.motion.drawer.pos != 0 || m.view.path != "m/dotfiles/holotable-comms" {
		t.Fatal("a tap beside the drawer did not just close it")
	}
}

// A phone thread is a sheet over the channel, a dimmed strip of which shows
// at its left; esc, a tap on ‹ or on the strip close it.
func TestPhoneThreadSheet(t *testing.T) {
	t.Parallel()
	m := seeded(t, 50, 30)
	for _, back := range []string{"esc", "tap ‹", "tap strip"} {
		press(m, "enter")
		rows := assertFrame(t, m, 50, 30)
		strip := m.stripW()
		if _, mainW, threadW := m.columns(); mainW != 50 || threadW != 50-strip || !m.threadOpen || m.focus != PaneThread {
			t.Fatalf("columns %d/%d, open %v", mainW, threadW, m.threadOpen)
		}
		if !strings.HasPrefix(string([]rune(rows[0])[strip:]), "│ ‹ #general · ") {
			t.Fatalf("no sheet header: %q", rows[0])
		}
		switch back {
		case "tap ‹":
			clickOn(t, m, "‹")
		case "tap strip":
			clickAt(m, 1, 15)
		default:
			press(m, back)
		}
		if m.threadOpen || m.focus != PaneMain || m.view.path != "general" {
			t.Fatalf("%s did not close the sheet", back)
		}
	}
}

// The mouse: a click selects a message, a click on the selected one opens
// its thread, the wheel moves the selection, hovering selects, and a click
// on a sidebar channel opens it.
func TestMouseSelectsScrollsAndOpens(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	_, mainW, _ := m.columns()
	if mainW == 0 {
		t.Fatal("no main pane")
	}
	press(m, "gg")
	if m.mainCur != 0 {
		t.Fatal("gg did not select the first message")
	}
	clickOn(t, m, "Reminder: label step")
	if m.mainCur != 1 || m.focus != PaneMain || m.threadOpen {
		t.Fatalf("a click selected row %d, focus %v", m.mainCur, m.focus)
	}
	clickOn(t, m, "Reminder: label step")
	if !m.threadOpen || m.focus != PaneThread {
		t.Fatal("a click on the selected message did not open its thread")
	}
	press(m, "esc")

	x, y := cellOf(t, m, "Reminder: label step")
	mouse(m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if m.mainCur != 2 {
		t.Fatalf("the wheel moved to row %d, want 2", m.mainCur)
	}
	mouse(m, tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelUp})
	if m.mainCur != 1 {
		t.Fatalf("the wheel moved back to row %d, want 1", m.mainCur)
	}

	mouse(m, tea.MouseMotionMsg{X: x, Y: y - 3})
	if m.mainCur != 0 {
		t.Fatalf("hovering the first message selected row %d", m.mainCur)
	}
	mouse(m, tea.MouseMotionMsg{X: x, Y: y})
	if m.mainCur != 1 {
		t.Fatalf("hovering the second message selected row %d", m.mainCur)
	}

	clickOn(t, m, "# bus-store")
	if m.view.path != "m/dotfiles/bus-store" || m.focus != PaneMain || !m.engaged {
		t.Fatalf("a click on a channel: view %q, focus %v", m.view.path, m.focus)
	}
}

// A click on a thread message selects it.
func TestMouseInTheThreadPane(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	press(m, "gg", "enter")
	if !m.threadOpen || len(m.thread) < 2 || m.threadCur != 0 {
		t.Fatalf("the first thread has %d messages, row %d selected", len(m.thread), m.threadCur)
	}
	_, y := cellOf(t, m, "Ack. Deploying captains")
	x := m.width - 10
	clickAt(m, x, y)
	if m.focus != PaneThread || m.threadCur == 0 {
		t.Fatalf("a click in the thread selected %d, focus %v", m.threadCur, m.focus)
	}
}

// Every narrow frame is exactly the terminal's size, through help, the
// jump list, the filter, the drawer, inbox and the tasks card.
func TestNarrowFramesKeepTheirSize(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{40, 20}, {50, 30}, {79, 24}} {
		m := seeded(t, size[0], size[1])
		for _, k := range []string{"?", "esc", "/", "esc", " ", "esc", "/", "esc", "gc", "j", "esc", "gi", "enter", "esc", "gt", "enter", "esc", "i", "esc"} {
			press(m, k)
			assertFrame(t, m, size[0], size[1])
		}
	}
}

// A phone starts in the conversation: the drawer shut, ≡ in the header.
func TestPhoneStartsInTheConversation(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	if err := SeedDemo(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	m := openIdle(t, s, DemoUser, 50, 30)
	frame := strings.Join(plain(m), "\n")
	if m.focus != PaneMain || m.drawerShown() != 0 || m.view.path != "general" ||
		!strings.Contains(plain(m)[1], "≡") || strings.Contains(frame, "Channels") {
		t.Fatalf("focus %v, drawer %d, view %q:\n%s", m.focus, m.drawerShown(), m.view.path, frame)
	}
}
