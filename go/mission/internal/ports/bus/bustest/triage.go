package bustest

import (
	"context"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func inboxIDs(t *testing.T, s bus.Store, q bus.InboxQuery) []int64 {
	t.Helper()
	var out []int64
	for _, e := range ok(s.Inbox(context.Background(), q)).get(t) {
		out = append(out, e.Message.ID)
	}
	return out
}

func inboxSnoozeAndDone(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	noErr(t, s.RegisterActor(ctx, "bo", ""))
	a := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "@bo one", Mentions: []string{"bo"}})
	b := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "@bo two", Mentions: []string{"bo"}})
	c := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "@bo three", Mentions: []string{"bo"}})
	mentions := bus.InboxQuery{Actor: "bo", Reason: bus.ReasonMention, Tags: true}
	if got := inboxIDs(t, s, mentions); !eq(got, []int64{a.ID, b.ID, c.ID}) {
		t.Fatalf("a person's tagged mentions = %v", got)
	}
	if n := ok(s.MarkRead(ctx, "bo", []int64{a.ID, b.ID})).get(t); n != 2 {
		t.Fatalf("MarkRead = %d", n)
	}

	if n := ok(s.Snooze(ctx, "bo", []int64{a.ID}, time.Now().Add(time.Hour))).get(t); n != 1 {
		t.Fatalf("Snooze = %d", n)
	}
	if n := ok(s.Done(ctx, "bo", []int64{b.ID}, true)).get(t); n != 1 {
		t.Fatalf("Done = %d", n)
	}
	if n := ok(s.Done(ctx, "bo", []int64{b.ID}, true)).get(t); n != 0 {
		t.Fatalf("Done repeated = %d", n)
	}
	if got := inboxIDs(t, s, mentions); !eq(got, []int64{c.ID}) {
		t.Fatalf("visible while snoozed = %v", got)
	}
	snoozed := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "bo", Snoozed: true})).get(t)
	if len(snoozed) != 1 || snoozed[0].Message.ID != a.ID || snoozed[0].Snoozed == nil || snoozed[0].ReadAt != nil {
		t.Fatalf("snoozed = %+v", snoozed)
	}
	done := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "bo", Done: true})).get(t)
	if len(done) != 1 || done[0].Message.ID != b.ID || done[0].DoneAt == nil || done[0].ReadAt == nil {
		t.Fatalf("done = %+v", done)
	}

	due := time.Now().Add(50 * time.Millisecond)
	ok(s.Snooze(ctx, "bo", []int64{a.ID}, due)).get(t)
	time.Sleep(time.Until(due) + 50*time.Millisecond)
	unread := inboxIDs(t, s, bus.InboxQuery{Actor: "bo", Reason: bus.ReasonMention, Tags: true, UnreadOnly: true})
	if !eq(unread, []int64{a.ID, c.ID}) {
		t.Fatalf("a due snooze did not come back unread: %v", unread)
	}

	noErr(t, ok(s.Done(ctx, "bo", []int64{b.ID}, false)).err)
	ok(s.Snooze(ctx, "bo", []int64{c.ID}, time.Now().Add(time.Hour))).get(t)
	if got := inboxIDs(t, s, mentions); !eq(got, []int64{a.ID, b.ID}) {
		t.Fatalf("after undo and a long snooze = %v", got)
	}
	if n := ok(s.Snooze(ctx, "bo", []int64{c.ID}, time.Time{})).get(t); n != 1 {
		t.Fatalf("wake = %d", n)
	}
	if got := inboxIDs(t, s, mentions); !eq(got, []int64{a.ID, b.ID, c.ID}) {
		t.Fatalf("after wake = %v", got)
	}
	if n := ok(s.Snooze(ctx, "ana", []int64{c.ID}, time.Now().Add(time.Hour))).get(t); n != 0 {
		t.Fatalf("snoozed another actor's entry: %d", n)
	}
}

func inboxWaitWakesOnSnoozeDue(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	noErr(t, s.RegisterActor(ctx, "bo", ""))
	a := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "@bo one", Mentions: []string{"bo"}})
	start := time.Now()
	ok(s.Snooze(ctx, "bo", []int64{a.ID}, start.Add(400*time.Millisecond))).get(t)
	q := bus.InboxQuery{Actor: "bo", Reason: bus.ReasonMention, Tags: true, UnreadOnly: true}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	got := ok(bus.WaitInbox(waitCtx, s, q)).get(t)
	if len(got) != 1 || got[0].Message.ID != a.ID {
		t.Fatalf("WaitInbox after a snooze came due = %+v", got)
	}
	if took := time.Since(start); took < 300*time.Millisecond || took > 3*time.Second {
		t.Fatalf("WaitInbox woke after %s for a snooze due in 400ms", took)
	}
}
