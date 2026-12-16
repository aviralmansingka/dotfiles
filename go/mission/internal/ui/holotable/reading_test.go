package holotable

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

// manyRoots posts n roots in #ops, alternating authors so each is a group.
func manyRoots(t *testing.T, s bus.Store, n int) []bus.Message {
	var out []bus.Message
	for i := range n {
		out = append(out, post(t, s, bus.PostInput{Channel: "ops", Author: []string{"aviral/captain", "aviral/trooper"}[i%2], Text: fmt.Sprintf("ops %d", i+1)}))
	}
	return out
}

// C01 1: G reads every root above the bottom, the ones it skips included;
// gg marks nothing it skips.
func TestGReadsSkippedRootsAndGGDoesNot(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	roots := manyRoots(t, s, 30)
	m := open(t, s, "aviral", 100, 24)
	selectSide(t, m, "# ops")
	press(m, "enter")
	top := readPosition(t, s, "aviral", "ops")
	if top == 0 || top >= roots[10].ID {
		t.Fatalf("setup: the drawn top should be read, position %d", top)
	}
	// Scroll to the bottom without G: the bottom is drawn, the middle not.
	m.mainCur = len(m.items) - 1
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	press(m, "gg")
	if m.seenSet[roots[15].ID] {
		t.Fatal("gg marked a root it skipped")
	}
	if got := readPosition(t, s, "aviral", "ops"); got != top {
		t.Fatalf("gg moved the position from %d to %d", top, got)
	}
	press(m, "G")
	if got := readPosition(t, s, "aviral", "ops"); got != roots[29].ID {
		t.Fatalf("G: position %d, want every root read through %d", got, roots[29].ID)
	}
}

// C01 2: the badge counts unread roots only, for channels never opened too,
// and Threads counts the followed threads with unread replies, clearing
// once the thread pane draws them.
func TestRootBadgesAndThreadsEntry(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	mine := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral", Text: "my thread"})
	if err := s.Follow(ctx, "aviral", bus.FollowTarget{Thread: mine.ID}); err != nil {
		t.Fatal(err)
	}
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain", Text: "a root"})
	post(t, s, bus.PostInput{Re: mine.ID, Author: "aviral/trooper", Text: "reply one"})
	post(t, s, bus.PostInput{Re: mine.ID, Author: "aviral/judge", Text: "reply two"})
	m := open(t, s, "aviral", 160, 45)
	if row, _ := sideLine(m, "# ops"); !strings.HasSuffix(row, " 1") {
		t.Fatalf("ops row %q: want the one unread root, not the replies", row)
	}
	if row, _ := sideLine(m, "Tags"); !strings.HasSuffix(row, " 1") {
		t.Fatalf("Threads row %q: want one thread with unread replies", row)
	}
	// The Threads view lists one root per thread with its unseen reply count.
	press(m, "ctrl+h")
	selectSide(t, m, "Tags")
	if len(m.items) != 1 || !strings.Contains(mainColumn(m), "my thread") || !strings.Contains(mainColumn(m), "2 unread messages") {
		t.Fatalf("Threads view:\n%s", mainColumn(m))
	}
	// Drawing the replies in the thread pane marks them read.
	press(m, "enter", "enter")
	if !m.threadOpen || !strings.Contains(threadColumn(m), "reply two") {
		t.Fatalf("the thread did not open:\n%s", threadColumn(m))
	}
	unread, err := s.Inbox(ctx, bus.InboxQuery{Actor: "aviral", UnreadOnly: true, Reason: bus.ReasonThread})
	if err != nil || len(unread) != 0 {
		t.Fatalf("thread inbox entries still unread: %d, %v", len(unread), err)
	}
	if row, _ := sideLine(m, "Tags"); strings.ContainsAny(row, "0123456789") {
		t.Fatalf("Threads row %q after the replies were drawn", row)
	}
	// Enter also opened #ops, so the drawn channel roots are now read.
	chs := []bus.Channel{{Path: "ops", Unread: 3, LastID: 1 << 40}, {Path: "general"}}
	if _, err := rootUnread(ctx, s, "aviral", chs, nil); err != nil || chs[0].Unread != 0 || chs[1].Unread != 0 {
		t.Fatalf("rootUnread: %+v, %v", chs, err)
	}
}

// C01 4: at the bottom, a live post scrolls into view and is read once
// drawn; scrolled up, the position stays and "↓ N new" shows until G or a
// scroll clears it. The thread pane follows its bottom the same way.
func TestFollowTheBottom(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	roots := manyRoots(t, s, 30)
	m := open(t, s, "aviral", 100, 24)
	selectSide(t, m, "# ops")
	press(m, "enter", "G")
	live := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/judge", Text: "live at the bottom"})
	drain(m, func() tea.Msg { return liveMsg{head: live.ID} })
	if !strings.Contains(mainColumn(m), "live at the bottom") || readPosition(t, s, "aviral", "ops") != live.ID {
		t.Fatalf("at the bottom the live post was not followed and read (position %d):\n%s", readPosition(t, s, "aviral", "ops"), mainColumn(m))
	}
	if strings.Contains(mainColumn(m), "↓") || strings.Contains(mainColumn(m), " New ") {
		t.Fatalf("a followed post shows ↓ or New:\n%s", mainColumn(m))
	}
	// Scrolled up: the position stays, and the pane says what arrived.
	press(m, "gg")
	away := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/judge", Text: "live out of sight"})
	drain(m, func() tea.Msg { return liveMsg{head: away.ID} })
	if m.items[m.mainCur].msg.ID != roots[0].ID || readPosition(t, s, "aviral", "ops") != live.ID {
		t.Fatalf("scrolled up: the selection or the position moved")
	}
	rows := strings.Split(mainColumn(m), "\n")
	if pill := rows[len(rows)-4]; !strings.Contains(pill, "↓ 1 new") { // the list's last row, above the composer
		t.Fatalf("no ↓ 1 new at the bottom edge: %q\n%s", pill, mainColumn(m))
	}
	press(m, "G")
	if strings.Contains(mainColumn(m), "↓") || readPosition(t, s, "aviral", "ops") != away.ID {
		t.Fatalf("G did not clear ↓ and read the post:\n%s", mainColumn(m))
	}
	// Scrolling clears it too.
	press(m, "gg")
	again := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/judge", Text: "one more"})
	drain(m, func() tea.Msg { return liveMsg{head: again.ID} })
	if !strings.Contains(mainColumn(m), "↓ 1 new") {
		t.Fatal("no ↓ for the second arrival")
	}
	press(m, "j")
	if strings.Contains(mainColumn(m), "↓") {
		t.Fatal("scrolling did not clear ↓")
	}

	// The thread pane: at its bottom it follows; scrolled up it says ↓.
	press(m, "G", "enter")
	var last bus.Message
	for i := range 8 {
		last = post(t, s, bus.PostInput{Re: again.ID, Author: "aviral/captain", Text: fmt.Sprintf("reply %d with enough words to wrap a little", i)})
		drain(m, func() tea.Msg { return liveMsg{head: last.ID} })
	}
	if m.thread[m.threadCur].ID != last.ID || !strings.Contains(threadColumn(m), "reply 7") {
		t.Fatalf("the thread pane did not follow its bottom:\n%s", threadColumn(m))
	}
	press(m, "gg")
	late := post(t, s, bus.PostInput{Re: again.ID, Author: "aviral/judge", Text: "late reply"})
	drain(m, func() tea.Msg { return liveMsg{head: late.ID} })
	if !strings.Contains(threadColumn(m), "↓ 1 new") || m.threadCur != 0 {
		t.Fatalf("scrolled up, the thread pane lacks ↓ 1 new:\n%s", threadColumn(m))
	}
	press(m, "j")
	if strings.Contains(threadColumn(m), "↓") {
		t.Fatal("scrolling the thread did not clear ↓")
	}
}
