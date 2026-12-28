package bustest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func RunDispatchScope(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	for _, a := range []string{"ana/commander", "ana/captain-x", "ana/captain-y"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	floor := ok(q.DispatchFloor(ctx)).get(t)
	for _, target := range []string{"commander", "captain-x", "captain-y"} {
		post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "@" + target + " status?", Mentions: []string{"ana/" + target}})
	}
	if n := ok(q.QueueDispatch(ctx, floor)).get(t); n != 3 {
		t.Fatalf("queued %d jobs, want 3", n)
	}
	lab := bus.DispatchScope(func(j bus.DispatchJob) bool { return strings.HasSuffix(j.Actor, "/commander") })
	others := bus.DispatchScope(func(j bus.DispatchJob) bool { return !lab(j) })
	open := func(name string, scope bus.DispatchScope, want int) {
		t.Helper()
		if got := ok(bus.CountDispatch(ctx, q, scope)).get(t); got != want {
			t.Fatalf("%s = %d, want %d", name, got, want)
		}
	}
	open("open, every actor", nil, 3)
	open("open, lab", lab, 1)
	open("open, others", others, 2)

	first := ok(bus.ClaimDispatch(ctx, q, 1, time.Hour, others)).get(t)
	if len(first) != 1 || first[0].Actor != "ana/captain-x" || first[0].Channel != "general" {
		t.Fatalf("others's first claim = %+v, want captain-x past the commander's earlier job", first)
	}
	rest := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, others)).get(t)
	if len(rest) != 1 || rest[0].Actor != "ana/captain-y" {
		t.Fatalf("others's second claim = %+v", rest)
	}
	if again := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, others)).get(t); len(again) != 0 {
		t.Fatalf("others claimed %+v, which it must leave to the lab", again)
	}
	if taken := ok(q.TakeDispatch(ctx, first[0].ID, time.Hour)).get(t); taken {
		t.Fatal("a running job was taken twice")
	}
	open("open, others, while its jobs run", others, 2)
	open("open, lab, still waiting", lab, 1)

	mine := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, lab)).get(t)
	if len(mine) != 1 || mine[0].Actor != "ana/commander" || mine[0].Tries != 1 {
		t.Fatalf("lab claimed %+v", mine)
	}
	open("open, every actor, all running", nil, 3)

	noErr(t, q.RenewDispatch(ctx, mine[0].ID, -time.Second))
	if again := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, lab)).get(t); len(again) != 1 || again[0].Tries != 2 {
		t.Fatalf("after the lease lapsed lab claimed %+v", again)
	}
}

func RunDispatchRace(t *testing.T, s bus.Store, a, b bus.DispatchQueue) {
	ctx := context.Background()
	noErr(t, s.RegisterActor(ctx, "ana/commander", ""))
	floor := ok(a.DispatchFloor(ctx)).get(t)
	const tags = 20
	for range tags {
		post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "@commander status?", Mentions: []string{"ana/commander"}})
	}
	ok(a.QueueDispatch(ctx, floor)).get(t)
	if n := ok(b.QueueDispatch(ctx, floor)).get(t); n != 0 {
		t.Fatalf("the second dispatcher queued %d of the same tags again", n)
	}
	type claim struct {
		jobs []bus.DispatchJob
		err  error
	}
	claims := make(chan claim)
	for _, q := range []bus.DispatchQueue{a, b} {
		go func() {
			jobs, err := bus.ClaimDispatch(ctx, q, tags, time.Hour, nil)
			claims <- claim{jobs, err}
		}()
	}
	owned := map[int64]bool{}
	for range 2 {
		c := <-claims
		noErr(t, c.err)
		for _, j := range c.jobs {
			if owned[j.ID] {
				t.Fatalf("both dispatchers took job %d", j.ID)
			}
			owned[j.ID] = true
		}
	}
	if len(owned) != tags {
		t.Fatalf("%d of %d jobs were taken", len(owned), tags)
	}
}

func RunCommanderConversation(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	for _, a := range []string{"ana/commander", "ana/captain-x"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	for _, chat := range []string{bus.CommanderChannel, bus.CommanderChat("Mission Control")} {
		t.Run(chat, func(t *testing.T) { runCommanderChat(t, s, q, chat) })
	}
}

func runCommanderChat(t *testing.T, s bus.Store, q bus.DispatchQueue, chat string) {
	ctx := context.Background()
	floor := ok(q.DispatchFloor(ctx)).get(t)
	top := post(t, s, bus.PostInput{Channel: chat, Author: "ana", Text: "what's running?"})
	post(t, s, bus.PostInput{Channel: chat, Author: "ana/captain-x", Text: "S02 is green"})
	post(t, s, bus.PostInput{Channel: chat, Author: "bo", Text: "hello?"})
	post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "lunch?"})
	post(t, s, bus.PostInput{Channel: chat, Re: top.ID, Author: "ana", Text: "who owns it?"})
	tag := post(t, s, bus.PostInput{Channel: chat, Re: top.ID, Author: "ana", Text: "@commander anything blocking?", Mentions: []string{"ana/commander"}})
	next := post(t, s, bus.PostInput{Channel: chat, Author: "ana", Text: "and the deploy?"})
	if n := ok(q.QueueDispatch(ctx, floor)).get(t); n != 3 {
		t.Fatalf("queued %d jobs, want 3", n)
	}
	jobs := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, nil)).get(t)
	want := []bus.DispatchJob{{Actor: "ana/commander", Thread: 0, Message: top.ID}, {Actor: "ana/commander", Thread: top.ID, Message: tag.ID}}
	if len(jobs) != 2 || jobs[0].Actor != want[0].Actor || jobs[0].Thread != 0 || jobs[0].Message != top.ID ||
		jobs[1].Actor != want[1].Actor || jobs[1].Thread != top.ID || jobs[1].Message != tag.ID {
		t.Fatalf("claimed %+v, want %+v while the next top-level post waits its turn", jobs, want)
	}
	noErr(t, q.SetDispatchSession(ctx, bus.DispatchSession{Actor: "ana/commander", Harness: "pi", Session: "s1", LastMessage: top.ID}))
	noErr(t, q.EndDispatch(ctx, jobs[0].ID, "done", ""))
	rest := ok(bus.ClaimDispatch(ctx, q, 10, time.Hour, nil)).get(t)
	if len(rest) != 1 || rest[0].Thread != 0 || rest[0].Message != next.ID {
		t.Fatalf("claimed %+v, want the next top-level post", rest)
	}
	noErr(t, q.EndDispatch(ctx, rest[0].ID, "done", ""))
	if got := ok(q.DispatchSession(ctx, "ana/commander", 0)).get(t); got.Session != "s1" || got.LastMessage != top.ID {
		t.Fatalf("top-level session = %+v", got)
	}
}

func RunThreadReplies(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	floor := ok(q.DispatchFloor(ctx)).get(t)
	root := post(t, s, bus.PostInput{Channel: "m/dotfiles/x", Author: "ana/captain-x", Text: "S01 Build", Unfollowed: true})
	post(t, s, bus.PostInput{Re: root.ID, Author: "ana/trooper-x-1", Text: "on it"})
	wakes := func(name string, m bus.Message, want ...string) {
		t.Helper()
		ok(q.QueueDispatch(ctx, floor)).get(t)
		var got []string
		for _, j := range ok(q.DispatchJobs(ctx)).get(t) {
			if j.Message == m.ID {
				got = append(got, j.Actor)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s woke %v, want %v", name, got, want)
		}
	}
	reply := func(text string, mentions ...string) bus.Message {
		t.Helper()
		return post(t, s, bus.PostInput{Re: root.ID, Author: "ana", Text: text, Mentions: mentions})
	}
	wakes("an untagged reply", reply("why this way?"), "ana/trooper-x-1")
	wakes("a reply that tags the captain", reply("@captain your call?", "ana/captain-x"), "ana/captain-x")
	wakes("an untagged reply after the captain was tagged", reply("and now?"), "ana/captain-x", "ana/trooper-x-1")
	wakes("a reply that tags the trooper", reply("@trooper-1 go on", "ana/trooper-x-1"), "ana/trooper-x-1")
}

func RunCommanderReport(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	for _, a := range []string{"ana/commander", "ana/captain-y"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	floor := ok(q.DispatchFloor(ctx)).get(t)
	wakes := func(name string, m bus.Message, want ...string) {
		t.Helper()
		ok(q.QueueDispatch(ctx, floor)).get(t)
		ok(q.QueueDispatch(ctx, floor)).get(t)
		var got []string
		for _, j := range ok(q.DispatchJobs(ctx)).get(t) {
			if j.Message == m.ID {
				got = append(got, j.Actor)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s woke %v, want %v", name, got, want)
		}
	}
	report := post(t, s, bus.PostInput{Channel: "commander", Author: "ana/commander", Text: "C01 needs your review"})
	wakes("Cody's report", report)
	wakes("an untagged reply under it", post(t, s, bus.PostInput{Re: report.ID, Author: "ana", Text: "approve it"}), "ana/commander")
	wakes("an agent's reply under it", post(t, s, bus.PostInput{Re: report.ID, Author: "ana/captain-y", Text: "done"}))
	mine := post(t, s, bus.PostInput{Channel: "commander", Author: "ana", Text: "a note to myself"})
	ok(q.QueueDispatch(ctx, floor)).get(t)
	wakes("an untagged reply under a person's post", post(t, s, bus.PostInput{Re: mine.ID, Author: "ana", Text: "and another"}))
	other := post(t, s, bus.PostInput{Channel: "commander", Author: "ana/captain-y", Text: "S01 is green"})
	wakes("an untagged reply under a captain's post", post(t, s, bus.PostInput{Re: other.ID, Author: "ana", Text: "good"}), "ana/captain-y")
}
