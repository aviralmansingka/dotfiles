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

type wakes struct {
	t     *testing.T
	s     bus.Store
	q     bus.DispatchQueue
	floor int64
}

func waking(t *testing.T, s bus.Store, q bus.DispatchQueue) wakes {
	t.Helper()
	return wakes{t, s, q, ok(q.DispatchFloor(context.Background())).get(t)}
}

func (w wakes) want(name string, m bus.Message, want ...string) {
	w.t.Helper()
	ctx := context.Background()
	ok(w.q.QueueDispatch(ctx, w.floor)).get(w.t)
	var got, unread []string
	for _, j := range ok(w.q.DispatchJobs(ctx)).get(w.t) {
		if j.Message == m.ID {
			got = append(got, j.Actor)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		w.t.Fatalf("%s woke %v, want %v", name, got, want)
	}
	if len(m.Mentions) > 0 {
		return
	}
	for _, a := range ok(w.s.Actors(ctx)).get(w.t) {
		if !bus.IsAgent(a.ID) {
			continue
		}
		for _, e := range ok(w.s.Inbox(ctx, bus.InboxQuery{Actor: a.ID, UnreadOnly: true, Tags: true, After: m.ID - 1})).get(w.t) {
			if e.Message.ID == m.ID {
				unread = append(unread, a.ID)
			}
		}
	}
	slices.Sort(unread)
	if !slices.Equal(unread, want) {
		w.t.Fatalf("%s shows as unread to %v, want %v", name, unread, want)
	}
}

func RunThreadReplies(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	w := waking(t, s, q)
	root := post(t, s, bus.PostInput{Channel: "m/dotfiles/demo", Author: "ana/captain-demo", Text: "S01 Build", Unfollowed: true})
	noErr(t, s.Hold(ctx, "ana/captain-demo", root.ID, "ana/trooper-demo-1"))
	post(t, s, bus.PostInput{Re: root.ID, Author: "ana/trooper-demo-1", Text: "on it"})
	reply := func(text string, mentions ...string) bus.Message {
		t.Helper()
		return post(t, s, bus.PostInput{Re: root.ID, Author: "ana", Text: text, Mentions: mentions})
	}
	w.want("an untagged reply", reply("why this way?"), "ana/trooper-demo-1")
	w.want("a reply that tags the captain", reply("@captain your call?", "ana/captain-demo"), "ana/captain-demo")
	w.want("an untagged reply after the captain was tagged", reply("and now?"), "ana/captain-demo")
	w.want("a reply that tags the trooper", reply("@trooper-1 go on", "ana/trooper-demo-1"), "ana/trooper-demo-1")
	w.want("an untagged reply after the trooper was tagged", reply("faster?"), "ana/trooper-demo-1")
}

func RunMissionAddressee(t *testing.T, s bus.Store, q bus.DispatchQueue) {
	ctx := context.Background()
	const channel = "m/dotfiles/demo"
	for _, a := range []string{"ana/commander", "bo", "bo/commander", "ana/trooper-demo-1", "ana/trooper-demo-2"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	w := waking(t, s, q)
	says := func(in bus.PostInput) bus.Message {
		t.Helper()
		if in.Re == 0 && in.Channel == "" {
			in.Channel = channel
		}
		if in.Author == "" {
			in.Author = "ana"
		}
		if in.Text == "" {
			in.Text = "how is it going?"
		}
		return post(t, s, in)
	}
	would := func(name, author string, thread int64, want string) {
		t.Helper()
		if got := ok(s.Addressee(ctx, author, channel, thread)).get(t); got != want {
			t.Fatalf("%s goes to %q, want %q", name, got, want)
		}
	}

	would("before the start", "ana", 0, "ana/commander")
	early := says(bus.PostInput{})
	w.want("a message before the start", early, "ana/commander")
	w.want("a reply before the start", says(bus.PostInput{Re: early.ID}), "ana/commander")

	event := says(bus.PostInput{Author: "ana/captain-demo", Text: "started: dotfiles/demo", Reserved: true, Labels: map[string]string{"kind": "event", "mission.event": "started"}})
	w.want("a ledger post", event)
	would("a top-level message", "ana", 0, "ana/captain-demo")
	top := says(bus.PostInput{})
	w.want("a top-level message", top, "ana/captain-demo")
	w.want("a reply under it", says(bus.PostInput{Re: top.ID}), "ana/captain-demo")
	w.want("a scheduled message", says(bus.PostInput{Reserved: true, Labels: map[string]string{bus.LabelSchedule: "s1"}}), "ana/captain-demo")
	w.want("a reply to the ledger", says(bus.PostInput{Re: event.ID}), "ana/captain-demo")

	step := says(bus.PostInput{Author: "ana/captain-demo", Text: "S01 Build", Unfollowed: true})
	noErr(t, s.Follow(ctx, "ana/trooper-demo-1", bus.FollowTarget{Thread: step.ID}))
	noErr(t, s.Hold(ctx, "ana/captain-demo", step.ID, "ana/trooper-demo-1"))
	says(bus.PostInput{Re: step.ID, Author: "ana/trooper-demo-1", Text: "on it"})
	would("a reply to a working trooper", "ana", step.ID, "ana/trooper-demo-1")
	w.want("a reply to a working trooper", says(bus.PostInput{Re: step.ID}), "ana/trooper-demo-1")
	noErr(t, s.Hold(ctx, "ana/captain-demo", step.ID, "ana/trooper-demo-2"))
	w.want("a reply after another trooper claimed the step", says(bus.PostInput{Re: step.ID}), "ana/trooper-demo-2")
	noErr(t, s.Hold(ctx, "ana/captain-demo", step.ID, ""))
	would("a reply after the step finished", "ana", step.ID, "ana/captain-demo")
	w.want("a reply after the step finished", says(bus.PostInput{Re: step.ID}), "ana/captain-demo")
	w.want("a tag of a finished trooper", says(bus.PostInput{Re: step.ID, Text: "@trooper-1 why?", Mentions: []string{"ana/trooper-demo-1"}}), "ana/trooper-demo-1")
	w.want("a reply after that tag", says(bus.PostInput{Re: step.ID}), "ana/trooper-demo-1")
	noErr(t, s.Hold(ctx, "ana/captain-demo", step.ID, "ana/trooper-demo-2"))
	w.want("a reply after that tag, with another trooper at work", says(bus.PostInput{Re: step.ID}), "ana/trooper-demo-1")
	w.want("a tag of a person", says(bus.PostInput{Text: "@bo see this", Mentions: []string{"bo"}}))

	w.want("the captain's own post", says(bus.PostInput{Author: "ana/captain-demo"}))
	w.want("a trooper's reply", says(bus.PostInput{Author: "ana/trooper-demo-2", Re: step.ID}))
	for _, author := range []string{"bo", "slack.U7"} {
		would("a message by "+author, author, 0, "")
		w.want("a message by "+author, says(bus.PostInput{Author: author}))
		w.want("a step reply by "+author, says(bus.PostInput{Author: author, Re: step.ID}))
	}
	w.want("a mirrored comment", says(bus.PostInput{Mirrored: true}))
	w.want("a mirrored comment in a thread", says(bus.PostInput{Mirrored: true, Re: step.ID}))
	w.want("a message elsewhere", says(bus.PostInput{Channel: "general"}))
	would("a message elsewhere", "ana", 0, "ana/captain-demo")

	root := says(bus.PostInput{Author: "ana/captain-demo", Text: "S02 Ship", Unfollowed: true})
	question := says(bus.PostInput{Author: "ana/trooper-demo-2", Re: root.ID, Text: "A or B?"})
	answer := says(bus.PostInput{Re: root.ID, ReplyTo: question.ID, Text: "A", Reserved: true, Labels: map[string]string{"kind": "answer"}})
	w.want("an answer to a decision", answer, "ana/trooper-demo-2")
}

func RunLiveCaptain(t *testing.T, s bus.Store, q interface {
	bus.DispatchQueue
	SetPresence(ctx context.Context, actor string, ttl time.Duration) error
}) {
	ctx := context.Background()
	w := waking(t, s, q)
	post(t, s, bus.PostInput{Channel: "m/dotfiles/demo", Author: "ana/captain-demo", Text: "started"})
	noErr(t, q.SetPresence(ctx, "ana/captain-demo", time.Hour))
	m := post(t, s, bus.PostInput{Channel: "m/dotfiles/demo", Author: "ana", Text: "status?"})
	ok(q.QueueDispatch(ctx, w.floor)).get(t)
	if jobs := ok(q.DispatchJobs(ctx)).get(t); len(jobs) != 0 {
		t.Fatalf("a live captain was woken again: %+v", jobs)
	}
	tags := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana/captain-demo", UnreadOnly: true, Tags: true})).get(t)
	if len(tags) != 1 || tags[0].Message.ID != m.ID {
		t.Fatalf("a live captain reads %+v, want message %d once", tags, m.ID)
	}
	ok(s.MarkRead(ctx, "ana/captain-demo", []int64{m.ID})).get(t)
	noErr(t, q.SetPresence(ctx, "ana/captain-demo", 0))
	if n := ok(q.QueueDispatch(ctx, w.floor)).get(t); n != 0 {
		t.Fatalf("a message the captain has read queued %d jobs", n)
	}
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
