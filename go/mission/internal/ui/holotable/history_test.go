package holotable

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

// C01 visual 6: ctrl+o walks back through the places left: a thread
// opened, the tasks view, a task card, o into the step's thread. Each place
// comes back with its selection.
func TestCtrlOWalksBack(t *testing.T) {
	m, _, _ := tasksAt(t, 160, 45)
	m.history = nil // tasksAt's own gt
	press(m, "gi")
	if m.view.kind != entryInbox || len(m.history) != 1 || m.history[0].view.kind != entryTasks {
		t.Fatalf("gi did not record the tasks view: %+v", m.history)
	}
	press(m, "ctrl+o")
	if m.view.kind != entryTasks || len(m.history) != 0 {
		t.Fatalf("ctrl+o did not go back to tasks: %s, %d", m.Location(), len(m.history))
	}

	// #general: a thread opened, then the tasks view, a card, and o.
	press(m, "ctrl+h", "gg")
	for m.side[m.sideCur].label != "# general" {
		press(m, "j")
	}
	press(m, "enter", "G", "k", "k")
	root := m.items[m.mainCur].msg.ID
	press(m, "enter") // the thread
	if !m.threadOpen || m.threadID != root {
		t.Fatal("setup: the thread did not open")
	}
	press(m, "j")
	reply := m.thread[m.threadCur].ID
	press(m, "gt")
	selectTask(t, m, "dotfiles/bus-store/S03")
	press(m, "enter") // the card
	press(m, "o")     // the step's thread
	if m.view.kind != entryChannel || m.view.path != "m/dotfiles/bus-store" || !m.threadOpen {
		t.Fatalf("o did not open the step's thread: %s", m.Location())
	}

	steps := []struct {
		what  string
		check func() bool
	}{
		{"the card", func() bool {
			return m.view.kind == entryTasks && m.threadOpen && m.detail.id == "dotfiles/bus-store/S03" && m.taskSel == "dotfiles/bus-store/S03"
		}},
		{"tasks, no card", func() bool {
			return m.view.kind == entryTasks && !m.threadOpen && m.taskSel == "dotfiles/bus-store/S03"
		}},
		{"the thread, its reply selected", func() bool {
			return m.view.path == "general" && m.threadOpen && m.threadID == root && m.thread[m.threadCur].ID == reply && m.focus == PaneThread
		}},
		{"#general, its root selected", func() bool {
			return m.view.path == "general" && !m.threadOpen && m.items[m.mainCur].msg.ID == root
		}},
	}
	for _, s := range steps {
		press(m, "ctrl+o")
		if !s.check() {
			t.Fatalf("ctrl+o to %s: at %s (thread %v, card %q, focus %s)\n%s", s.what, m.Location(), m.threadOpen, m.detail.id, m.focus, strings.Join(plain(m), "\n"))
		}
	}
	// Going back does not record: there is no forward.
	n := len(m.history)
	press(m, "ctrl+o")
	if len(m.history) > n {
		t.Fatal("going back recorded a place")
	}
	for range 10 {
		press(m, "ctrl+o")
	}
	if !strings.Contains(strings.Join(plain(m), "\n"), "no earlier place") {
		t.Fatal("an empty history says nothing")
	}
	// The help lists ctrl+o and says why there is no forward key.
	if b := binding(actHistoryBack); b.Help().Key != "ctrl+o" || !strings.Contains(b.Help().Desc, "ctrl+i is tab") {
		t.Fatalf("keymap: %+v", b.Help())
	}
}

// ctrl+o restores the main pane's scroll where it is still valid.
func TestCtrlORestoresScroll(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	manyRoots(t, s, 30)
	m := open(t, s, "aviral", 100, 24)
	selectSide(t, m, "# ops")
	press(m, "enter", "G", "kkk")
	cur, at := m.mainCur, m.mainSelAt
	if m.mainVP.YOffset() == 0 {
		t.Fatal("setup: the list did not scroll")
	}
	// The selected root comes back to the same screen row, though the New
	// divider above it is gone now that #ops is read.
	press(m, "gi", "ctrl+o")
	if m.view.path != "ops" || m.mainCur != cur || m.mainSelAt != at {
		t.Fatalf("back in #ops at %d, %d rows down, want %d, %d rows down", m.mainCur, m.mainSelAt, cur, at)
	}
	press(m, "gg")
	if m.mainVP.YOffset() != 0 || m.mainSelAt != 0 {
		t.Fatal("a restored scroll stuck")
	}
}

// ctrl+o counts as opening only when the place was open when it was left: a
// preview comes back a preview and marks nothing; an opened channel marks.
func TestCtrlOKeepsTheReadingRules(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	g := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "unread in general"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "unread in ops"})
	m := openIdle(t, s, "aviral", 120, 30) // the #general preview
	press(m, "gi")                         // leaves the preview
	if len(m.history) != 1 || m.history[0].engaged {
		t.Fatalf("the preview was not recorded as a preview: %+v", m.history)
	}
	press(m, "ctrl+o")
	if m.view.path != "general" || m.engaged || m.focus != PaneSidebar {
		t.Fatalf("back to the preview: %s engaged %v focus %s", m.Location(), m.engaged, m.focus)
	}
	if readPosition(t, s, "aviral", "general") != 0 || channelUnread(t, s, "aviral", "general") != 1 {
		t.Fatal("going back to a preview marked it read")
	}
	// Open #general, hover two channels down the sidebar, and go back: one
	// place for the hovers, and #general comes back open, so it marks.
	press(m, "enter")
	if readPosition(t, s, "aviral", "general") != g.ID {
		t.Fatal("setup: enter did not open #general")
	}
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain", Text: "later"})
	press(m, "ctrl+h", "k", "k")
	if m.view.path == "general" || m.engaged {
		t.Fatalf("setup: the cursor did not preview another view: %s", m.Location())
	}
	if len(m.history) != 1 || m.history[0].view.path != "general" || !m.history[0].engaged {
		t.Fatalf("hovers recorded %d places: %+v", len(m.history), m.history)
	}
	press(m, "ctrl+o")
	if m.view.path != "general" || !m.engaged {
		t.Fatalf("back to #general: %s engaged %v", m.Location(), m.engaged)
	}
}

// The history keeps the latest historyMost places and skips a place equal to
// the one on top.
func TestHistoryIsCappedAndSkipsDuplicates(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 30)
	m.history = nil
	for i := range historyMost + 20 {
		m.remember(place{ok: true, engaged: true, view: view{kind: entryChannel, path: "c" + string(rune('a'+i%26)) + strings.Repeat("x", i)}})
	}
	if len(m.history) != historyMost || m.history[0].view.path != "c"+string(rune('a'+20%26))+strings.Repeat("x", 20) {
		t.Fatalf("history holds %d, oldest %q", len(m.history), m.history[0].view.path)
	}
	top := m.history[len(m.history)-1]
	top.mainAt = 7
	m.remember(top)
	if len(m.history) != historyMost || m.history[len(m.history)-1].mainAt != 7 {
		t.Fatal("a consecutive duplicate was pushed, or its latest scroll dropped")
	}
	// The place on screen is never pushed onto itself.
	before := len(m.history)
	m.remember(m.here())
	if len(m.history) != before {
		t.Fatal("the current place was recorded")
	}
}
