package holotable

import (
	"context"
	"fmt"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestS04ReadOnDrawRefreshesRetainedView(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"inbox", "unread inbox", "threads"} {
		t.Run(name, func(t *testing.T) {
			s := tempStore(t)
			root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "first root"})
			reply := post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "first reply"})
			otherRoot := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "second root"})
			otherReply := post(t, s, bus.PostInput{Re: otherRoot.ID, Author: "other", Text: "second reply"})
			m := open(t, s, "aviral", 160, 45)
			press(m, "gi", " F3")
			if name == "unread inbox" {
				press(m, " Fu")
			} else if name == "threads" {
				press(m, "ctrl+h")
				selectSide(t, m, "Tags")
				press(m, "enter")
			}
			loc, selected := m.view, m.items[m.mainCur].msg.ID
			flip(m) // retain the list; do not navigate into its channel
			if m.view != loc || !m.threadOpen || m.threadID != selected || m.thread[0].ID != root.ID {
				t.Fatalf("read refresh disrupted the active view or flyout: %s, thread %d", m.Location(), m.threadID)
			}
			if inboxEntry(t, s, reply.ID).ReadAt == nil || inboxEntry(t, s, otherReply.ID).ReadAt != nil || m.threadsUnread != 1 {
				t.Fatal("read-on-draw must mark only the drawn thread")
			}
			if name == "inbox" {
				if len(m.items) != 2 || m.mainCur != 1 || m.items[m.mainCur].msg.ID != selected || m.items[1].unread || m.items[0].msg.ID != otherReply.ID {
					t.Fatalf("read flags, unread-first ordering, or retained selection stale: cursor %d, items %+v", m.mainCur, m.items)
				}
			} else {
				want := otherReply.ID
				if name == "threads" {
					want = otherRoot.ID
				}
				if len(m.items) != 1 || m.mainCur != 0 || m.items[0].msg.ID != want {
					t.Fatalf("read row remains in filtered view: %+v", m.items)
				}
				// With the former selection removed, another deliberate open
				// reads the remaining row, then leaves an empty, valid list.
				flip(m)
				flip(m)
				if len(m.items) != 0 || m.mainCur != 0 || !m.threadOpen || m.thread[0].ID != otherRoot.ID {
					t.Fatalf("empty-list refresh disrupted reading: items %+v, cursor %d", m.items, m.mainCur)
				}
			}
		})
	}
}

func TestS04ReadOnDrawUpdatesRetainedUnseenCount(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "long thread"})
	for i := range 20 {
		post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: fmt.Sprintf("reply %d\nsecond line\nthird line", i)})
	}
	m := open(t, s, "aviral", 120, 24)
	press(m, "ctrl+h")
	selectSide(t, m, "Tags")
	press(m, "enter")
	flip(m)
	entries, err := s.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral", UnreadOnly: true, Reason: bus.ReasonThread})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 || len(entries) == 20 {
		t.Fatalf("setup must draw only part of the thread, %d unread", len(entries))
	}
	if len(m.items) != 1 || m.items[0].unseen != len(entries) || !m.items[0].unread || m.mainCur != 0 || m.threadID != root.ID || !m.threadOpen {
		t.Fatalf("retained count or selection stale: %d unread, items %+v", len(entries), m.items)
	}
}

func TestS04UnfollowRefreshesRetainedThreadsMembership(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "register actor"})
	root := post(t, s, bus.PostInput{Channel: "general", Author: "other", Text: "mention-only thread"})
	mention := post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "mention", Mentions: []string{"aviral"}})
	if err := s.Follow(context.Background(), "aviral", bus.FollowTarget{Thread: root.ID}); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral", 120, 35)
	press(m, "ctrl+h")
	selectSide(t, m, "Tags")
	press(m, "enter")
	if len(m.items) != 1 || m.items[0].msg.ID != root.ID {
		t.Fatal("setup: followed mention thread missing")
	}
	press(m, " f")
	if m.view.kind != entryThreads || len(m.items) != 0 || m.mainCur != 0 || m.threadsUnread != 0 || m.threadOpen {
		t.Fatalf("unfollow retained an ineligible thread or changed view: %s, items %+v", m.Location(), m.items)
	}
	if err := s.Follow(context.Background(), "aviral", bus.FollowTarget{Thread: root.ID}); err != nil {
		t.Fatal(err)
	}
	if inboxEntry(t, s, mention.ID).ReadAt != nil {
		t.Fatal("unfollow must not mark the mention read")
	}
}
