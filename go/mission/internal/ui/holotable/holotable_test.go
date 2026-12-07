package holotable

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

// seeded opens a temp store, seeds the demo through the port, and returns a
// model for the demo human at width x height.
func seeded(t *testing.T, w, h int) *Model {
	t.Helper()
	ctx := context.Background()
	s, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := SeedDemo(ctx, s); err != nil {
		t.Fatal(err)
	}
	m, err := New(ctx, s, DemoUser)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// press sends a key script. Words are named keys ("tab", "ctrl+h", "enter");
// a word of plain letters, such as "gg" or "jjk", is typed one key at a time.
func press(m *Model, script ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range script {
		for _, msg := range keyMsgs(k) {
			_, cmd = m.Update(msg)
		}
	}
	return cmd
}

func keyMsgs(k string) []tea.KeyPressMsg {
	named := map[string]tea.KeyPressMsg{
		"tab":       {Code: tea.KeyTab},
		"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
		"enter":     {Code: tea.KeyEnter},
		"esc":       {Code: tea.KeyEscape},
		"down":      {Code: tea.KeyDown},
		"up":        {Code: tea.KeyUp},
	}
	if msg, ok := named[k]; ok {
		return []tea.KeyPressMsg{msg}
	}
	if r, ok := strings.CutPrefix(k, "ctrl+"); ok {
		return []tea.KeyPressMsg{{Code: rune(r[0]), Mod: tea.ModCtrl}}
	}
	var msgs []tea.KeyPressMsg
	for _, r := range k {
		msgs = append(msgs, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return msgs
}

func plain(m *Model) []string { return strings.Split(ansi.Strip(m.Render()), "\n") }

// assertFrame checks the frame is exactly w by h with no row wider than w.
func assertFrame(t *testing.T, m *Model, w, h int) []string {
	t.Helper()
	out := m.Render()
	rows := strings.Split(out, "\n")
	if len(rows) != h {
		t.Fatalf("%dx%d: frame has %d rows", w, h, len(rows))
	}
	for i, row := range rows {
		if got := lg.Width(row); got != w {
			t.Fatalf("%dx%d: row %d is %d columns: %q", w, h, i+1, got, ansi.Strip(row))
		}
	}
	return strings.Split(ansi.Strip(out), "\n")
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestSeedDemoThroughThePort(t *testing.T) {
	m := seeded(t, 120, 40)
	ctx := context.Background()
	msgs, err := m.store.Read(ctx, bus.ReadFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) < 38 || len(msgs) > 45 {
		t.Fatalf("seeded %d messages, want about 40", len(msgs))
	}
	actors, _ := m.store.Actors(ctx)
	if len(actors) != len(DemoActors) {
		t.Fatalf("seeded %d actors, want %d", len(actors), len(DemoActors))
	}
	channels, _ := m.store.Channels(ctx, bus.ChannelFilter{})
	if len(channels) != len(DemoChannels) {
		t.Fatalf("seeded %d channels, want %d", len(channels), len(DemoChannels))
	}
	decisions, _ := m.store.Read(ctx, bus.ReadFilter{Labels: map[string]string{"kind": "decision"}})
	steps, _ := m.store.Read(ctx, bus.ReadFilter{LabelKeys: []string{"step"}})
	mentioned := 0
	replies := map[int64]int{}
	for _, msg := range msgs {
		if len(msg.Mentions) > 0 {
			mentioned++
		}
		if msg.Re != 0 {
			replies[msg.Re]++
		}
	}
	if len(decisions) < 3 || len(steps) < 10 || mentioned < 5 {
		t.Fatalf("labels and mentions too thin: %d decisions, %d step labels, %d mentions", len(decisions), len(steps), mentioned)
	}
	inRange := 0
	for _, n := range replies {
		if n >= 2 && n <= 5 {
			inRange++
		}
	}
	if inRange < 5 {
		t.Fatalf("only %d threads with 2-5 replies", inRange)
	}
}

func TestLayoutRegionsAndStatusBar(t *testing.T) {
	m := seeded(t, 120, 40)
	rows := assertFrame(t, m, 120, 40)
	top := rows[0]
	for _, want := range []string{"Holotable", "#general · 4 threads"} {
		if !strings.Contains(top, want) {
			t.Fatalf("top border %q lacks %q", top, want)
		}
	}
	frame := strings.Join(rows, "\n")
	for _, want := range []string{"Inbox", "Activity", "CHANNELS", "# general", "# commander", "m/dotfiles/", "# bus-store", "# holotable-comms"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("sidebar lacks %q:\n%s", want, frame)
		}
	}
	if !strings.Contains(frame, "Weekly: two missions active") {
		t.Fatalf("main pane lacks the newest #general thread:\n%s", frame)
	}
	composer := rows[len(rows)-3]
	if !strings.Contains(composer, "press i to write") {
		t.Fatalf("composer row missing above the bottom border: %q", composer)
	}
	status := rows[len(rows)-1]
	for _, want := range []string{"NORMAL", "#general", "as aviral", "? help"} {
		if !strings.Contains(status, want) {
			t.Fatalf("status bar %q lacks %q", status, want)
		}
	}
	if strings.Contains(frame, "Thread ·") {
		t.Fatal("thread pane is open before it is toggled")
	}
}

func TestInsertModeShowsInStatusBar(t *testing.T) {
	m := seeded(t, 100, 30)
	press(m, "i")
	rows := plain(m)
	if m.mode != ModeInsert || !strings.Contains(rows[len(rows)-1], "INSERT") {
		t.Fatalf("i did not enter insert mode: %q", rows[len(rows)-1])
	}
	press(m, "q", "j") // swallowed in insert mode
	if m.mode != ModeInsert {
		t.Fatal("a key left insert mode")
	}
	press(m, "esc")
	if rows := plain(m); m.mode != ModeNormal || !strings.Contains(rows[len(rows)-1], "NORMAL") {
		t.Fatal("esc did not return to normal mode")
	}
}

func TestThreadPaneToggle(t *testing.T) {
	m := seeded(t, 120, 40)
	press(m, "t")
	frame := strings.Join(assertFrame(t, m, 120, 40), "\n")
	if !m.threadOpen || !strings.Contains(frame, "Thread · 0 replies") {
		t.Fatalf("t did not open the thread pane:\n%s", frame)
	}
	press(m, "kk") // the labels reminder, with two replies
	frame = strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "Thread · 2 replies") || !strings.Contains(frame, "Same for holotable.") {
		t.Fatalf("thread pane does not follow the selection:\n%s", frame)
	}
	press(m, "t")
	if m.threadOpen || strings.Contains(strings.Join(plain(m), "\n"), "Thread ·") {
		t.Fatal("t did not close the thread pane")
	}
	press(m, "enter")
	if !m.threadOpen || m.focus != PaneThread {
		t.Fatal("enter on a message did not open and focus its thread")
	}
	if cmd := press(m, "q"); isQuit(cmd) || m.threadOpen || m.focus != PaneMain {
		t.Fatal("q did not step back from the thread pane")
	}
	if cmd := press(m, "q"); !isQuit(cmd) {
		t.Fatal("q with nothing open did not quit")
	}
}

func TestFocusMovement(t *testing.T) {
	m := seeded(t, 120, 40)
	steps := []struct {
		key  string
		want Pane
	}{
		{"tab", PaneSidebar}, // main -> sidebar wraps with two panes
		{"tab", PaneMain},
		{"shift+tab", PaneSidebar},
		{"ctrl+l", PaneMain},
		{"t", PaneMain},
		{"ctrl+l", PaneThread},
		{"tab", PaneSidebar},
		{"ctrl+h", PaneThread},
		{"shift+tab", PaneMain},
		{"ctrl+h", PaneSidebar},
	}
	for i, s := range steps {
		press(m, s.key)
		if m.focus != s.want {
			t.Fatalf("step %d (%s): focus %s, want %s", i+1, s.key, m.focus, s.want)
		}
		rows := plain(m)
		if !strings.Contains(rows[len(rows)-1], s.want.String()) {
			t.Fatalf("step %d: status bar %q does not name the focus", i+1, rows[len(rows)-1])
		}
	}
}

func TestMovementWithinPanes(t *testing.T) {
	m := seeded(t, 120, 40)
	if m.mainCur.pos != len(m.items)-1 {
		t.Fatal("main cursor does not start on the newest thread")
	}
	press(m, "gg")
	if m.mainCur.pos != 0 {
		t.Fatalf("gg: cursor %d", m.mainCur.pos)
	}
	press(m, "j")
	if m.mainCur.pos != 1 {
		t.Fatalf("j: cursor %d", m.mainCur.pos)
	}
	press(m, "G")
	if m.mainCur.pos != len(m.items)-1 {
		t.Fatalf("G: cursor %d", m.mainCur.pos)
	}
	press(m, "ctrl+u")
	if m.mainCur.pos != max(0, len(m.items)-1-m.halfPage()) {
		t.Fatalf("ctrl+u: cursor %d", m.mainCur.pos)
	}
	press(m, "ctrl+d")
	if m.mainCur.pos != len(m.items)-1 {
		t.Fatalf("ctrl+d: cursor %d", m.mainCur.pos)
	}

	// In the sidebar, moving selects and opens a view.
	press(m, "ctrl+h", "gg")
	if m.Location() != "inbox" {
		t.Fatalf("gg in the sidebar opened %s", m.Location())
	}
	press(m, "j")
	if m.Location() != "activity" {
		t.Fatalf("j in the sidebar opened %s", m.Location())
	}
	press(m, "G")
	if m.Location() != "#m/dotfiles/holotable-comms" {
		t.Fatalf("G in the sidebar opened %s", m.Location())
	}
	rows := plain(m)
	if !strings.Contains(rows[len(rows)-1], "#m/dotfiles/holotable-comms") {
		t.Fatalf("status bar does not show the channel: %q", rows[len(rows)-1])
	}
	press(m, "enter", "gg", "j", "enter") // the frame sketch: four replies
	if m.focus != PaneThread || len(m.thread) != 5 {
		t.Fatalf("opening the first holotable-comms thread: focus %s, %d messages", m.focus, len(m.thread))
	}
	press(m, "G")
	if m.threadCur.pos != 4 {
		t.Fatalf("G in the thread pane: cursor %d", m.threadCur.pos)
	}
}

func TestHelpOverlayListsEveryBinding(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}} {
		m := seeded(t, size[0], size[1])
		press(m, "?")
		rows := assertFrame(t, m, size[0], size[1])
		frame := strings.Join(rows, "\n")
		for _, b := range Keymap {
			if !strings.Contains(frame, b.KeyLabel()) || !strings.Contains(frame, b.Desc) {
				t.Fatalf("%dx%d: help lacks %q %q:\n%s", size[0], size[1], b.KeyLabel(), b.Desc, frame)
			}
		}
		for _, g := range keyGroups() {
			if !strings.Contains(frame, g) {
				t.Fatalf("help lacks group %s", g)
			}
		}
		press(m, "j", "tab") // swallowed while help is open
		if m.focus != PaneMain || !m.help {
			t.Fatal("keys acted behind the help overlay")
		}
		press(m, "?")
		if m.help || strings.Contains(strings.Join(plain(m), "\n"), "close this help") {
			t.Fatal("? did not close the help overlay")
		}
		press(m, "?", "esc")
		if m.help {
			t.Fatal("esc did not close the help overlay")
		}
	}
}

func TestEveryBindingIsReachable(t *testing.T) {
	for _, b := range Keymap {
		for _, k := range b.Keys {
			pending := ""
			var act action
			for _, msg := range keyMsgs(k) {
				act, pending = resolve(pending, msg.String())
			}
			if act != b.action {
				t.Fatalf("key %q resolves to %d, want %d (%s)", k, act, b.action, b.Desc)
			}
		}
	}
}

func TestResizeTo80x24(t *testing.T) {
	m := seeded(t, 160, 50)
	press(m, "t")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for _, script := range [][]string{nil, {"t"}, {"ctrl+h"}, {"G"}, {"t", "enter"}, {"i"}} {
		press(m, script...)
		rows := assertFrame(t, m, 80, 24)
		if !strings.HasPrefix(rows[0], "╭") || !strings.HasPrefix(rows[22], "╰") {
			t.Fatalf("80x24 %v: frame borders broken:\n%s", script, strings.Join(rows, "\n"))
		}
		if !strings.Contains(rows[23], "as aviral") || !strings.Contains(rows[23], "? help") {
			t.Fatalf("80x24 %v: status bar clipped: %q", script, rows[23])
		}
	}
	// A terminal below the floor gets a message, still inside the frame.
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	assertFrame(t, m, 30, 8)
}

// TestPrintFrames writes the frames to the test log for a human to look at:
// go test -run PrintFrames -v.
func TestPrintFrames(t *testing.T) {
	if os.Getenv("HOLOTABLE_PRINT") == "" {
		t.Skip("set HOLOTABLE_PRINT=1 to print frames")
	}
	m := seeded(t, 80, 24)
	t.Log("\n" + strings.Join(plain(m), "\n"))
	press(m, "t")
	t.Log("\n" + strings.Join(plain(m), "\n"))
	press(m, "?")
	t.Log("\n" + strings.Join(plain(m), "\n"))
}
