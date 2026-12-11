package sqlitebus

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestTagsSeparateGeneralInbox(t *testing.T) {
	ctx := context.Background()
	s := open(t, filepath.Join(t.TempDir(), "bus.db"))
	for _, actor := range []string{"human", "human/captain"} {
		if err := s.Follow(ctx, actor, bus.FollowTarget{Channel: "ops"}); err != nil {
			t.Fatal(err)
		}
	}
	post := func(in bus.PostInput) bus.Message {
		t.Helper()
		in.Author, in.Channel = "human/trooper", "ops"
		result, err := s.Post(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return result.Message
	}
	root := post(bus.PostInput{Text: "Please check", Mentions: []string{"human", "human/captain"}})
	reply := post(bus.PostInput{Re: root.ID, Text: "Details"})
	entries := func(q bus.InboxQuery) []bus.InboxEntry {
		t.Helper()
		got, err := s.Inbox(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, reason := range []string{"", bus.ReasonMention, bus.ReasonChannel} {
		if got := entries(bus.InboxQuery{Actor: "human", Reason: reason}); len(got) != 0 {
			t.Fatalf("ordinary human inbox %q: %+v", reason, got)
		}
	}
	if got := entries(bus.InboxQuery{Actor: "human", Tags: true, UnreadOnly: true}); len(got) != 2 || got[0].Message.ID != root.ID || got[1].Message.ID != reply.ID {
		t.Fatalf("tagged root must follow replies: %+v", got)
	}
	if got := entries(bus.InboxQuery{Actor: "human/captain"}); len(got) != 2 || got[0].Reason != bus.ReasonMention || got[1].Reason != bus.ReasonThread {
		t.Fatalf("agent reasons changed: %+v", got)
	}
	for _, reason := range []string{bus.ReasonDecision, bus.ReasonFailure, bus.ReasonCheckpoint} {
		event := post(bus.PostInput{Re: root.ID, Text: reason, Mentions: []string{"human", "human/captain"}, Labels: map[string]string{"mission.reason": reason}, Reserved: true})
		for _, actor := range []string{"human", "human/captain"} {
			if got := entries(bus.InboxQuery{Actor: actor, Reason: reason}); len(got) != 1 || got[0].Message.ID != event.ID {
				t.Fatalf("reserved %s must beat mention/thread/channel for %s: %+v", reason, actor, got)
			}
		}
	}
	post(bus.PostInput{Text: "Not a reserved decision", Mentions: []string{"human"}, Labels: map[string]string{"kind": "decision"}})
	if got := entries(bus.InboxQuery{Actor: "human"}); len(got) != 3 {
		t.Fatalf("human inbox must contain only reserved events: %+v", got)
	}
	for _, tc := range []struct {
		reserved bool
		reason   string
		want     error
	}{{false, bus.ReasonDecision, bus.ErrReservedLabel}, {true, "urgent", bus.ErrInvalid}} {
		_, err := s.Post(ctx, bus.PostInput{Channel: "ops", Author: "human/trooper", Text: "Invalid", Labels: map[string]string{"mission.reason": tc.reason}, Reserved: tc.reserved})
		if !errors.Is(err, tc.want) {
			t.Fatalf("reserved=%v reason=%s: %v", tc.reserved, tc.reason, err)
		}
	}
}

func TestTagsMigrationKeepsReadMarks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{schemaVersionTable, migrations[0], `
INSERT INTO schema_version VALUES (1, '2026-01-01T00:00:00.000000000Z');
INSERT INTO actors VALUES ('human', '', '2026-01-01T00:00:00.000000000Z', '2026-01-01T00:00:00.000000000Z');
INSERT INTO actors VALUES ('human/trooper', '', '2026-01-01T00:00:00.000000000Z', '2026-01-01T00:00:00.000000000Z');
INSERT INTO channels VALUES ('ops', 0, 'human/trooper', '2026-01-01T00:00:00.000000000Z');
INSERT INTO messages(id, channel, author, text, created_at) VALUES (1, 'ops', 'human/trooper', 'Legacy mention', '2026-01-01T00:00:00.000000000Z');
INSERT INTO mentions VALUES (1, 'human');
INSERT INTO inbox VALUES ('human', 1, 'mention', '2026-01-02T00:00:00.000000000Z');
`} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := open(t, path)
	ctx := context.Background()
	got, err := s.Inbox(ctx, bus.InboxQuery{Actor: "human", Tags: true})
	if err != nil || len(got) != 1 || got[0].ReadAt == nil || got[0].Message.ID != 1 {
		t.Fatalf("migration must keep the read tagged root: %+v %v", got, err)
	}
	reply, err := s.Post(ctx, bus.PostInput{Re: 1, Author: "human/trooper", Text: "New reply"})
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.Inbox(ctx, bus.InboxQuery{Actor: "human", Tags: true, UnreadOnly: true})
	if err != nil || len(got) != 1 || got[0].Message.ID != reply.Message.ID {
		t.Fatalf("legacy tag must follow future replies: %+v %v", got, err)
	}
}
