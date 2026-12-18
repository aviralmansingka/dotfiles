package holotable

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func longThread(t *testing.T, w, h, replies int) *Model {
	t.Helper()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-x", Text: "pinned root message"})
	for i := 1; i <= replies; i++ {
		post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper-1", Text: fmt.Sprintf("reply number %02d", i)})
	}
	m := open(t, s, "aviral", w, h)
	if m.drawer() {
		press(m, "G", "enter")
	} else {
		press(m, "enter", "G", "enter")
	}
	if !m.threadOpen || len(m.thread) != replies+1 {
		t.Fatalf("the thread did not open: %d messages", len(m.thread))
	}
	return m
}

func TestThreadSheetFrames(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{40, 20}, {59, 30}, {60, 24}} {
		w, h := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) {
			m := longThread(t, w, h, 30)
			if !m.sheet() {
				t.Fatal("no sheet")
			}
			strip := m.stripW()
			if strip < 3 || w-strip < w*85/100 {
				t.Fatalf("strip %d of %d columns", strip, w)
			}
			seen := map[string]bool{}
			for _, keys := range [][]string{{"gg"}, {"j"}, {"G"}, {"k", "k", "k"}, {"gg"}} {
				press(m, keys...)
				rows := assertFrame(t, m, w, h)
				sheet := func(y int) string { return string([]rune(rows[y])[strip:]) }
				if !strings.HasPrefix(sheet(0), "│ ‹ #general · 30 replies") {
					t.Fatalf("%v: header %q", keys, rows[0])
				}
				if !strings.Contains(sheet(1)+sheet(2), "pinned root message") {
					t.Fatalf("%v: the root is not pinned under the header:\n%s", keys, strings.Join(rows, "\n"))
				}
				if !strings.Contains(sheet(h-2), "Reply…") || !strings.Contains(sheet(h-1), "╰") {
					t.Fatalf("%v: the composer is not pinned at the bottom:\n%s", keys, strings.Join(rows, "\n"))
				}
				for _, row := range rows {
					if i := strings.Index(row, "reply number "); i >= 0 {
						seen[row[i:i+15]] = true
					}
				}
				dim := m.pal.fg(m.pal.faint)
				for y, row := range strings.Split(m.Render(), "\n") {
					cut := ansi.Cut(row, 0, strip)
					if strings.ContainsAny(ansi.Strip(cut), pillCapLeft+pillCapRight+tagEndLeft+tagEndRight) {
						t.Fatalf("%v: row %d's strip shows a pill fragment: %q", keys, y, ansi.Strip(cut))
					}
					if !strings.HasPrefix(row, dim.Render(strings.Map(pillEndRune, ansi.Strip(cut)))) {
						t.Fatalf("%v: row %d's strip is not dimmed: %q", keys, y, cut)
					}
					if ansi.Strip(cut) == strings.Repeat(" ", strip) && y < 5 {
						t.Fatalf("%v: row %d's strip shows no channel", keys, y)
					}
				}
			}
			if !seen["reply number 01"] || !seen["reply number 30"] {
				t.Fatalf("scrolling did not reach both ends: %v", seen)
			}
		})
	}
}

func TestThreadBesideTheListOnNarrowTerminals(t *testing.T) {
	t.Parallel()
	m := longThread(t, 72, 30, 5)
	if m.sheet() {
		t.Fatal("a 72-column thread is a sheet")
	}
	rows := assertFrame(t, m, 72, 30)
	if strings.Contains(strings.Join(rows, "\n"), "‹") || !strings.Contains(strings.Join(rows, "\n"), "q close") {
		t.Fatalf("the thread beside the list is not a flyout:\n%s", strings.Join(rows, "\n"))
	}
}

func TestPhoneTaskCardIsASheet(t *testing.T) {
	m, _, _ := tasksAt(t, 50, 30)
	press(m, "enter")
	rows := assertFrame(t, m, 50, 30)
	strip := m.stripW()
	if !m.threadOpen || !strings.HasPrefix(string([]rune(rows[0])[strip:]), "│ ‹ task") {
		t.Fatalf("the card is not a sheet:\n%s", strings.Join(rows, "\n"))
	}
	clickAt(m, 0, 12)
	if m.threadOpen || m.focus != PaneMain {
		t.Fatal("a tap on the strip did not close the card")
	}
	press(m, "enter")
	clickOn(t, m, "‹")
	if m.threadOpen {
		t.Fatal("a tap on ‹ did not close the card")
	}
	press(m, "enter", "esc")
	if m.threadOpen {
		t.Fatal("esc did not close the card")
	}
}
