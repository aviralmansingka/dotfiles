package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestWatchedThreadsListWithUnreadCounts(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "deploy plan"})
	quiet := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "quiet thread"})
	posted := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "I only replied here"})
	post(t, s, bus.PostInput{Re: posted.ID, Author: "aviral", Text: "noted"})
	ctx := context.Background()
	for _, id := range []int64{root.ID, quiet.ID} {
		if err := s.Follow(ctx, "aviral", bus.FollowTarget{Thread: id}); err != nil {
			t.Fatal(err)
		}
	}
	post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "step one done"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "step two done"})
	m := open(t, s, "aviral", 120, 35)
	rows := strings.Join(sidebarRows(m), "\n")
	if !strings.Contains(rows, "★ thread #2") || !strings.Contains(rows, "★ thread #3") || strings.Contains(rows, "★ thread #4") {
		t.Fatalf("sidebar watches:\n%s", rows)
	}
	if line, _ := sideLine(m, "★ thread #2"); !strings.Contains(line, "2") {
		t.Fatalf("no unread count on %q", line)
	}
	selectSide(t, m, "Tags")
	press(m, "enter")
	if got := itemIDs(m); !slices.Equal(got, []int64{root.ID, quiet.ID}) || m.items[0].unseen != 2 || !m.items[0].watched || !m.items[1].watched {
		t.Fatalf("Tags = %v %+v", got, m.items)
	}
	if f := frameText(m); !strings.Contains(f, "messages   ★") || !strings.Contains(f, "2 unread messages") {
		t.Fatalf("Tags frame:\n%s", f)
	}

	press(m, "gc")
	press(m, "j")
	for m.side[m.sideCur].label != "# ops" {
		press(m, "j")
	}
	press(m, "enter")
	for m.items[m.mainCur].msg.ID != posted.ID {
		press(m, "j")
	}
	press(m, "f")
	if w, _ := s.Watches(ctx, "aviral"); !slices.Contains(w, bus.FollowTarget{Thread: posted.ID}) {
		t.Fatalf("f did not watch a thread followed by posting: %+v", w)
	}
	press(m, "f")
	if w, _ := s.Watches(ctx, "aviral"); slices.Contains(w, bus.FollowTarget{Thread: posted.ID}) {
		t.Fatalf("f did not unwatch: %+v", w)
	}
}

func TestWatchFromThePhoneSheetAndThreadsDrawer(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "deploy plan"})
	m := open(t, s, "aviral", 44, 32)
	m.focus = PaneMain
	m.openActions()
	var watch sheetItem
	for _, it := range m.actions.items {
		if strings.HasSuffix(it.label, "thread") && strings.Contains(it.label, "atch") {
			watch = it
		}
	}
	if watch.label != "Watch thread" {
		t.Fatalf("sheet = %+v", m.actions.items)
	}
	m.actions = nil
	drain(m, watch.act())
	post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "ready"})
	drain(m, m.loadSidebar())
	press(m, "\\")
	press(m, "3")
	if m.view.kind != entryThreads || len(m.items) != 1 || !m.items[0].watched || m.items[0].unseen != 1 {
		t.Fatalf("Threads drawer = %s %+v", m.Location(), m.items)
	}
	m.openActions()
	if !slices.ContainsFunc(m.actions.items, func(it sheetItem) bool { return it.label == "Unwatch thread" }) {
		t.Fatalf("sheet after watching = %+v", m.actions.items)
	}
	assertFrame(t, m, 44, 32)
}
