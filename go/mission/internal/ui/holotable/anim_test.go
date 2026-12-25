package holotable

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// moving turns motion on for m and counts the frame ticks it schedules;
// frames deliver them by hand.
func moving(m *Model) *int {
	ticks := 0
	m.motion.off = false
	m.tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { ticks++; return nil }
	return &ticks
}

// frames delivers frame ticks until none is pending, calling each after
// every frame, and returns how many it delivered.
func frames(t *testing.T, m *Model, each func()) int {
	t.Helper()
	n := 0
	for m.motion.ticking {
		if n++; n > 120 {
			t.Fatal("the animation never settled")
		}
		m.Update(frameMsg{})
		if each != nil {
			each()
		}
	}
	return n
}

var timeOfDay = regexp.MustCompile(`[0-2][0-9]:[0-5][0-9]`)

// settles checks that the last frame scheduled no tick, so an idle frame
// costs nothing, and that the animated frame matches the reduced-motion one.
func settles(t *testing.T, m, still *Model, ticks *int) {
	t.Helper()
	before := *ticks
	m.Update(frameMsg{})
	if *ticks != before || m.motion.ticking || m.motion.moving() {
		t.Fatal("a tick was scheduled once everything settled")
	}
	if got, want := timeOfDay.ReplaceAllString(m.Render(), "00:00"), timeOfDay.ReplaceAllString(still.Render(), "00:00"); got != want {
		t.Fatalf("the settled frame differs from the reduced-motion one:\n%s\n----\n%s", got, want)
	}
}

// whole checks that a frame mid-animation is still the terminal's size.
func whole(t *testing.T, m *Model) {
	t.Helper()
	rows := strings.Split(m.Render(), "\n")
	if len(rows) != m.height {
		t.Fatalf("the frame has %d rows, not %d", len(rows), m.height)
	}
	for i, row := range rows {
		if w := lg.Width(row); w != m.width {
			t.Fatalf("row %d is %d columns: %q", i+1, w, ansi.Strip(row))
		}
	}
}

// The drawer slides in and out over several frames, every frame lays out
// whole, a click lands where the drawer is drawn mid-slide, and the last
// frame is the reduced-motion frame.
func TestDrawerSlides(t *testing.T) {
	t.Parallel()
	m, still := seeded(t, 50, 30), seeded(t, 50, 30)
	ticks := moving(m)
	for _, k := range []string{"ctrl+b", "esc"} {
		press(m, k)
		press(still, k)
		if *ticks == 0 {
			t.Fatalf("%s scheduled no frame", k)
		}
		var widths []int
		frames(t, m, func() {
			whole(t, m)
			dw := m.drawerShown()
			widths = append(widths, dw)
			if dw > 2 && dw < m.sidePaneW() {
				if h := m.hitAt(dw-2, 10); h.zone != zoneSide {
					t.Fatalf("x %d inside the %d-column drawer hit %v", dw-2, dw, h.zone)
				}
				if h := m.hitAt(dw, 10); h.zone != zoneScrim {
					t.Fatalf("x %d beside the %d-column drawer hit %v", dw, dw, h.zone)
				}
			}
		})
		mid := 0
		for _, w := range widths {
			if w > 0 && w < m.sidePaneW() {
				mid++
			}
		}
		if mid < 3 {
			t.Fatalf("%s: too few intermediate drawer widths: %v", k, widths)
		}
		settles(t, m, still, ticks)
	}
}

// The wide thread flyout eases open from nothing to its width and back.
func TestThreadFlyoutEases(t *testing.T) {
	t.Parallel()
	m, still := seeded(t, 160, 45), seeded(t, 160, 45)
	ticks := moving(m)
	press(m, "enter")
	press(still, "enter")
	if _, _, tw := m.columns(); tw != 0 || m.focus != PaneThread {
		t.Fatalf("the flyout jumped open (%d columns) or lost the focus (%v)", tw, m.focus)
	}
	_, _, target := still.columns()
	var widths []int
	frames(t, m, func() {
		whole(t, m)
		side, mainW, tw := m.columns()
		widths = append(widths, tw)
		if tw > 4 {
			if h := m.hitAt(side+mainW+3, 10); h.zone != zoneThread {
				t.Fatalf("inside the %d-column flyout hit %v", tw, h.zone)
			}
		}
	})
	if len(widths) < 4 || widths[1] <= 0 || widths[1] >= target {
		t.Fatalf("the flyout did not ease to %d: %v", target, widths)
	}
	settles(t, m, still, ticks)
	press(m, "q")
	press(still, "q")
	if n := frames(t, m, nil); n < 4 {
		t.Fatalf("the flyout closed in %d frames", n)
	}
	settles(t, m, still, ticks)
}

// On a phone the thread sheet slides in over the conversation from the
// right, and taps land on what each frame draws: the sheet, or the dimmed
// strip that closes it.
func TestPhoneThreadSlidesIn(t *testing.T) {
	t.Parallel()
	m, still := seeded(t, 50, 30), seeded(t, 50, 30)
	ticks := moving(m)
	press(m, "enter")
	press(still, "enter")
	var widths []int
	frames(t, m, func() {
		whole(t, m)
		tw := m.width - m.mainDrawn()
		widths = append(widths, tw)
		if tw > 2 && tw < m.width {
			if h := m.hitAt(m.width-tw+1, 10); h.zone != zoneThread {
				t.Fatalf("inside the %d sliding columns hit %v", tw, h.zone)
			}
			if h := m.hitAt(m.width-tw-1, 10); h.zone != zoneStrip {
				t.Fatalf("beside the %d sliding columns hit %v", tw, h.zone)
			}
		}
	})
	if widths[0] <= 0 || widths[0] >= 45 || widths[len(widths)-1] != 50-m.stripW() {
		t.Fatalf("the sheet did not slide in: %v", widths)
	}
	if !strings.HasPrefix(string([]rune(plain(m)[0])[m.stripW():]), "│ ‹ #general") {
		t.Fatalf("the sheet has no ‹ header: %q", plain(m)[0])
	}
	settles(t, m, still, ticks)

	press(m, "q")
	press(still, "q")
	widths = nil
	frames(t, m, func() {
		whole(t, m)
		tw := m.width - m.mainDrawn()
		widths = append(widths, tw)
		if tw > 2 && tw < m.width-m.stripW() {
			if h := m.hitAt(m.width-tw-1, 10); h.zone != zoneMain {
				t.Fatalf("beside the %d closing columns hit %v", tw, h.zone)
			}
		}
	})
	if len(widths) < 4 || widths[len(widths)-1] != 0 {
		t.Fatalf("the sheet did not slide out: %v", widths)
	}
	settles(t, m, still, ticks)

	x, y := cellOf(t, m, "Reminder: label step")
	clickAt(m, x, y)
	clickAt(m, x, y)
	frames(t, m, func() { whole(t, m) })
	if !m.threadOpen || m.mainDrawn() != m.stripW() {
		t.Fatal("two taps did not open the sheet again")
	}
}

// A long message unfolds over a few frames when selected, and folds again.
func TestLongMessageUnfolds(t *testing.T) {
	t.Parallel()
	build := func() *Model {
		s := tempStore(t)
		post(t, s, bus.PostInput{Channel: "general", Author: "aviral/trooper-1", Text: "first"})
		var rows []string
		for i := 1; i <= 20; i++ {
			rows = append(rows, fmt.Sprintf("row %02d", i))
		}
		post(t, s, bus.PostInput{Channel: "general", Author: "aviral/captain-x", Text: strings.Join(rows, "\n")})
		post(t, s, bus.PostInput{Channel: "general", Author: "aviral/trooper-1", Text: "last"})
		m := open(t, s, "aviral", 120, 40)
		selectSide(t, m, "# general")
		press(m, "enter", "G")
		return m
	}
	m, still := build(), build()
	ticks := moving(m)
	for _, k := range []string{"k", "j"} {
		press(m, k)
		press(still, k)
		var shown []int
		frames(t, m, func() {
			n := 0
			for i := 1; i <= 20; i++ {
				if strings.Contains(mainColumn(m), fmt.Sprintf("row %02d", i)) {
					n++
				}
			}
			shown = append(shown, n)
		})
		mid := 0
		for _, n := range shown {
			if n > collapseRows && n < 20 {
				mid++
			}
		}
		if mid < 2 {
			t.Fatalf("%s: the rows did not unfold gradually: %v", k, shown)
		}
		settles(t, m, still, ticks)
	}
}

// MISSION_HOLOTABLE_MOTION=off, or "animations": false in the state file,
// makes every transition land in the frame that asks for it.
func TestReducedMotion(t *testing.T) {
	t.Run("env", func(t *testing.T) {
		t.Setenv(MotionEnv, "off")
		m := seeded(t, 50, 30)
		ticks := moving(m)
		m.motion = newMotion()
		press(m, "ctrl+b")
		if *ticks != 0 || m.drawerShown() != m.sidePaneW() {
			t.Fatalf("the drawer animated with motion off: %d ticks, %d columns", *ticks, m.drawerShown())
		}
	})
	t.Run("state", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "holotable.json")
		data, _ := json.Marshal(map[string]any{"version": 1, "actors": map[string]any{DemoUser: map[string]any{"animations": false}}})
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv(StateEnv, path)
		m := seeded(t, 160, 45)
		ticks := moving(m)
		drain(m, m.loadState())
		press(m, "enter")
		if _, _, tw := m.columns(); *ticks != 0 || tw == 0 {
			t.Fatalf("the flyout animated with animations false: %d ticks, %d columns", *ticks, tw)
		}
	})
}

// Once a closing drawer uncovers ≡, a tap on it opens the drawer again.
func TestBurgerTapWhileDrawerCloses(t *testing.T) {
	t.Parallel()
	m := seeded(t, 50, 30)
	moving(m)
	press(m, "ctrl+b")
	frames(t, m, nil)
	press(m, "esc")
	for m.drawerShown() > 2 {
		m.Update(frameMsg{})
	}
	if m.drawerShown() == 0 {
		t.Fatal("the drawer shut without a frame that shows ≡ beside it")
	}
	x := m.drawerShown() + 2
	if h := m.hitAt(x, 1); h.zone != zoneBurger {
		t.Fatalf("≡ beside a %d-column drawer hit %v", m.drawerShown(), h.zone)
	}
	clickAt(m, x, 1)
	frames(t, m, nil)
	if m.focus != PaneSidebar || m.drawerShown() != m.sidePaneW() {
		t.Fatalf("the tap did not reopen the drawer: focus %v, %d columns", m.focus, m.drawerShown())
	}
}
