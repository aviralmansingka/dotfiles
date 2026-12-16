package holotable

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ui/frametest"
)

func typing(m *Model, thread int64) {
	channel := m.view.path
	if thread != 0 {
		channel = m.threadChannel(thread)
	}
	m.Update(typersMsg{typers: []bus.Typer{{Actor: "aviral/captain-x", Channel: channel, Thread: thread, Until: now().Add(time.Hour)}}})
}

func draftLines(m *Model, n int) {
	for i := range n {
		if i > 0 {
			press(m, "alt+enter")
		}
		press(m, fmt.Sprintf("line%d", i+1))
	}
}

func openSheet(t *testing.T, m *Model) {
	t.Helper()
	press(m, "G")
	for range 40 {
		if replies(m, m.selectedID()) > 0 {
			break
		}
		press(m, "k")
	}
	press(m, "enter")
	if !m.threadOpen {
		t.Fatal("no thread opened")
	}
}

func replies(m *Model, id int64) int {
	for _, it := range m.items {
		if it.msg.ID == id {
			return it.replies
		}
	}
	return 0
}

func TestPhoneFramesLineUp(t *testing.T) {
	t.Parallel()
	states := map[string]func(*testing.T, *Model){
		"start":  func(*testing.T, *Model) {},
		"drawer": func(_ *testing.T, m *Model) { press(m, "ctrl+b") },
		"actions": func(_ *testing.T, m *Model) {
			press(m, "G")
			m.openActions()
		},
		"reactions": func(_ *testing.T, m *Model) {
			press(m, "G")
			m.openReactions()
		},
		"hearted": func(_ *testing.T, m *Model) {
			press(m, "G")
			drain(m, m.react(m.selectedID(), "heart", false)())
		},
		"typing":       func(_ *testing.T, m *Model) { typing(m, 0) },
		"sheet":        openSheet,
		"sheet typing": func(t *testing.T, m *Model) { openSheet(t, m); typing(m, m.threadRoot()) },
		"sheet drawer": func(t *testing.T, m *Model) { openSheet(t, m); press(m, "ctrl+b") },
	}
	for rows := 1; rows <= phoneDraftRows+1; rows++ {
		states[fmt.Sprintf("composer %d", rows)] = func(_ *testing.T, m *Model) { press(m, "i"); draftLines(m, rows) }
		states[fmt.Sprintf("composer %d typing", rows)] = func(_ *testing.T, m *Model) { typing(m, 0); press(m, "i"); draftLines(m, rows) }
		states[fmt.Sprintf("sheet reply %d", rows)] = func(t *testing.T, m *Model) {
			openSheet(t, m)
			typing(m, m.threadRoot())
			press(m, "i")
			draftLines(m, rows)
		}
	}
	for _, size := range [][2]int{{40, 20}, {48, 28}, {50, 30}, {52, 30}, {59, 24}, {60, 24}, {80, 24}} {
		w, h := size[0], size[1]
		for name, state := range states {
			t.Run(fmt.Sprintf("%dx%d %s", w, h, name), func(t *testing.T) {
				t.Parallel()
				m := seeded(t, w, h)
				state(t, m)
				frame := assertFrame(t, m, w, h)
				if all := strings.Join(frame, "\n"); strings.ContainsRune(all, '\uFE0F') {
					t.Errorf("a variation selector, which terminals size differently:\n%s", all)
				}
				for _, b := range frametest.BorderBreaks(strings.Join(frame, "\n")) {
					t.Errorf("%s\n%s", b, strings.Join(frame, "\n"))
				}
			})
		}
	}
}
