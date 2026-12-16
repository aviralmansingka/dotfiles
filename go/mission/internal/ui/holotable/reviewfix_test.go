package holotable

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

// followedThread posts a root in channel by aviral, follows it, and adds n
// replies by others; it returns the root.
func followedThread(t *testing.T, s bus.Store, channel string, n int) bus.Message {
	t.Helper()
	r := post(t, s, bus.PostInput{Channel: channel, Author: "aviral", Text: "thread in " + channel})
	if err := s.Follow(context.Background(), "aviral", bus.FollowTarget{Thread: r.ID}); err != nil {
		t.Fatal(err)
	}
	for range n {
		post(t, s, bus.PostInput{Re: r.ID, Author: "aviral/judge-x-1", Text: "reply in " + channel})
	}
	return r
}

func unreadThreadEntries(t *testing.T, s bus.Store) int {
	t.Helper()
	entries, err := s.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral", UnreadOnly: true, Tags: true})
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// MAJOR 1: with the thread pane open, hovering another channel in the
// sidebar marks no thread replies: the pane closes rather than load that
// channel's thread, and an unengaged view marks nothing drawn.
func TestHoverMarksNothingWithThreadOpen(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	followedThread(t, s, "commander", 2) // the hovered channel's thread
	gen := followedThread(t, s, "general", 1)
	m := open(t, s, "aviral", 160, 45)
	for m.items[m.mainCur].msg.ID != gen.ID {
		press(m, "j")
	}
	press(m, "enter")
	if !m.threadOpen || m.threadID != gen.ID {
		t.Fatal("setup: the #general thread did not open")
	}
	before, inbox, threads := unreadThreadEntries(t, s), m.inbox, m.threadsUnread
	if before != 2 {
		t.Fatalf("setup: %d unread thread replies, want #commander's 2", before)
	}
	// The judge's repro: focus the sidebar, then k onto #commander, which
	// sits right above #general.
	press(m, "ctrl+h")
	for m.focus != PaneSidebar {
		press(m, "ctrl+h")
	}
	press(m, "k")
	if m.Location() != "#commander" || m.engaged {
		t.Fatalf("setup: hovering %s, engaged %v", m.Location(), m.engaged)
	}
	if m.threadOpen {
		t.Fatal("the thread pane stayed open on a preview")
	}
	if got := unreadThreadEntries(t, s); got != before || m.inbox != inbox || m.threadsUnread != threads {
		t.Fatalf("hover marked: thread entries %d→%d, inbox %d→%d, Threads %d→%d", before, got, inbox, m.inbox, threads, m.threadsUnread)
	}
	if channelUnread(t, s, "aviral", "commander") == 0 && readPosition(t, s, "aviral", "commander") != 0 {
		t.Fatal("hover moved #commander's read position")
	}
	// Unengaged, readThreadInbox marks nothing even with a pane open.
	m.threadOpen, m.threadInbox = true, map[int64]bool{1: true}
	if m.readThreadInbox() != nil {
		t.Fatal("an unengaged view marked thread entries")
	}
	m.threadOpen = false
}

// MAJOR 2: only an engaged channel is saved as last: enter, or focus moving
// into the main pane; a hover is not.
func TestLastSavedOnlyWhenEngaged(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "holotable.json")
	t.Setenv(StateEnv, statePath)
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "ops"})
	post(t, s, bus.PostInput{Channel: "zed", Author: "aviral/captain", Text: "zed"})
	m := open(t, s, "aviral", 120, 40)
	selectSide(t, m, "# ops")
	if st, _ := loadActorState(statePath, "aviral"); st.Last == "ops" {
		t.Fatal("a hover saved last")
	}
	press(m, "tab") // focus into the main pane engages it
	if st, _ := loadActorState(statePath, "aviral"); st.Last != "ops" {
		t.Fatalf("focus into the main pane did not save last: %q", st.Last)
	}
	selectSide(t, m, "# zed")
	press(m, "enter")
	if st, _ := loadActorState(statePath, "aviral"); st.Last != "zed" {
		t.Fatalf("enter did not save last: %q", st.Last)
	}
}

// MAJOR 3: startup shows #general with focus in the sidebar and marks
// nothing until enter or focus moves into the main pane.
func TestStartupMarksNothingUntilEngaged(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{100, 24}, {100, 30}, {160, 45}} {
		s := tempStore(t)
		if err := SeedDemo(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		chans := func() map[string]int64 {
			cs, err := s.Channels(ctx, bus.ChannelFilter{Actor: DemoUser})
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]int64{}
			for _, c := range cs {
				out[c.Path] = c.Unread
			}
			return out
		}
		positions := func() int {
			ps, err := s.ReadPositions(ctx, DemoUser)
			if err != nil {
				t.Fatal(err)
			}
			return len(ps)
		}
		before, posBefore := chans(), positions()
		m := openIdle(t, s, DemoUser, size[0], size[1])
		if m.Location() != "#general" || m.focus != PaneSidebar || m.engaged {
			t.Fatalf("%v: startup at %s focus %s engaged %v", size, m.Location(), m.focus, m.engaged)
		}
		after := chans()
		for p, n := range before {
			if after[p] != n {
				t.Fatalf("%v: startup changed %s's unread %d→%d", size, p, n, after[p])
			}
		}
		if positions() != posBefore {
			t.Fatalf("%v: startup stored a read position", size)
		}
		press(m, "enter")
		if m.focus != PaneMain || chans()["general"] >= before["general"] {
			t.Fatalf("%v: enter did not open and mark #general (%d→%d)", size, before["general"], chans()["general"])
		}
	}
}

// MAJOR 4, as C01 revised it: the sidebar paints no background of its own;
// it is a rounded border, its divider in line with the header boxes' bottom
// edges, and "? help" in its bottom edge.
func TestSidebarIsBordered(t *testing.T) {
	t.Parallel()
	m := seeded(t, 120, 40)
	sideW, _, _ := m.columns()
	rows := plain(m)
	for i, row := range rows {
		r := []rune(row)
		left, right := r[0], r[sideW-1]
		want := [2]rune{'│', '│'}
		switch i {
		case 0:
			want = [2]rune{'╭', '╮'}
		case m.headH() - 1:
			want = [2]rune{'├', '┤'}
		case len(rows) - 1:
			want = [2]rune{'╰', '╯'}
		}
		if left != want[0] || right != want[1] {
			t.Fatalf("row %d: the sidebar's border is %q…%q, want %q…%q: %q", i, left, right, want[0], want[1], row)
		}
	}
	last := string([]rune(rows[len(rows)-1])[:sideW])
	if !strings.HasSuffix(last, " ? help ─╯") {
		t.Fatalf("no ? help in the bottom edge: %q", last)
	}
	// The main pane's header box ends on the divider's row.
	if r := []rune(rows[m.headH()-1]); r[sideW] != '╰' {
		t.Fatalf("the header box's bottom edge is not in line with the divider: %q", rows[m.headH()-1])
	}
	// Unfocused, the border is bg5; focused, aqua.
	press(m, "ctrl+h")
	if m.focus != PaneSidebar || !strings.Contains(m.Render(), m.pal.fg(m.pal.frameFocus).Render("╭"+strings.Repeat("─", sideW-2)+"╮")) {
		t.Fatal("the focused sidebar's border is not aqua")
	}
	press(m, "tab")
	if !strings.Contains(m.Render(), m.pal.fg(m.pal.frame).Render("╭"+strings.Repeat("─", sideW-2)+"╮")) {
		t.Fatal("the unfocused sidebar's border is not bg5")
	}
}

// MINOR 5: one chip too wide for the tabs row wraps onto its own row whole,
// its × kept, rather than being cut on the tabs row.
func TestSingleChipWrapsUncut(t *testing.T) {
	m, _, _ := tasksAt(t, 120, 40)
	press(m, "/", "channel:m/dotfiles/holotable-comms-and-a-long-name", "enter")
	frame := strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "in #m/dotfiles/holotable-comms-and-a-long-name ×") {
		t.Fatalf("the chip was cut:\n%s", frame)
	}
	if len(m.mainHead) != headRows+1 {
		t.Fatalf("the chip did not get a row of its own: %d header rows", len(m.mainHead))
	}
	// A chip wider than a whole row is cut, but keeps its ×.
	lines := m.chipsLines([]chip{{key: "channel", val: strings.Repeat("x", 80)}}, 30)
	cut := ansi.Strip(lines[0])
	if len(lines) != 1 || !strings.Contains(cut, "…") || !strings.HasSuffix(strings.TrimRight(cut, " "), "×"+tagEndRight) || ansi.StringWidth(lines[0]) > 30 {
		t.Fatalf("a too-wide chip: %q", cut)
	}
}

// MINOR 6: a reply in a followed thread that mentions the actor is stored
// as a mention; Threads counts and lists it, and drawing it marks it read.
func TestThreadsCountsMentionReplies(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	r := followedThread(t, s, "general", 0)
	post(t, s, bus.PostInput{Re: r.ID, Author: "aviral/judge-x-1", Text: "@aviral over to you", Mentions: []string{"aviral"}})
	if es, _ := s.Inbox(ctx, bus.InboxQuery{Actor: "aviral", UnreadOnly: true, Tags: true}); len(es) != 1 || es[0].Reason != bus.ReasonMention {
		t.Fatalf("setup: want one mention entry, got %+v", es)
	}
	m := open(t, s, "aviral", 160, 45)
	if row, _ := sideLine(m, "Tags"); !strings.HasSuffix(row, " 1") {
		t.Fatalf("Threads row %q ignores the mention reply", row)
	}
	press(m, "ctrl+h")
	selectSide(t, m, "Tags")
	if len(m.items) != 1 || m.items[0].msg.ID != r.ID || m.items[0].unseen != 1 {
		t.Fatalf("Threads view lacks the mentioned thread:\n%s", mainColumn(m))
	}
	press(m, "enter", "enter")
	if es, _ := s.Inbox(ctx, bus.InboxQuery{Actor: "aviral", UnreadOnly: true, Tags: true}); len(es) != 0 {
		t.Fatalf("the drawn mention reply is still unread: %+v", es)
	}
}

// countingStore counts Read calls and records their limits.
type countingStore struct {
	bus.Store
	reads  int
	limits []int
}

func (c *countingStore) Read(ctx context.Context, f bus.ReadFilter) ([]bus.Message, error) {
	c.reads++
	c.limits = append(c.limits, f.Limit)
	return c.Store.Read(ctx, f)
}

// MINOR 7: rootUnread reads each changed channel once, bounded, and reuses
// its cache for a channel whose position and newest message are unchanged;
// a count at the limit shows "+", and past 99 "99+".
func TestRootUnreadIsBoundedAndCached(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "one"})
	post(t, s, bus.PostInput{Channel: "dev", Author: "aviral/captain", Text: "one"})
	cs := &countingStore{Store: s}
	list := func() []bus.Channel {
		chs, err := s.Channels(ctx, bus.ChannelFilter{Actor: "aviral"})
		if err != nil {
			t.Fatal(err)
		}
		return chs
	}
	cache, err := rootUnread(ctx, cs, "aviral", list(), nil)
	if err != nil || cs.reads != 2 || cs.limits[0] != rootReadLimit+1 {
		t.Fatalf("first count: %d reads, limits %v, %v", cs.reads, cs.limits, err)
	}
	chs := list()
	if cache, err = rootUnread(ctx, cs, "aviral", chs, cache); err != nil || cs.reads != 2 || chs[0].Unread != 1 {
		t.Fatalf("an unchanged refresh read again: %d reads, %+v", cs.reads, chs)
	}
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "two"})
	if _, err = rootUnread(ctx, cs, "aviral", list(), cache); err != nil || cs.reads != 3 {
		t.Fatalf("a changed channel: %d reads", cs.reads)
	}
	m := emptyGeneral(t, 120, 40)
	m.rootCounts = map[string]rootCount{"ops": {n: 12, more: true}}
	for _, c := range []struct {
		r    sideRow
		want string
	}{
		{sideRow{kind: entryChannel, path: "ops", unread: 12}, "12+"},
		{sideRow{kind: entryChannel, path: "dev", unread: 150}, "99+"},
		{sideRow{kind: entryChannel, path: "dev", unread: 7}, "7"},
	} {
		if got := m.unreadText(c.r); got != c.want {
			t.Fatalf("unreadText %+v = %q, want %q", c.r, got, c.want)
		}
	}
}

// MINOR 9: no stale text about Activity or the old unread rule.
func TestNoStaleActivityText(t *testing.T) {
	t.Parallel()
	src := NewDemoTasks(time.Now(), nil)
	tasks, err := src.List(context.Background(), TaskFilter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, task := range tasks {
		if strings.Contains(strings.ToLower(task.Title), "activity") {
			t.Fatalf("demo task %s still says %q", task.ID, task.Title)
		}
		found = found || task.Title == "Inbox, threads, and follows"
	}
	if !found {
		t.Fatal("no demo task titled Inbox, threads, and follows")
	}
	tape, err := os.ReadFile(filepath.Join("..", "..", "..", "tapes", "holotable-s02.tape"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tape), "keeps the\n# channel unread") {
		t.Fatal("the s02 tape describes the old unread rule")
	}
}
