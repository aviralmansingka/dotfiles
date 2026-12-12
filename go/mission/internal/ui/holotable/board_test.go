package holotable

import (
	"context"
	"image/color"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

// pinNow fixes the clock the views read until the test ends.
func pinNow(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

// boardAt opens the seeded demo, with the demo task source as of base and
// the clock pinned there, in the Board.
func boardAt(t *testing.T, w, h int) (*Model, *DemoBoard, time.Time) {
	t.Helper()
	s := tempStore(t)
	ctx := context.Background()
	if err := SeedDemo(ctx, s); err != nil {
		t.Fatal(err)
	}
	threads, err := demoThreads(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().Truncate(time.Second)
	pinNow(t, base)
	src := NewDemoBoard(base, threads)
	m := open(t, s, DemoUser, w, h, WithBoard(src))
	press(m, "gb")
	if m.Location() != "board" || !m.boardLoaded {
		t.Fatalf("gb opened %s (loaded %v)", m.Location(), m.boardLoaded)
	}
	return m, src, base
}

func rowIDs(m *Model) []string {
	var ids []string
	for _, t := range m.boardRows {
		ids = append(ids, missionOf(t.ID)+"/"+t.Step)
	}
	return ids
}

// selectStep moves the list cursor onto the task with full id id.
func selectStep(t *testing.T, m *Model, id string) {
	t.Helper()
	press(m, "gg")
	for range m.boardRows {
		if m.boardRows[m.mainCur].ID == id {
			return
		}
		press(m, "j")
	}
	t.Fatalf("no row %s in %v", id, rowIDs(m))
}

func TestBoardShowsAllStates(t *testing.T) {
	m, _, base := boardAt(t, 160, 45)
	if len(m.boardRows) != 12 {
		t.Fatalf("rows: %v", rowIDs(m))
	}
	row := rowOf(t, m, "S03 Composer")
	if !strings.Contains(row, "○ ready") || !strings.Contains(row, "lease ran out") {
		t.Fatalf("lapsed row: %q", row)
	}
	pinNow(t, base.Add(9*time.Minute+33*time.Second))
	m.Update(boardTickMsg{})
	if row := rowOf(t, m, "S03 CLI verbs"); !strings.Contains(row, "○ ready") || !strings.Contains(row, "lease ran out") {
		t.Fatalf("after the lapse: %q", row)
	}
}

// rowOf is the plain frame row that contains text.
func rowOf(t *testing.T, m *Model, text string) string {
	t.Helper()
	for _, r := range plain(m) {
		if strings.Contains(r, text) {
			return r
		}
	}
	t.Fatalf("no row with %q:\n%s", text, strings.Join(plain(m), "\n"))
	return ""
}

func TestBoardFilterChips(t *testing.T) {
	m, _, _ := boardAt(t, 160, 45)
	press(m, "/")
	if m.mode != ModeFilter || !strings.Contains(statusRow(m), "FILTER") {
		t.Fatalf("/ did not open the filter: %q", statusRow(m))
	}
	press(m, "channel:bus-store", "enter")
	if m.mode != ModeNormal || !slices.Equal(rowIDs(m), []string{"bus-store/S01", "bus-store/S02", "bus-store/S03", "bus-store/S04"}) {
		t.Fatalf("channel chip: mode %s rows %v", m.mode, rowIDs(m))
	}
	if m.boardSel != "dotfiles/bus-store/S01" {
		t.Fatalf("a new filter selects its first row, not %s", m.boardSel)
	}
	head := plain(m)[3] // under the header box's divider
	if !strings.Contains(head, "in #bus-store ×") {
		t.Fatalf("the chip is not in the header: %q", head)
	}
	// A prefix with a trailing / and the full path match too.
	press(m, "/", "channel:m/dotfiles/", "enter")
	if len(m.boardRows) != 12 || len(m.boardChips) != 1 {
		t.Fatalf("prefix chip: %d rows, %d chips", len(m.boardRows), len(m.boardChips))
	}
	press(m, "/", "channel:m/dotfiles/bus-store label:area=cli", "enter")
	if !slices.Equal(rowIDs(m), []string{"bus-store/S03", "bus-store/S04"}) {
		t.Fatalf("channel and label: %v", rowIDs(m))
	}
	if !strings.Contains(strings.Join(plain(m), "\n"), "area=cli ×") {
		t.Fatal("no label chip")
	}
	press(m, "/", "owner:aviral for:captain-ledger-to-bus", "enter")
	if len(m.boardChips) != 4 || len(m.boardRows) != 0 || !strings.Contains(strings.Join(plain(m), "\n"), "no steps match") {
		t.Fatalf("four chips: %v rows %v", m.boardChips, rowIDs(m))
	}
	for _, want := range []string{"owner aviral ×", "for captain-ledger-to-bus ×"} {
		if !strings.Contains(strings.Join(plain(m), "\n"), want) {
			t.Fatalf("no chip %q", want)
		}
	}
	press(m, "backspace")
	if len(m.boardChips) != 3 || !slices.Equal(rowIDs(m), []string{"bus-store/S03", "bus-store/S04"}) {
		t.Fatalf("backspace: chips %v rows %v", m.boardChips, rowIDs(m))
	}
	press(m, "backspace", "backspace")
	if len(m.boardChips) != 1 || len(m.boardRows) != 4 {
		t.Fatalf("backspace: chips %v rows %v", m.boardChips, rowIDs(m))
	}
	press(m, "backspace")
	if len(m.boardChips) != 0 || len(m.boardRows) != 12 {
		t.Fatalf("all chips removed: %v rows %v", m.boardChips, rowIDs(m))
	}
	// A label with alternatives; an unknown token changes nothing.
	press(m, "/", "label:area=cli|store", "enter")
	if !slices.Equal(rowIDs(m), []string{"bus-store/S01", "bus-store/S02", "bus-store/S03", "bus-store/S04"}) ||
		!strings.Contains(strings.Join(plain(m), "\n"), "area=cli or store ×") {
		t.Fatalf("label alternatives: %v", rowIDs(m))
	}
	press(m, "/", "mission:bus-store", "enter")
	if len(m.boardChips) != 1 || !strings.Contains(statusRow(m), "filter by channel: label: owner: for:") {
		t.Fatalf("unknown token: chips %v status %q", m.boardChips, statusRow(m))
	}
	// esc leaves the input without filtering.
	press(m, "/", "owner:nobody", "esc")
	if m.mode != ModeNormal || len(m.boardChips) != 1 {
		t.Fatalf("esc: mode %s chips %v", m.mode, m.boardChips)
	}
	// No rows on open with no filter at all says board's words.
	press(m, "backspace", "/", "channel:nowhere", "enter")
	if !strings.Contains(strings.Join(plain(m), "\n"), "no steps match") {
		t.Fatal("no empty state")
	}
}

func TestBoardEmptyStates(t *testing.T) {
	s := tempStore(t)
	empty := &DemoBoard{events: map[string][]BoardEvent{}, version: 1, changed: make(chan struct{})}
	m := open(t, s, DemoUser, 120, 30, WithBoard(empty))
	press(m, "gb")
	if !strings.Contains(strings.Join(plain(m), "\n"), "no steps") {
		t.Fatalf("no steps:\n%s", strings.Join(plain(m), "\n"))
	}
	m2 := open(t, tempStore(t), DemoUser, 120, 30)
	press(m2, "gb")
	if !strings.Contains(strings.Join(plain(m2), "\n"), "no Board source") {
		t.Fatal("no source says so")
	}
	m3 := New(context.Background(), s, DemoUser, WithBoard(empty))
	m3.opened, m3.view = true, view{kind: entryBoard}
	m3.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if !strings.Contains(ansi.Strip(m3.Render()), "loading…") {
		t.Fatal("before the list arrives it says loading…")
	}
}

func TestBoardColumnsAndFormats(t *testing.T) {
	for _, c := range []struct {
		d    time.Duration
		want string
	}{
		{9*time.Minute + 32*time.Second, "9:32"},
		{59*time.Minute + 59*time.Second, "59:59"},
		{time.Hour + 2*time.Minute + 5*time.Second, "1h 02m"},
		{500 * time.Millisecond, "0:01"},
		{0, "0:00"},
	} {
		if got := leaseClock(c.d); got != c.want {
			t.Fatalf("leaseClock(%v) = %q, want %q", c.d, got, c.want)
		}
	}
	at := time.Now()
	for _, c := range []struct {
		d    time.Duration
		want string
	}{{3 * time.Second, "now"}, {12 * time.Second, "12s"}, {4 * time.Minute, "4m"}, {3 * time.Hour, "3h"}, {50 * time.Hour, "2d"}} {
		if got := ago(at.Add(-c.d), at); got != c.want {
			t.Fatalf("ago(%v) = %q, want %q", c.d, got, c.want)
		}
	}
	if got := lease(&BoardClaim{Until: at.Add(-time.Second)}, at); got != "lease ran out" {
		t.Fatalf("lapsed lease: %q", got)
	}

	m, _, base := boardAt(t, 160, 45)
	cols := []struct{ text, state, fact, where, age string }{
		{"S01 Store port", "✓ completed", "Port frozen: threads one level deep", "#bus-store", "2d"},
		{"S02 SQLite adapter", "◫ blocked", "review", "#bus-store", "2d"},
		{"S03 CLI verbs", "◉ claimed", "trooper-bus-store-1 · 9:32 left", "#bus-store", "2d"},
		{"S04 tail, wait", "◌ waiting", "needs S02 blocked S03 claimed", "#bus-store", "2d"},
		{"S03 Composer", "○ ready", "lease ran out", "#holotable-comms", "1d"},
		{"S05 Jump and filters", "◫ blocked", "needs_input", "#holotable-comms", "1d"},
		{"S01 Mirror mission", "○ ready", "for  CAP  captain-ledger-to-bus", "#ledger-to-bus", "19h"},
		{"S02 Import asks", "✗ failed", "A rerun double-posts", "#ledger-to-bus", "19h"},
		{"S03 Poll asks", "⊘ canceled", "Superseded by inbox --wait", "#ledger-to-bus", "19h"},
	}
	for _, c := range cols {
		row := rowOf(t, m, c.text)
		// The columns come in board's order: state, title, fact, where, age.
		last := -1
		for _, part := range []string{c.state, c.text, c.fact, c.where, c.age} {
			i := strings.Index(row, part)
			if i <= last {
				t.Fatalf("row %q: %q missing or out of order", row, part)
			}
			last = i
		}
		if !strings.HasSuffix(strings.TrimRight(row, " "), c.age) {
			t.Fatalf("age is not right-aligned: %q", row)
		}
	}
	// Tags sit on the task's second row, under the task column.
	frame := plain(m)
	for i, r := range frame {
		if strings.Contains(r, "S04 tail, wait") {
			if strings.Contains(r, "area=cli") || i+1 >= len(frame) || !strings.Contains(frame[i+1], "area=cli") {
				t.Fatalf("label chips are not on the second row:\n%s\n%s", r, frame[min(i+1, len(frame)-1)])
			}
			break
		}
	}
	// State colours: failed in red, completed dim, ready bright.
	out := m.Render()
	for s, c := range map[BoardState]string{BoardFailed: bgSeqFg(m.pal.badge), BoardCompleted: bgSeqFg(m.pal.muted), BoardWaiting: bgSeqFg(m.pal.faint)} {
		if !strings.Contains(out, c+stateIcons[s]+" "+string(s)) {
			t.Fatalf("%s is not in its colour", s)
		}
	}
	// Ready, claimed and blocked: a coloured icon beside a bright word.
	for s, c := range map[BoardState]color.Color{BoardReady: m.pal.stateReady, BoardClaimed: m.pal.stateClaimed, BoardBlocked: m.pal.stateBlocked} {
		if !strings.Contains(out, bgSeqFg(c)+stateIcons[s]) || !strings.Contains(out, bgSeqFg(m.pal.bright)+" "+string(s)) {
			t.Fatalf("%s's icon or word is not in its colour", s)
		}
	}
	// The countdown ticks with the clock.
	pinNow(t, base.Add(time.Second))
	m.Update(boardTickMsg{})
	if !strings.Contains(rowOf(t, m, "S03 CLI verbs"), "9:31 left") {
		t.Fatalf("countdown did not tick: %q", rowOf(t, m, "S03 CLI verbs"))
	}
	// Narrow: the fact follows the tags on the second row and the channel
	// hides.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	assertFrame(t, m, 80, 24)
	rows := plain(m)
	for i, r := range rows {
		if strings.Contains(r, "S03 CLI verbs") {
			if !strings.Contains(rows[i+1], "area=cli") || !strings.Contains(rows[i+1], "trooper-bus-store-1 ·") || strings.Contains(r, "#bus-store") {
				t.Fatalf("narrow row:\n%s\n%s", r, rows[i+1])
			}
		}
	}
}

// bgSeqFg is the escape sequence that sets foreground c.
func bgSeqFg(c color.Color) string {
	s := (&Model{}).pal.fg(c).Render("x")
	return s[:strings.LastIndex(s, "x")]
}

func TestBoardStepCard(t *testing.T) {
	m, _, _ := boardAt(t, 160, 45)
	selectStep(t, m, "dotfiles/holotable-comms/S03")
	press(m, "enter")
	if m.focus != PaneThread || !m.detail.loaded {
		t.Fatalf("enter: focus %s, loaded %v", m.focus, m.detail.loaded)
	}
	pane := threadColumn(m)
	for _, want := range []string{"task", "q close", "S03 Composer: post and reply from the TUI",
		"○ ready", "·  T02  trooper-holotable-2's lease ran", "owner   AVI  aviral", "needs  S01 completed",
		"history ─"} {
		if !strings.Contains(pane, want) {
			t.Fatalf("detail lacks %q:\n%s", want, strings.Join(plain(m), "\n"))
		}
	}
	// The card has no composer: o opens the thread, where a reply goes.
	if strings.Contains(pane, "reply to thread") || strings.Contains(pane, "Reply…") {
		t.Fatalf("the card has a composer:\n%s", pane)
	}
	for _, not := range []string{"unblock", "reopen", "release"} {
		if strings.Contains(pane, not) {
			t.Fatalf("detail offers %q for a ready task:\n%s", not, pane)
		}
	}
	press(m, "q")
	selectStep(t, m, "dotfiles/bus-store/S02")
	press(m, "enter")
	pane = threadColumn(m)
	for _, want := range []string{"◫ blocked", "held   [review] Judge approved"} {
		if !strings.Contains(pane, want) {
			t.Fatalf("blocked detail lacks %q:\n%s", want, pane)
		}
	}
	press(m, "q")
	selectStep(t, m, "dotfiles/ledger-to-bus/S02")
	press(m, "enter")
	pane = threadColumn(m)
	for _, want := range []string{"✗ failed", "reason A rerun double-posts"} {
		if !strings.Contains(pane, want) {
			t.Fatalf("failed detail lacks %q:\n%s", want, pane)
		}
	}
	press(m, "q")
	selectStep(t, m, "dotfiles/bus-store/S01")
	press(m, "enter")
	pane = threadColumn(m)
	if !strings.Contains(pane, "result Port frozen") || strings.Contains(pane, "prototype") || !strings.Contains(pane, "o open thread in #bus-store") {
		t.Fatalf("completed detail:\n%s", pane)
	}
	// The claimed task: holder and lease on the head line.
	press(m, "q")
	selectStep(t, m, "dotfiles/bus-store/S03")
	press(m, "enter")
	if pane = threadColumn(m); !strings.Contains(pane, "◉ claimed · by  T01  trooper-bus-store-1") || !strings.Contains(pane, "· 9:32 left") {
		t.Fatalf("claimed head line:\n%s", pane)
	}

	// o opens the step's thread in its channel.
	press(m, "o")
	if m.Location() != "#m/dotfiles/bus-store" || !m.threadOpen || m.focus != PaneThread || len(m.thread) == 0 ||
		!strings.HasPrefix(m.thread[0].Text, "S03: CLI verbs") {
		t.Fatalf("o: %s thread open %v focus %s", m.Location(), m.threadOpen, m.focus)
	}
}

func TestBoardEventHistoryOrder(t *testing.T) {
	m, src, base := boardAt(t, 160, 45)
	selectStep(t, m, "dotfiles/bus-store/S03")
	press(m, "enter")
	want := []string{
		"task created by captain-bus-store · needs S01",
		"task ready",
		"task claimed by trooper-bus-store-1",
		"task renewed by trooper-bus-store-1",
		"task renewed by trooper-bus-store-1",
	}
	assertHistory(t, m, want)
	// A new event lands last, with its time.
	at := base.Add(-30 * time.Second)
	if err := src.Apply("dotfiles/bus-store/S03", BoardEvent{Type: "completed", By: trpBS, At: at, Note: "Done\nsecond line"}); err != nil {
		t.Fatal(err)
	}
	drain(m, m.loadBoard())
	drain(m, m.readDetail())
	assertHistory(t, m, append(want, "task completed by trooper-bus-store-1 · Done"))
	if !strings.Contains(threadColumn(m), hhmm(at)+"  T01  task completed") {
		t.Fatalf("the event has no time:\n%s", threadColumn(m))
	}
	_, evs, _ := src.Get(context.Background(), "dotfiles/bus-store/S03")
	for i := 1; i < len(evs); i++ {
		if evs[i].At.Before(evs[i-1].At) {
			t.Fatalf("events out of order at %d", i)
		}
	}
	// The other strings of board's vb tail.
	short := func(id string) string { return shortStep(id, "x") }
	for e, want := range map[*BoardEvent]string{
		{Type: "blocked", By: capBS, Kind: "review", Note: "accept it"}: "blocked by captain-bus-store via aviral · review · accept it",
		{Type: "canceled", By: human, Note: "no"}:                       "canceled by aviral · no",
		{Type: "failed", By: trpBS, Note: "broke"}:                      "failed by trooper-bus-store-1 via aviral · broke",
		{Type: "expired"}:                         "lease ran out",
		{Type: "assigned", By: human, For: capLB}: "assigned to captain-ledger-to-bus by aviral",
		{Type: "assigned", By: human}:             "unassigned by aviral",
		{Type: "needs_changed", By: human}:        "needs nothing by aviral",
		{Type: "unblocked", By: human}:            "unblocked by aviral",
		{Type: "created", By: human, Needs: []string{"dotfiles/y/S01"}, For: capLB}: "created by aviral · needs y/S01 · for captain-ledger-to-bus",
	} {
		if got := eventLine(*e, short, nameOf); got != want {
			t.Fatalf("eventLine: %q, want %q", got, want)
		}
	}
}

// assertHistory checks the detail's history lists want in order.
func assertHistory(t *testing.T, m *Model, want []string) {
	t.Helper()
	var got []string
	in := false
	for _, line := range m.threadText {
		l := strings.TrimSpace(ansi.Strip(line))
		if strings.HasPrefix(l, "history") {
			in = true
			continue
		}
		if in && strings.Contains(l, "task ") {
			got = append(got, l[strings.Index(l, "task "):])
		}
	}
	if len(got) != len(want) {
		t.Fatalf("history %q, want %q", got, want)
	}
	for i := range want {
		if !strings.HasPrefix(want[i], got[i]) && got[i] != want[i] {
			t.Fatalf("history line %d: %q, want %q", i, got[i], want[i])
		}
	}
}

// TestLiveBoardChangeKeepsSelection runs the model as Bubble Tea does, with
// the source's Wait live: a change appears with no key press, and the
// selection stays on its task.
func TestLiveBoardChangeKeepsSelection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	t.Cleanup(cancel)
	if err := SeedDemo(ctx, s); err != nil {
		t.Fatal(err)
	}
	t.Setenv(StateEnv, filepath.Join(t.TempDir(), "holotable.json"))
	threads, _ := demoThreads(ctx, s)
	src := NewDemoBoard(time.Now(), threads)
	m := New(ctx, s, DemoUser, WithBoard(src))
	rt := startRuntime(t, m)
	rt.send(tea.WindowSizeMsg{Width: 160, Height: 45})
	for _, k := range []string{"g", "b"} {
		rt.send(keyMsgs(k)[0])
	}
	if _, ok := within(2*time.Second, func() bool {
		return strings.Contains(rt.frame(m), "S03 Poll asks")
	}); !ok {
		t.Fatalf("Board did not load:\n%s", rt.frame(m))
	}
	for range 2 {
		rt.send(keyMsgs("j")[0])
	}
	rt.send(keyMsgs("enter")[0])
	var sel string
	var cur int
	if _, ok := within(2*time.Second, func() bool {
		ok := false
		rt.do(func() { ok = m.detail.loaded })
		return ok
	}); !ok {
		t.Fatal("the detail did not load")
	}
	open := func() (n int) { rt.do(func() { n = m.openStepCount() }); return n }
	rt.do(func() { sel, cur = m.boardSel, m.mainCur })
	if sel != "dotfiles/bus-store/S03" || open() != 8 || !strings.Contains(rt.frame(m), "Board                8") {
		t.Fatalf("selected %s; frame:\n%s", sel, rt.frame(m))
	}

	// The source changes on its own: S03 completes.
	if err := src.Apply(sel, BoardEvent{Type: "completed", By: trpBS, Note: "Shipped live"}); err != nil {
		t.Fatal(err)
	}
	took, ok := within(time.Second, func() bool {
		f := rt.frame(m)
		return strings.Contains(f, "✓ completed") && strings.Contains(f, "result Shipped live") &&
			strings.Contains(f, "task completed by") && open() == 7 && strings.Contains(f, "Board                7")
	})
	if !ok {
		t.Fatalf("the live change did not appear:\n%s", rt.frame(m))
	}
	t.Logf("live task change appeared after %v", took)
	rt.do(func() {
		if m.boardSel != sel || m.mainCur != cur || m.detail.id != sel {
			t.Errorf("selection moved: %s at %d, want %s at %d", m.boardSel, m.mainCur, sel, cur)
		}
		if err := m.Err(); err != nil {
			t.Errorf("status error: %v", err)
		}
	})
}

func TestCountdownTicksOnlyWhileVisible(t *testing.T) {
	m, _, _ := boardAt(t, 120, 40)
	ticks := 0
	m.tick = func(time.Duration, func(time.Time) tea.Msg) tea.Cmd { ticks++; return nil }
	m.ticking = false
	press(m, "gi") // the inbox: no tick (the g itself was typed on the Board)
	ticks = 0
	m.Update(boardTickMsg{})
	if ticks != 0 {
		t.Fatalf("ticks outside the Board: %d", ticks)
	}
	press(m, "gb")
	if ticks != 1 || !m.ticking {
		t.Fatalf("gb: %d ticks", ticks)
	}
	press(m, "j", "k")
	if ticks != 1 {
		t.Fatalf("keys started more ticks: %d", ticks)
	}
	m.Update(boardTickMsg{})
	if ticks != 2 {
		t.Fatalf("the tick did not schedule the next: %d", ticks)
	}
	press(m, "?") // the help covers the view
	m.Update(boardTickMsg{})
	if ticks != 2 || m.ticking {
		t.Fatalf("ticked under the help: %d", ticks)
	}
	press(m, "?")
	if ticks != 3 {
		t.Fatalf("closing the help did not resume: %d", ticks)
	}
	m.Update(tea.WindowSizeMsg{Width: 30, Height: 8}) // too small to draw
	m.Update(boardTickMsg{})
	if ticks != 3 {
		t.Fatalf("ticked when too small: %d", ticks)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	press(m, "ctrl+h", "gg") // the sidebar opens the inbox
	m.Update(boardTickMsg{})
	if ticks != 4 || m.ticking {
		t.Fatalf("the tick outlived the view: %d ticking %v", ticks, m.ticking)
	}
}

func TestBoardFramesFit(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {160, 45}} {
		w, h := size[0], size[1]
		m, _, _ := boardAt(t, w, h)
		sideW, _, _ := m.columns()
		check := func(what string) {
			t.Helper()
			rows := assertFrame(t, m, w, h)
			_, mainW, threadW := m.columns()
			if m.help {
				return // the overlay covers the panes
			}
			for i, r := range rows[1 : h-1] {
				i++
				cells := []rune(r)
				// The sidebar's border ends where the main pane or the card
				// begins; under its header box, the card beside the main pane
				// has an edge, and a card covering it has none.
				if cells[sideW-1] != '│' && cells[sideW-1] != '┤' {
					t.Fatalf("%dx%d %s: row %d: the sidebar's border is not at column %d: %q", w, h, what, i, sideW-1, r)
				}
				if mainW == 0 && threadW > 0 && i >= m.headH() && cells[sideW] == '│' {
					t.Fatalf("%dx%d %s: row %d: a covering card draws ││: %q", w, h, what, i, r)
				}
				if mainW > 0 && threadW > 0 && i >= m.headH() && cells[sideW+mainW] != '│' {
					t.Fatalf("%dx%d %s: row %d: the card's edge is not at column %d: %q", w, h, what, i, sideW+mainW, r)
				}
			}
		}
		check("list")
		press(m, "/", "channel:bus-store label:area=cli")
		check("filter input")
		press(m, "enter")
		check("chips")
		press(m, "backspace", "backspace", "gg", "jj", "enter")
		check("detail")
		press(m, "G", "ctrl+d")
		check("detail scrolled")
		if !strings.Contains(threadColumnOr(m), "open thread") {
			t.Fatalf("%dx%d: the scrolled card does not reach its link:\n%s", w, h, strings.Join(plain(m), "\n"))
		}
		press(m, "?")
		check("help")
		press(m, "?")
	}
}

// threadColumnOr is the right pane's text, or the main area's when the card
// covers it.
func threadColumnOr(m *Model) string {
	sideW, mainW, _ := m.columns()
	var out []string
	for _, row := range plain(m) {
		cells := []rune(row)
		out = append(out, string(cells[sideW+mainW:]))
	}
	return strings.Join(out, "\n")
}

func TestDemoBoardFoldAndScript(t *testing.T) {
	base := time.Now()
	d := NewDemoBoard(base, nil)
	ctx := context.Background()
	all, _ := d.List(ctx, BoardFilter{State: "all"})
	seen := map[BoardState]bool{}
	for _, t := range all {
		seen[stateNow(t, base)] = true
	}
	for _, s := range []BoardState{BoardWaiting, BoardReady, BoardClaimed, BoardBlocked, BoardCompleted, BoardFailed, BoardCanceled} {
		if !seen[s] {
			t.Fatalf("no %s task in the demo", s)
		}
	}
	for i := 1; i < len(all); i++ {
		if byWritten(all[i-1], all[i]) > 0 {
			t.Fatal("List is not oldest first")
		}
	}
	// Wait wakes on a change; the script makes waiting tasks ready.
	done := make(chan int64)
	go func() { v, _ := d.Wait(ctx, 1); done <- v }()
	for d.Advance(base) {
	}
	if v := <-done; v < 2 {
		t.Fatalf("Wait returned %d", v)
	}
	s04, _, _ := d.Get(ctx, "dotfiles/bus-store/S03")
	if s04.State != BoardCompleted {
		t.Fatalf("the script did not complete bus-store S03: %s", s04.State)
	}
	hc4, evs, _ := d.Get(ctx, "dotfiles/holotable-comms/S04")
	if hc4.State != BoardWaiting || len(evs) != 1 {
		t.Fatalf("holotable-comms S04 still needs S03: %s %d events", hc4.State, len(evs))
	}
	if d.Advance(base) {
		t.Fatal("the script did not end")
	}
	// A cancelled context ends Wait.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.Wait(cctx, 1<<40); err == nil {
		t.Fatal("Wait ignored its context")
	}
}

// TestSeedDemoBoardLinksThreads checks the demo source over the seeded bus.
func TestSeedDemoBoardLinksThreads(t *testing.T) {
	s := tempStore(t)
	ctx := context.Background()
	if err := SeedDemo(ctx, s); err != nil {
		t.Fatal(err)
	}
	d, err := SeedDemoBoard(ctx, s)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"dotfiles/bus-store/S01", "dotfiles/bus-store/S02", "dotfiles/bus-store/S03", "dotfiles/holotable-comms/S01"} {
		task, _, _ := d.Get(ctx, id)
		if task.Thread == 0 {
			t.Fatalf("%s has no thread", id)
		}
		msgs, _ := s.Read(ctx, bus.ReadFilter{Thread: task.Thread})
		if len(msgs) < 3 || msgs[0].Channel != task.Channel || msgs[0].Labels["step"] != task.Step {
			t.Fatalf("%s links %d in %s", id, task.Thread, msgs[0].Channel)
		}
	}
}
