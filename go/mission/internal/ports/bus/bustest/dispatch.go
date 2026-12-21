package bustest

import (
	"context"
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
	lab := bus.DispatchScope(func(a string) bool { return strings.HasSuffix(a, "/commander") })
	cloud := bus.DispatchScope(func(a string) bool { return !lab(a) })
	count := func(name string, f func(context.Context, bus.DispatchScope) (int, error), scope bus.DispatchScope, want int) {
		t.Helper()
		if got := ok(f(ctx, scope)).get(t); got != want {
			t.Fatalf("%s = %d, want %d", name, got, want)
		}
	}
	count("open, every actor", q.DispatchOpen, nil, 3)
	count("queued, lab", q.DispatchQueued, lab, 1)
	count("queued, cloud", q.DispatchQueued, cloud, 2)

	first := ok(q.ClaimDispatch(ctx, 1, time.Hour, cloud)).get(t)
	if len(first) != 1 || first[0].Actor != "ana/captain-x" {
		t.Fatalf("cloud's first claim = %+v, want captain-x past the commander's earlier job", first)
	}
	rest := ok(q.ClaimDispatch(ctx, 10, time.Hour, cloud)).get(t)
	if len(rest) != 1 || rest[0].Actor != "ana/captain-y" {
		t.Fatalf("cloud's second claim = %+v", rest)
	}
	if again := ok(q.ClaimDispatch(ctx, 10, time.Hour, cloud)).get(t); len(again) != 0 {
		t.Fatalf("cloud claimed %+v, which it must leave to the lab", again)
	}
	count("queued, cloud, after its claims", q.DispatchQueued, cloud, 0)
	count("open, cloud, while its jobs run", q.DispatchOpen, cloud, 2)
	count("queued, lab, still waiting", q.DispatchQueued, lab, 1)

	mine := ok(q.ClaimDispatch(ctx, 10, time.Hour, lab)).get(t)
	if len(mine) != 1 || mine[0].Actor != "ana/commander" || mine[0].Tries != 1 {
		t.Fatalf("lab claimed %+v", mine)
	}
	count("queued, every actor", q.DispatchQueued, nil, 0)
	count("open, every actor, all running", q.DispatchOpen, nil, 3)
}

func RunCommanderConversation(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	for _, a := range []string{"ana/commander", "ana/captain-x"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	floor := ok(q.DispatchFloor(ctx)).get(t)
	top := post(t, s, bus.PostInput{Channel: "commander", Author: "ana", Text: "what's running?"})
	post(t, s, bus.PostInput{Channel: "commander", Author: "ana/captain-x", Text: "S02 is green"})
	post(t, s, bus.PostInput{Channel: "commander", Author: "bo", Text: "hello?"})
	post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "lunch?"})
	post(t, s, bus.PostInput{Channel: "commander", Re: top.ID, Author: "ana", Text: "who owns it?"})
	tag := post(t, s, bus.PostInput{Channel: "commander", Re: top.ID, Author: "ana", Text: "@commander anything blocking?", Mentions: []string{"ana/commander"}})
	next := post(t, s, bus.PostInput{Channel: "commander", Author: "ana", Text: "and the deploy?"})
	if n := ok(q.QueueDispatch(ctx, floor)).get(t); n != 3 {
		t.Fatalf("queued %d jobs, want 3", n)
	}
	jobs := ok(q.ClaimDispatch(ctx, 10, time.Hour, nil)).get(t)
	want := []bus.DispatchJob{{Actor: "ana/commander", Thread: 0, Message: top.ID}, {Actor: "ana/commander", Thread: top.ID, Message: tag.ID}}
	if len(jobs) != 2 || jobs[0].Actor != want[0].Actor || jobs[0].Thread != 0 || jobs[0].Message != top.ID ||
		jobs[1].Actor != want[1].Actor || jobs[1].Thread != top.ID || jobs[1].Message != tag.ID {
		t.Fatalf("claimed %+v, want %+v while the next top-level post waits its turn", jobs, want)
	}
	noErr(t, q.SetDispatchSession(ctx, bus.DispatchSession{Actor: "ana/commander", Harness: "pi", Session: "s1", LastMessage: top.ID}))
	noErr(t, q.EndDispatch(ctx, jobs[0].ID, "done", ""))
	rest := ok(q.ClaimDispatch(ctx, 10, time.Hour, nil)).get(t)
	if len(rest) != 1 || rest[0].Thread != 0 || rest[0].Message != next.ID {
		t.Fatalf("claimed %+v, want the next top-level post", rest)
	}
	if got := ok(q.DispatchSession(ctx, "ana/commander", 0)).get(t); got.Session != "s1" || got.LastMessage != top.ID {
		t.Fatalf("top-level session = %+v", got)
	}
}
