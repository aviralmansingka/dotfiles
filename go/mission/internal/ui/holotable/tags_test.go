package holotable

import (
	"context"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestTagsGroupsUnreadRootsAndRepliesForEveryActor(t *testing.T) {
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
			press(m, "enter", "t")
			entries, err := s.Inbox(context.Background(), bus.InboxQuery{Actor: actor, Tags: true, UnreadOnly: true})
			if err != nil || len(entries) != 2 || m.threadsUnread != 1 || len(m.items) != 1 || m.items[0].msg.ID != urgent.ID {
				t.Fatalf("drawing tagged root and reply: entries %+v, rows %+v, error %v", entries, m.items, err)
			}
		})
	}
}

func TestInboxReasonChipsIncludeMissionReasons(t *testing.T) {
	for _, reason := range []string{bus.ReasonDecision, bus.ReasonFailure, bus.ReasonCheckpoint} {
		t.Run(reason, func(t *testing.T) {
			s := tempStore(t)
			post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
			root := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: reason, Mentions: []string{"aviral"}, Reserved: true, Labels: map[string]string{"mission.reason": reason}})
			m := open(t, s, "aviral", 160, 45)
			press(m, "gi", "/", "reason:"+reason, "enter")
			if len(m.items) != 1 || m.items[0].msg.ID != root.ID || m.items[0].reason != reason {
				t.Fatalf("%s chip: %+v", reason, m.items)
			}
		})
	}
}
