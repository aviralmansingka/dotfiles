package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// MAJOR: with the card covering the main pane, / and i close the card, so
// the input they type into is drawn; focus never sits on an undrawn pane.
func TestFullWidthCardSlashAndInsert(t *testing.T) {
	m, _, _ := tasksAt(t, 100, 24)
	press(m, "enter")
	if _, mainW, _ := m.columns(); mainW != 0 || m.focus != PaneThread {
		t.Fatalf("setup: the card should cover the main pane (main %d, focus %s)", mainW, m.focus)
	}
	press(m, "/", "channel:bus-store")
	rows := assertFrame(t, m, 100, 24)
	frame := strings.Join(rows, "\n")
	if m.threadOpen || m.mode != ModeFilter || m.focus != PaneMain || !strings.Contains(frame, "/ channel:bus-store") {
		t.Fatalf("/ under the card: open %v mode %s focus %s:\n%s", m.threadOpen, m.mode, m.focus, frame)
	}
	press(m, "esc")
	if _, mainW, _ := m.columns(); m.focus != PaneMain || mainW == 0 {
		t.Fatalf("after esc focus is %s with main %d", m.focus, mainW)
	}
	// The tasks view has no composer: i says so where notices show, the
	// card's header, and leaves the card open.
	press(m, "enter", "i")
	if !m.threadOpen || m.mode != ModeNormal || m.focus != PaneThread || !strings.Contains(threadColumnOr(m), "tasks have no composer") {
		t.Fatalf("i under the card: open %v mode %s focus %s:\n%s", m.threadOpen, m.mode, m.focus, threadColumnOr(m))
	}
	press(m, "q")
	// Focus never stays on the main pane while the card covers it.
	press(m, "enter")
	m.focus = PaneMain
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	if m.focus != PaneThread {
		t.Fatalf("focus %s on the covered main pane", m.focus)
	}
}

// MINOR 1: the card's task stays listed and selected, muted and marked,
// when a live change or a tab change leaves it out.
func TestCardAndHighlightStayInStep(t *testing.T) {
	m, src, base := tasksAt(t, 160, 45)
	const id = "dotfiles/bus-store/S03"
	selectTask(t, m, id)
	press(m, "enter")
	if err := src.Apply(id, TaskEvent{Type: "completed", By: trpBS, At: base, Note: "done"}); err != nil {
		t.Fatal(err)
	}
	drain(m, m.loadTasks())
	drain(m, m.readDetail())
	if m.taskSel != id || m.taskRows[m.mainCur].ID != id || m.detail.id != id {
		t.Fatalf("after the live change: selected %s, row %s, card %s", m.taskSel, m.taskRows[m.mainCur].ID, m.detail.id)
	}
	if row := mainRow(t, m, "S03 CLI verbs"); !strings.Contains(mainColumn(m), "no longer in this tab") || !strings.Contains(row, "completed") {
		t.Fatalf("the out row is not marked:\n%s", mainColumn(m))
	}
	if !strings.Contains(threadColumn(m), "task · no longer in this tab") {
		t.Fatalf("the card does not say it left the tab:\n%s", threadColumn(m))
	}
	// A tab change with the card open keeps the card's task selected.
	press(m, "l") // waiting
	if m.taskSel != id || m.taskRows[m.mainCur].ID != id || !strings.Contains(mainColumn(m), "not in this tab") {
		t.Fatalf("after l: selected %s, rows %v", m.taskSel, rowIDs(m))
	}
	press(m, "6") // completed: it belongs here, unmarked
	if strings.Contains(mainColumn(m), "in this tab") || m.taskRows[m.mainCur].ID != id {
		t.Fatalf("in its own tab the row is still marked:\n%s", mainColumn(m))
	}
	press(m, "2", "q") // waiting, then close the card: the out row goes
	if slices.ContainsFunc(m.taskRows, func(t Task) bool { return t.ID == id }) {
		t.Fatalf("the out row stayed after the card closed: %v", rowIDs(m))
	}
	// A filter that leaves the card's task out says so, once its load lands.
	press(m, "1")
	selectTask(t, m, "dotfiles/bus-store/S02")
	press(m, "enter", "/", "label:area=ui", "enter")
	if m.taskSel != "dotfiles/bus-store/S02" || !strings.Contains(mainColumn(m), "not in this filter") ||
		!strings.Contains(threadColumn(m), "not in this filter") {
		t.Fatalf("filtered out: selected %s\n%s", m.taskSel, strings.Join(plain(m), "\n"))
	}
}

// MINOR 2 and 3: chips wrap onto rows of their own, all shown, x removes
// the last one shown, and every pane's header rule sits on the same row.
func TestChipsWrapAndHeadersAlign(t *testing.T) {
	for _, size := range [][2]int{{100, 24}, {160, 45}} {
		w, h := size[0], size[1]
		m, _, _ := tasksAt(t, w, h)
		press(m, "/", "channel:bus-store label:area=cli owner:aviral for:someone-with-a-long-name label:priority=low", "enter")
		if w == 80 && len(m.mainHead) < 5 {
			t.Fatalf("%dx%d: the chips did not wrap: %d header rows", w, h, len(m.mainHead))
		}
		frame := strings.Join(assertFrame(t, m, w, h), "\n")
		for _, c := range m.taskChips {
			if !strings.Contains(frame, chipText(c)) {
				t.Fatalf("%dx%d: chip %q is hidden:\n%s", w, h, chipText(c), frame)
			}
		}
		press(m, "x")
		if strings.Contains(strings.Join(plain(m), "\n"), "priority=low") || len(m.taskChips) != 4 {
			t.Fatalf("%dx%d: x did not remove the last chip shown", w, h)
		}
		// The header boxes line up: the sidebar's divider and the main
		// pane's and the card's bottom edges share one row.
		press(m, "enter")
		rows := assertFrame(t, m, w, h)
		rule := m.headH() - 1
		sideW, mainW, _ := m.columns()
		cells := []rune(rows[rule])
		want := map[int]rune{0: '├', sideW - 1: '┤', len(cells) - 1: '╯'}
		if mainW > 0 {
			want[sideW], want[sideW+mainW-1], want[sideW+mainW+1] = '╰', '╯', '╰'
		} else {
			want[sideW] = '╰'
		}
		for i, c := range cells {
			if r, ok := want[i]; ok && c != r || !ok && c != '─' && c != ' ' {
				t.Fatalf("%dx%d: row %d is not the boxes' edges at column %d (%q): %q", w, h, rule, i, c, rows[rule])
			}
		}
	}
}

// MINOR 5: the for fact drops "via" for the acting user, and board's
// elsewhere hint shows on a claim the viewer holds from elsewhere.
func TestForFactAndElsewhereHint(t *testing.T) {
	m, _, _ := tasksAt(t, 160, 45)
	if row := rowOf(t, m, "S01 Mirror mission"); !strings.Contains(row, "for  CAP  captain-ledger-to-bus ") || strings.Contains(row, "via") {
		t.Fatalf("for fact %q", row)
	}
	selectTask(t, m, "dotfiles/ledger-to-bus/S01")
	press(m, "enter")
	if !strings.Contains(threadColumn(m), "for     CAP  captain-ledger-to-bus") {
		t.Fatalf("card for fact:\n%s", threadColumn(m))
	}
	press(m, "q")
	selectTask(t, m, "dotfiles/bus-store/S03")
	press(m, "enter")
	if strings.Contains(threadColumn(m), "Yours, but not from") {
		t.Fatal("the hint shows for a claim someone else holds")
	}
	m.actor = trpBS // the holder views it
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 45})
	if !strings.Contains(strings.Join(m.threadText, "\n"), "Yours, but not from this holotable") {
		t.Fatalf("no elsewhere hint for the holder:\n%s", threadColumn(m))
	}
}

// MINOR 6: claiming a lapsed claim records the expiry first; claims fold
// only from ready.
func TestDemoFoldExpiresBeforeReclaim(t *testing.T) {
	t.Parallel()
	base := time.Now().Truncate(time.Second)
	src := NewDemoTasks(base, nil)
	const id = "dotfiles/holotable-comms/S03"
	before, _, _ := src.Get(context.Background(), id)
	if before.State != TaskClaimed || !lapsed(before, base) {
		t.Fatalf("setup: %s should be a lapsed claim", id)
	}
	if err := src.Apply(id, TaskEvent{Type: "claimed", By: trpHT2, At: base, Until: base.Add(10 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	after, evs, _ := src.Get(context.Background(), id)
	n := len(evs)
	if evs[n-2].Type != "expired" || !evs[n-2].At.Equal(before.Claim.Until) || evs[n-1].Type != "claimed" {
		t.Fatalf("history tail %s at %v, %s", evs[n-2].Type, evs[n-2].At, evs[n-1].Type)
	}
	if after.State != TaskClaimed || after.Claim.Actor != trpHT2 || after.Epoch != before.Epoch+1 {
		t.Fatalf("after the reclaim: %+v", after)
	}
	// A claim on a live claim folds to nothing.
	d := &DemoTasks{}
	live := Task{State: TaskClaimed, Claim: &TaskClaim{Actor: trpBS, Until: base.Add(time.Hour)}}
	d.fold(&live, TaskEvent{Type: "claimed", By: trpHT2, At: base})
	if live.Claim.Actor != trpBS {
		t.Fatal("a claim folded over a live claim")
	}
}

// MINOR 7: step ids sort by number.
func TestTaskIDsSortNumerically(t *testing.T) {
	t.Parallel()
	at := time.Now()
	tasks := []Task{{ID: "r/m/S10", CreatedAt: at}, {ID: "r/m/S9", CreatedAt: at}, {ID: "r/a/S11", CreatedAt: at}, {ID: "r/m/S02", CreatedAt: at}}
	slices.SortFunc(tasks, byWritten)
	var got []string
	for _, t := range tasks {
		got = append(got, t.ID)
	}
	if strings.Join(got, " ") != "r/a/S11 r/m/S02 r/m/S9 r/m/S10" {
		t.Fatalf("order %v", got)
	}
}

// MINOR 8: the countdown ticks on wall-clock second boundaries.
func TestCountdownAlignsToTheSecond(t *testing.T) {
	sec := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if d := untilNextSecond(sec.Add(300 * time.Millisecond)); d != 700*time.Millisecond {
		t.Fatalf("from .3s: %v", d)
	}
	if d := untilNextSecond(sec); d != time.Second {
		t.Fatalf("on the boundary: %v", d)
	}
	m, _, base := tasksAt(t, 120, 40)
	pinNow(t, base.Add(250*time.Millisecond))
	var got time.Duration
	m.tick = func(d time.Duration, _ func(time.Time) tea.Msg) tea.Cmd { got = d; return nil }
	m.ticking = false
	m.Update(taskTickMsg{})
	if got != 750*time.Millisecond {
		t.Fatalf("tick scheduled after %v, want 750ms", got)
	}
}

// MINOR 9: the stub message fits the status bar at 80 columns.
func TestStubFitsAt80(t *testing.T) {
	m, _, _ := tasksAt(t, 100, 24)
	selectTask(t, m, "dotfiles/ledger-to-bus/S01")
	press(m, "enter", "a")
	if !strings.Contains(statusRow(m), stubbed) {
		t.Fatalf("status %q lacks %q", statusRow(m), stubbed)
	}
}

// mainRow is the main pane's row that contains text.
func mainRow(t *testing.T, m *Model, text string) string {
	t.Helper()
	for _, r := range strings.Split(mainColumn(m), "\n") {
		if strings.Contains(r, text) {
			return r
		}
	}
	t.Fatalf("no main row with %q:\n%s", text, mainColumn(m))
	return ""
}
