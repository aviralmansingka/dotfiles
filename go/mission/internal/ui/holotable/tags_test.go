package holotable

import (
	"context"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestTagsGroupsUnreadRootsAndRepliesForEveryActor(t *testing.T) {
	t.Parallel()
	for _, actor := range []string{"aviral", "aviral/captain"} {
		t.Run(actor, func(t *testing.T) {
			s := tempStore(t)
			post(t, s, bus.PostInput{Channel: "general", Author: actor, Text: "here"})
			root := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "tagged root", Mentions: []string{actor}})
			post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "untagged reply"})
			urgent := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "checkpoint", Mentions: []string{actor}, Reserved: true, Labels: map[string]string{"mission.reason": bus.ReasonCheckpoint}})
			post(t, s, bus.PostInput{Re: urgent.ID, Author: "other", Text: "failure", Mentions: []string{actor}, Reserved: true, Labels: map[string]string{"mission.reason": bus.ReasonFailure}})
			m := open(t, s, actor, 160, 45)
			if m.threadsUnread != 2 {
				t.Fatalf("tagged threads = %d", m.threadsUnread)
			}
			press(m, "ctrl+h")
			selectSide(t, m, "Tags")
			if m.Location() != "tags" || len(m.items) != 2 || m.items[0].msg.ID != root.ID || m.items[1].msg.ID != urgent.ID || m.items[0].unseen != 2 || m.items[1].unseen != 2 {
				t.Fatalf("tags: %s %+v", m.Location(), m.items)
			}
			if !strings.Contains(mainColumn(m), "2 unread messages") {
				t.Fatal("tagged roots must count as unread messages")
			}
			press(m, "enter")
			flip(m)
			entries, err := s.Inbox(context.Background(), bus.InboxQuery{Actor: actor, Tags: true, UnreadOnly: true})
			if err != nil || len(entries) != 2 || m.threadsUnread != 1 || len(m.items) != 1 || m.items[0].msg.ID != urgent.ID {
				t.Fatalf("drawing tagged root and reply: entries %+v, rows %+v, error %v", entries, m.items, err)
			}
		})
	}
}

func TestEventsStayOnBusButNotInChat(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "S01"})
	post(t, s, bus.PostInput{Channel: "general", Author: "captain", Text: "started", Labels: map[string]string{"kind": "event"}})
	events := []string{"tool-start", "tool-end", "claimed", "evidence", "completed"}
	for _, event := range events {
		post(t, s, bus.PostInput{Re: root.ID, Author: "captain", Text: event, Reserved: true, Labels: map[string]string{"kind": "event", "mission.event": event}})
	}
	m := open(t, s, "aviral", 160, 45)
	if m.threadsUnread != 0 || m.rootCounts["general"].n != 0 {
		t.Fatal("events created unread threads or channels")
	}
	progress := post(t, s, bus.PostInput{Re: root.ID, Author: "trooper", Text: "Tests for tool-start pass", Labels: map[string]string{"kind": "progress"}})
	tags := fetchItems(ctx, s, "aviral", view{kind: entryThreads})
	if len(tags.items) != 1 || tags.items[0].unseen != 1 {
		t.Fatalf("tags: %+v", tags)
	}
	m = open(t, s, "aviral", 160, 45)
	selectSide(t, m, "# general")
	press(m, "enter", "enter")
	if len(m.posts) != 2 || len(m.items) != 1 || m.items[0].replies != 1 || len(m.thread) != 2 || m.thread[1].ID != progress.ID {
		t.Fatalf("posts: %d, items: %+v, thread: %+v", len(m.posts), m.items, m.thread)
	}
	if msgs, err := s.Read(ctx, bus.ReadFilter{Thread: root.ID}); err != nil || len(msgs) != len(events)+2 {
		t.Fatalf("bus has %d messages, error: %v", len(msgs), err)
	}
}

func TestInboxReasonChipsIncludeMissionReasons(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{bus.ReasonDecision, bus.ReasonFailure, bus.ReasonCheckpoint} {
		t.Run(reason, func(t *testing.T) {
			s := tempStore(t)
			post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
			labels := map[string]string{"mission.reason": reason, "kind": "event"}
			if reason == bus.ReasonDecision {
				labels["kind"] = "decision"
			}
			root := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: reason, Mentions: []string{"aviral"}, Reserved: true, Labels: labels})
			m := open(t, s, "aviral", 160, 45)
			press(m, "gi", "/", "reason:"+reason, "enter")
			if len(m.items) != 1 || m.items[0].msg.ID != root.ID || m.items[0].reason != reason {
				t.Fatalf("%s chip: %+v", reason, m.items)
			}
		})
	}
}
