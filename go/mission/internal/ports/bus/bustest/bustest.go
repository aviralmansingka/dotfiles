package bustest

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

type Factory func(t *testing.T) (first bus.Store, open func(t *testing.T) bus.Store)

func Run(t *testing.T, f Factory) {
	cases := []struct {
		name string
		fn   func(*testing.T, Factory)
	}{
		{"PostCreatesChannelAndActor", postCreatesChannelAndActor},
		{"Threads", threads},
		{"ReadFiltersAndCursors", readFiltersAndCursors},
		{"SubtreeAndText", subtreeAndText},
		{"LabelsAndReservedConvention", labels},
		{"Idempotency", idempotency},
		{"Attachments", attachments},
		{"MentionResolution", mentionResolution},
		{"CrewNamesScopedToTheirMissionChannel", crewNamesScopedToTheirMissionChannel},
		{"InboxReadMarks", inbox},
		{"InboxSnoozeAndDone", inboxSnoozeAndDone},
		{"InboxWaitWakesOnSnoozeDue", inboxWaitWakesOnSnoozeDue},
		{"AgentRepliesWakeAgentsOnlyOnMention", agentRepliesWakeAgentsOnlyOnMention},
		{"RegisteredActorIsMentionable", registeredActorIsMentionable},
		{"ChannelsPrefixAndPrivate", channels},
		{"ArchiveKeepsHistoryAndRestores", archiveChannel},
		{"ChannelReadPositions", channelReadPositions},
		{"Follows", follows},
		{"Watches", watches},
		{"Validation", validation},
		{"Wait", wait},
		{"RevAdvancesOnEveryMutation", revAdvancesOnEveryMutation},
		{"WaitRevWakes", waitRevWakes},
		{"EditByAuthorOnly", editByAuthorOnly},
		{"EditRevisionConflict", editRevisionConflict},
		{"EditNewMentionReachesInbox", editNewMentionReachesInbox},
		{"DeleteTombstones", deleteTombstones},
		{"ReactToggleIdempotent", reactToggleIdempotent},
		{"LabelAfterPost", labelAfterPost},
		{"ConcurrentWriters", concurrentWriters},
		{"Schedules", schedules},
		{"ScheduleReachesOwnInbox", scheduleReachesOwnInbox},
		{"SlackLinks", slackLinks},
		{"TypingIsEphemeral", typingIsEphemeral},
		{"Search", search},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { c.fn(t, f) })
	}
}

type result[T any] struct {
	v   T
	err error
}

func ok[T any](v T, err error) result[T] { return result[T]{v, err} }

func (r result[T]) get(t *testing.T) T {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.v
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func post(t *testing.T, s bus.Store, in bus.PostInput) bus.Message {
	t.Helper()
	return ok(s.Post(context.Background(), in)).get(t).Message
}

func ids(ms []bus.Message) []int64 {
	out := make([]int64, len(ms))
	for i, m := range ms {
		out[i] = m.ID
	}
	return out
}

func eq(a, b []int64) bool { return fmt.Sprint(a) == fmt.Sprint(b) }

func postCreatesChannelAndActor(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain", AuthorName: "Captain", Text: "hello"})
	if m.ID <= 0 || m.Channel != "m/dotfiles/bus-store" || m.Author != "aviral/captain" || m.Re != 0 || m.CreatedAt.IsZero() {
		t.Fatalf("message = %+v", m)
	}
	chs := ok(s.Channels(ctx, bus.ChannelFilter{})).get(t)
	if len(chs) != 1 || chs[0].Path != "m/dotfiles/bus-store" || chs[0].CreatedBy != "aviral/captain" || chs[0].LastID != m.ID || chs[0].Count != 1 {
		t.Fatalf("channels = %+v", chs)
	}
	again := post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain", Text: "again"})
	as := ok(s.Actors(ctx)).get(t)
	if len(as) != 1 || as[0].ID != "aviral/captain" || as[0].Name != "Captain" || as[0].LastSeen.Before(as[0].FirstSeen) {
		t.Fatalf("actors = %+v", as)
	}
	if h := ok(s.Head(ctx)).get(t); h != again.ID || h <= m.ID {
		t.Fatalf("head = %d, first %d, second %d", h, m.ID, again.ID)
	}
}

func threads(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "root"})
	r1 := post(t, s, bus.PostInput{Re: root.ID, Author: "bo", Text: "r1"})
	r2 := post(t, s, bus.PostInput{Re: root.ID, ReplyTo: r1.ID, Author: "ana", Text: "r2"})
	quote := post(t, s, bus.PostInput{Channel: "elsewhere", ReplyTo: r1.ID, Author: "ana", Text: "a new root, quoting r1"})
	if r1.Re != root.ID || r1.Channel != "general" || r2.Re != root.ID || r2.ReplyTo != r1.ID {
		t.Fatalf("r1 = %+v, r2 = %+v", r1, r2)
	}
	if quote.Re != 0 || quote.Channel != "elsewhere" || quote.ReplyTo != r1.ID {
		t.Fatalf("quote altered thread membership: %+v", quote)
	}
	for _, anchor := range []int64{root.ID, r1.ID, r2.ID} {
		got := ok(s.Read(ctx, bus.ReadFilter{Thread: anchor})).get(t)
		if !eq(ids(got), []int64{root.ID, r1.ID, r2.ID}) {
			t.Fatalf("thread %d = %v", anchor, ids(got))
		}
	}
	if _, err := s.Post(ctx, bus.PostInput{ReplyTo: r1.ID, Author: "bo", Text: "x"}); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("quote without channel or root: %v", err)
	}
	if _, err := s.Post(ctx, bus.PostInput{Re: r1.ID, Author: "bo", Text: "x"}); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("re of a reply: %v", err)
	}
	if _, err := s.Post(ctx, bus.PostInput{Re: 9999, Author: "bo", Text: "x"}); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("re unknown: %v", err)
	}
	if _, err := s.Post(ctx, bus.PostInput{Channel: "elsewhere", Re: root.ID, Author: "bo", Text: "x"}); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("reply in another channel: %v", err)
	}
}

func readFiltersAndCursors(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	var all []int64
	for i := 0; i < 6; i++ {
		ch, au := "a", "ana"
		if i%2 == 1 {
			ch, au = "b", "bo"
		}
		all = append(all, post(t, s, bus.PostInput{Channel: ch, Author: au, Text: fmt.Sprint(i)}).ID)
	}
	cases := []struct {
		f    bus.ReadFilter
		want []int64
	}{
		{bus.ReadFilter{}, all},
		{bus.ReadFilter{Channel: "a"}, []int64{all[0], all[2], all[4]}},
		{bus.ReadFilter{Author: "bo"}, []int64{all[1], all[3], all[5]}},
		{bus.ReadFilter{After: all[1], Limit: 2}, []int64{all[2], all[3]}},
		{bus.ReadFilter{Before: all[5], Limit: 2}, []int64{all[3], all[4]}},
		{bus.ReadFilter{After: all[0], Before: all[3]}, []int64{all[1], all[2]}},
		{bus.ReadFilter{Channel: "b", After: all[5]}, nil},
	}
	for _, c := range cases {
		if got := ids(ok(s.Read(ctx, c.f)).get(t)); !eq(got, c.want) {
			t.Errorf("Read(%+v) = %v, want %v", c.f, got, c.want)
		}
	}
}

func subtreeAndText(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	a := post(t, s, bus.PostInput{Channel: "m/a", Author: "ana", Text: "built %_ here"})
	b := post(t, s, bus.PostInput{Channel: "m/a/task", Author: "ana", Text: "rebuilt %_ there"})
	c := post(t, s, bus.PostInput{Channel: "m/a/task", Author: "ana", Text: "BUILT at 30%"})
	post(t, s, bus.PostInput{Channel: "m/ab", Author: "ana", Text: "built %_ elsewhere"})
	for _, filter := range []struct {
		read bus.ReadFilter
		want []int64
	}{
		{bus.ReadFilter{Prefix: "m/a"}, []int64{a.ID, b.ID, c.ID}},
		{bus.ReadFilter{Prefix: "m/a/", Text: "built %_"}, []int64{a.ID, b.ID}},
		{bus.ReadFilter{Text: "BUILT"}, []int64{c.ID}},
		{bus.ReadFilter{Channel: "m/a/task", Text: "%_"}, []int64{b.ID}},
	} {
		if got := ids(ok(s.Read(ctx, filter.read)).get(t)); !eq(got, filter.want) {
			t.Fatalf("Read(%+v) = %v; want %v", filter.read, got, filter.want)
		}
	}
}

func labels(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	a := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "a", Labels: map[string]string{"kind": "ask", "prio": "high"}})
	b := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "b", Labels: map[string]string{"kind": ""}})
	all := ok(s.Read(ctx, bus.ReadFilter{LabelKeys: []string{"kind"}})).get(t)
	if !eq(ids(all), []int64{a.ID, b.ID}) {
		t.Fatalf("label existence = %v", ids(all))
	}
	empty := ok(s.Read(ctx, bus.ReadFilter{Labels: map[string]string{"kind": ""}})).get(t)
	if !eq(ids(empty), []int64{b.ID}) {
		t.Fatalf("empty label value = %v", ids(empty))
	}
	got := ok(s.Read(ctx, bus.ReadFilter{Labels: map[string]string{"kind": "ask"}})).get(t)
	if len(got) != 1 || got[0].ID != a.ID || got[0].Labels["prio"] != "high" || len(got[0].Labels) != 2 {
		t.Fatalf("label read = %+v", got)
	}
	if _, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "x", Labels: map[string]string{"mission.step": "S01"}}); !errors.Is(err, bus.ErrReservedLabel) {
		t.Fatalf("reserved label without Reserved: %v", err)
	}
	r := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "x", Labels: map[string]string{"mission.step": "S01"}, Reserved: true})
	if r.Labels["mission.step"] != "S01" {
		t.Fatalf("reserved label = %+v", r.Labels)
	}
	if _, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "invalid reason", Labels: map[string]string{"mission.reason": "urgent"}, Reserved: true}); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("unknown reserved reason: %v", err)
	}
	for _, reason := range []string{bus.ReasonDecision, bus.ReasonFailure, bus.ReasonCheckpoint} {
		post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: reason, Labels: map[string]string{"mission.reason": reason}, Reserved: true})
	}
}

func idempotency(t *testing.T, f Factory) {
	s, open := f(t)
	other := open(t)
	ctx := context.Background()
	in := bus.PostInput{Channel: "c", Author: "ana", Text: "first", IdempotencyKey: "k1", Labels: map[string]string{"kind": "original"}}
	first := ok(s.Post(ctx, in)).get(t)
	if first.Duplicate {
		t.Fatal("first post marked duplicate")
	}
	in.Labels = map[string]string{"kind": "changed"}
	again := ok(other.Post(ctx, in)).get(t)
	if !again.Duplicate || again.Message.ID != first.Message.ID || again.Message.Labels["kind"] != "original" {
		t.Fatalf("repeat = %+v, first = %+v", again, first.Message)
	}
	for _, changed := range []bus.PostInput{
		{Channel: "c", Author: "ana", Text: "second", IdempotencyKey: "k1"},
		{Channel: "other", Author: "ana", Text: "first", IdempotencyKey: "k1"},
		{Re: first.Message.ID, Author: "ana", Text: "first", IdempotencyKey: "k1"},
	} {
		var conflict *bus.IdempotencyConflict
		if _, err := other.Post(ctx, changed); !errors.As(err, &conflict) || conflict.OriginalID != first.Message.ID {
			t.Fatalf("changed post %+v: %v, want conflict naming %d", changed, err, first.Message.ID)
		}
	}
	in = bus.PostInput{Re: first.Message.ID, Author: "bo", Text: "bo", IdempotencyKey: "k1"}
	bo := ok(s.Post(ctx, in)).get(t)
	if bo.Duplicate || bo.Message.ID == first.Message.ID {
		t.Fatalf("other author reused key = %+v", bo)
	}
	in.Channel, in.ReplyTo = first.Message.Channel, first.Message.ID
	again = ok(other.Post(ctx, in)).get(t)
	if !again.Duplicate || again.Message.ID != bo.Message.ID || again.Message.ReplyTo != 0 {
		t.Fatalf("same resolved tuple produced %+v, want duplicate of %+v", again, bo.Message)
	}
	if n := len(ok(s.Read(ctx, bus.ReadFilter{})).get(t)); n != 2 {
		t.Fatalf("messages = %d, want 2", n)
	}
}

func attachments(t *testing.T, f Factory) {
	s, open := f(t)
	ctx := context.Background()
	shot, log := []byte("\x89PNG\r\n\x1a\nfake"), []byte("ok 1 - passes\n")
	files := []bus.AttachmentInput{{Name: "after.png", Data: shot}, {Name: "run.log", ContentType: "text/plain", Data: log}}
	in := bus.PostInput{Channel: "c", Author: "ana", Text: "fixed, see after", Attachments: files, IdempotencyKey: "k"}
	posted := post(t, s, in)
	want := []bus.Attachment{
		{Name: "after.png", ContentType: "image/png", Size: int64(len(shot)), SHA256: fmt.Sprintf("%x", sha256.Sum256(shot))},
		{Name: "run.log", ContentType: "text/plain", Size: int64(len(log)), SHA256: fmt.Sprintf("%x", sha256.Sum256(log))},
	}
	check := func(label string, got []bus.Attachment) {
		t.Helper()
		if len(got) != len(want) || got[0].ID <= 0 || got[1].ID <= got[0].ID {
			t.Fatalf("%s attachments = %+v", label, got)
		}
		for i := range want {
			w := want[i]
			w.ID = got[i].ID
			if got[i] != w {
				t.Fatalf("%s attachment %d = %+v, want %+v", label, i, got[i], w)
			}
		}
	}
	check("posted", posted.Attachments)
	read := ok(open(t).Read(ctx, bus.ReadFilter{Channel: "c"})).get(t)
	if len(read) != 1 {
		t.Fatalf("read = %+v", read)
	}
	check("read", read[0].Attachments)

	again := ok(s.Post(ctx, in)).get(t)
	if !again.Duplicate || again.Message.ID != posted.ID {
		t.Fatalf("same key and files = %+v, want duplicate of %d", again, posted.ID)
	}
	check("duplicate", again.Message.Attachments)
	for _, changed := range [][]bus.AttachmentInput{
		nil,
		files[:1],
		{files[1], files[0]},
		{files[0], {Name: "run.log", Data: []byte("not ok 1\n")}},
		{files[0], {Name: "other.log", ContentType: "text/plain", Data: log}},
	} {
		in.Attachments = changed
		var conflict *bus.IdempotencyConflict
		if _, err := s.Post(ctx, in); !errors.As(err, &conflict) || conflict.OriginalID != posted.ID {
			t.Fatalf("changed files %d: %v, want conflict naming %d", len(changed), err, posted.ID)
		}
	}

	plain := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "no files"})
	if plain.Attachments != nil {
		t.Fatalf("plain post attachments = %+v", plain.Attachments)
	}
	big := bus.PostInput{Channel: "c", Author: "ana", Text: "too big",
		Attachments: []bus.AttachmentInput{{Name: "big.bin", Data: make([]byte, bus.MaxAttachmentSize+1)}}}
	if _, err := s.Post(ctx, big); !errors.Is(err, bus.ErrTooLarge) {
		t.Fatalf("oversized post: %v, want ErrTooLarge", err)
	}
	for _, name := range []string{"", "a/b", "..", "x\ny"} {
		bad := bus.PostInput{Channel: "c", Author: "ana", Text: "bad", Attachments: []bus.AttachmentInput{{Name: name}}}
		if _, err := s.Post(ctx, bad); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("name %q: %v, want ErrInvalid", name, err)
		}
	}
	if n := len(ok(s.Read(ctx, bus.ReadFilter{})).get(t)); n != 2 {
		t.Fatalf("messages = %d, want 2", n)
	}
}

func mentionResolution(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "ops", Author: "ana/worker", Text: "here"})
	post(t, s, bus.PostInput{Channel: "ops", Author: "bo/judge", Text: "here"})
	actors := ok(s.Actors(ctx)).get(t)
	if _, err := bus.ResolveMentions("", "ana/captain", "@workr and @bo/judg", actors); !errors.Is(err, bus.ErrUnknownMention) {
		t.Fatalf("unknown mentions: %v", err)
	} else {
		for _, want := range []string{"@workr (ana/workr or workr; closest: @ana/worker", "@bo/judg (bo/judg; closest: @bo/judge", "wrap non-mentions in backticks"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("unknown mentions: %v; missing %q", err, want)
			}
		}
	}
	if known := ok(bus.ResolveKnownMentions("", "ana/captain", "@workr and @bo/judge", actors)).get(t); !slices.Equal(known, []string{"bo/judge"}) {
		t.Fatalf("lenient mentions = %v", known)
	}
	in := bus.PostInput{Channel: "ops", Author: "ana/captain", Text: "@worker and @bo/judge, `@skip`\n```\n@skip\n```"}
	in.Mentions = ok(bus.ResolveMentions(in.Channel, in.Author, in.Text, actors)).get(t)
	m := post(t, s, in)
	if !slices.Equal(m.Mentions, []string{"ana/worker", "bo/judge"}) {
		t.Fatalf("resolved mentions = %v", m.Mentions)
	}
	in.Text, in.Mentions = "That text @is-not-parsed by Post", nil
	if raw := post(t, s, in); len(raw.Mentions) != 0 {
		t.Fatalf("Post parsed text: %v", raw.Mentions)
	}
	in.Author, in.Channel, in.Mentions = "ana/new", "should-not-exist", []string{"ana/unknown"}
	if _, err := s.Post(ctx, in); !errors.Is(err, bus.ErrUnknownMention) {
		t.Fatalf("unseen actor accepted by port: %v", err)
	}
	if n := len(ok(s.Actors(ctx)).get(t)); n != 3 {
		t.Fatalf("failed post registered an actor: count %d", n)
	}
	if n := len(ok(s.Read(ctx, bus.ReadFilter{})).get(t)); n != 4 {
		t.Fatalf("failed post persisted a message: count %d", n)
	}
}

func inbox(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	noErr(t, s.Follow(ctx, "cy/pi", bus.FollowTarget{Channel: "ops"}))
	noErr(t, s.Follow(ctx, "cy/pi", bus.FollowTarget{Channel: "ops"}))
	noErr(t, s.Follow(ctx, "bo/pi", bus.FollowTarget{Channel: "other"}))
	noErr(t, s.Follow(ctx, "dee/pi", bus.FollowTarget{Channel: "other"}))
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "deploy?", Mentions: []string{"dee/pi", "bo/pi"}})
	if fmt.Sprint(root.Mentions) != "[bo/pi dee/pi]" {
		t.Fatalf("mentions = %v", root.Mentions)
	}
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "bo/pi", Text: "on it", Mentions: []string{"ana", "bo/pi"}})
	check := func(actor string, want map[int64]string) {
		t.Helper()
		got := map[int64]string{}
		for _, e := range ok(s.Inbox(ctx, bus.InboxQuery{Actor: actor})).get(t) {
			if e.Actor != actor || e.Message.Text == "" {
				t.Fatalf("entry = %+v", e)
			}
			got[e.Message.ID] = e.Reason
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("inbox(%s) = %v, want %v", actor, got, want)
		}
	}
	check("bo/pi", map[int64]string{root.ID: bus.ReasonMention})
	check("dee/pi", map[int64]string{root.ID: bus.ReasonMention})
	check("cy/pi", map[int64]string{root.ID: bus.ReasonChannel})
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana", Tags: true})).get(t); len(got) != 1 || got[0].Message.ID != reply.ID || got[0].Reason != bus.ReasonMention {
		t.Fatalf("tags(ana) = %+v", got)
	}

	noErr(t, s.Follow(ctx, "dee/pi", bus.FollowTarget{Thread: reply.ID}))
	r2 := post(t, s, bus.PostInput{Re: root.ID, ReplyTo: reply.ID, Author: "ana", Text: "thanks"})
	check("dee/pi", map[int64]string{root.ID: bus.ReasonMention, r2.ID: bus.ReasonThread})
	check("bo/pi", map[int64]string{root.ID: bus.ReasonMention, r2.ID: bus.ReasonThread})
	check("cy/pi", map[int64]string{root.ID: bus.ReasonChannel, r2.ID: bus.ReasonChannel})
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "dee/pi", Reason: bus.ReasonThread})).get(t); len(got) != 1 || got[0].Message.ID != r2.ID {
		t.Fatalf("inbox(dee/pi, thread) = %+v", got)
	}
	if _, err := s.Inbox(ctx, bus.InboxQuery{Actor: "dee/pi", Reason: "dm"}); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("unknown reason: %v", err)
	}

	if n := ok(s.MarkRead(ctx, "cy/pi", []int64{root.ID})).get(t); n != 1 {
		t.Fatalf("MarkRead one = %d", n)
	}
	all := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "cy/pi"})).get(t)
	if len(all) != 2 || all[0].ReadAt == nil || all[1].ReadAt != nil {
		t.Fatalf("MarkRead changed more than root: %+v", all)
	}
	if n := ok(s.MarkUnread(ctx, "cy/pi", []int64{root.ID})).get(t); n != 1 {
		t.Fatalf("MarkUnread = %d", n)
	}
	if n := ok(s.MarkUnread(ctx, "cy/pi", []int64{root.ID})).get(t); n != 0 {
		t.Fatalf("MarkUnread repeated = %d", n)
	}
	if n := ok(s.MarkReadThrough(ctx, "cy/pi", root.ID)).get(t); n != 1 {
		t.Fatalf("MarkReadThrough = %d", n)
	}
	unread := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "cy/pi", UnreadOnly: true})).get(t)
	if len(unread) != 1 || unread[0].Message.ID != r2.ID {
		t.Fatalf("unread after MarkReadThrough = %+v", unread)
	}
	if n := ok(s.MarkReadThrough(ctx, "cy/pi", 0)).get(t); n != 1 {
		t.Fatalf("MarkReadThrough all = %d", n)
	}
	noErr(t, s.Unfollow(ctx, "cy/pi", bus.FollowTarget{Channel: "ops"}))
	post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "quiet"})
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "cy/pi", UnreadOnly: true})).get(t); len(got) != 0 {
		t.Fatalf("after unfollow = %+v", got)
	}
	if err := s.Follow(ctx, "cy/pi", bus.FollowTarget{Thread: 9999}); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("follow unknown thread: %v", err)
	}
}

func agentRepliesWakeAgentsOnlyOnMention(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	agents := []string{"ana/commander", "ana/captain-demo", "ana/trooper-demo-1"}
	for _, a := range agents {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	unread := func(actor string) []int64 {
		t.Helper()
		var got []int64
		for _, e := range ok(s.Inbox(ctx, bus.InboxQuery{Actor: actor, Tags: true, UnreadOnly: true})).get(t) {
			got = append(got, e.Message.ID)
		}
		return got
	}
	markAll := func() {
		t.Helper()
		for _, a := range append([]string{"ana"}, agents...) {
			ok(s.MarkReadThrough(ctx, a, 0)).get(t)
		}
	}
	root := post(t, s, bus.PostInput{Channel: "m/dotfiles/demo", Author: "ana", Text: "status?", Mentions: agents})
	for _, a := range agents {
		if got := unread(a); !eq(got, []int64{root.ID}) {
			t.Fatalf("human mention for %s = %v", a, got)
		}
	}
	markAll()
	var replies []int64
	for round := 0; round < 3; round++ {
		for _, a := range agents {
			replies = append(replies, post(t, s, bus.PostInput{Re: root.ID, Author: a, Text: "Copy."}).ID)
		}
	}
	for _, a := range agents {
		if got := unread(a); len(got) != 0 {
			t.Fatalf("agent replies woke %s: %v", a, got)
		}
	}
	if got := unread("ana"); !eq(got, replies) {
		t.Fatalf("the human sees agent replies: %v, want %v", got, replies)
	}
	markAll()
	human := post(t, s, bus.PostInput{Re: root.ID, Author: "ana", Text: "thanks"})
	for _, a := range agents {
		var want []int64
		if a == "ana/captain-demo" {
			want = []int64{human.ID}
		}
		if got := unread(a); !eq(got, want) {
			t.Fatalf("human reply for %s = %v, want %v", a, got, want)
		}
	}
	markAll()
	tag := post(t, s, bus.PostInput{Re: root.ID, Author: agents[0], Text: "@trooper-demo-1 go", Mentions: []string{agents[2]}})
	if got := unread(agents[2]); !eq(got, []int64{tag.ID}) {
		t.Fatalf("agent mention = %v", got)
	}
	if got := unread(agents[1]); len(got) != 0 {
		t.Fatalf("untagged agent woke: %v", got)
	}
	noErr(t, s.Follow(ctx, agents[1], bus.FollowTarget{Channel: "m/dotfiles/demo"}))
	post(t, s, bus.PostInput{Channel: "m/dotfiles/demo", Author: agents[0], Text: "fyi"})
	if got := unread(agents[1]); len(got) != 0 {
		t.Fatalf("agent channel post woke a channel follower: %v", got)
	}
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: agents[1], UnreadOnly: true})).get(t); len(got) != 0 {
		t.Fatalf("agent channel post reached an agent inbox: %+v", got)
	}
}

func registeredActorIsMentionable(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	if err := s.RegisterActor(ctx, "not valid!", ""); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("invalid actor: %v", err)
	}
	noErr(t, s.RegisterActor(ctx, "ana/captain-demo", ""))
	noErr(t, s.RegisterActor(ctx, "ana/captain-demo", ""))
	actors := ok(s.Actors(ctx)).get(t)
	mentions := ok(bus.ResolveMentions("", "ana", "@captain-demo ping", actors)).get(t)
	m := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "@captain-demo ping", Mentions: mentions})
	if !slices.Equal(m.Mentions, []string{"ana/captain-demo"}) {
		t.Fatalf("mentions = %v", m.Mentions)
	}
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana/captain-demo", Tags: true, UnreadOnly: true})).get(t); len(got) != 1 || got[0].Message.ID != m.ID {
		t.Fatalf("tags = %+v", got)
	}
}

func archiveChannel(t *testing.T, f Factory) {
	store, open := f(t)
	s := archiver(t, store)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana", Text: "done"})
	post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "hi"})
	if err := s.ArchiveChannel(ctx, "ana", "m/dotfiles/missing", true); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("unknown channel: %v", err)
	}
	if err := s.ArchiveChannel(ctx, "ana", "bad path", true); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("bad path: %v", err)
	}
	before := ok(s.Rev(ctx)).get(t)
	noErr(t, s.ArchiveChannel(ctx, "ana", "m/dotfiles/bus-store", true))
	if after := ok(s.Rev(ctx)).get(t); after <= before {
		t.Fatalf("archiving did not move rev from %d", before)
	}
	other := archiver(t, open(t))
	byPath := func() map[string]bus.Channel {
		out := map[string]bus.Channel{}
		for _, c := range ok(other.Channels(ctx, bus.ChannelFilter{})).get(t) {
			out[c.Path] = c
		}
		return out
	}
	got := byPath()
	if c := got["m/dotfiles/bus-store"]; c.ArchivedAt == nil || c.ArchivedBy != "ana" || c.Count != 1 {
		t.Fatalf("archived = %+v", c)
	}
	if c := got["general"]; c.ArchivedAt != nil || c.ArchivedBy != "" {
		t.Fatalf("untouched = %+v", c)
	}
	if read := ok(other.Read(ctx, bus.ReadFilter{Channel: "m/dotfiles/bus-store"})).get(t); !eq(ids(read), []int64{m.ID}) {
		t.Fatalf("history = %v", read)
	}
	noErr(t, other.ArchiveChannel(ctx, "ana", "m/dotfiles/bus-store", false))
	if c := byPath()["m/dotfiles/bus-store"]; c.ArchivedAt != nil || c.ArchivedBy != "" {
		t.Fatalf("restored = %+v", c)
	}
}

func archiver(t *testing.T, s bus.Store) interface {
	bus.Store
	bus.Archiver
} {
	t.Helper()
	a, ok := s.(interface {
		bus.Store
		bus.Archiver
	})
	if !ok {
		t.Fatalf("%T cannot archive channels", s)
	}
	return a
}

func channels(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana", Text: "x"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles-other", Author: "ana", Text: "x"})
	noErr(t, s.CreateChannel(ctx, "m/dotfiles", false, "ana"))
	noErr(t, s.CreateChannel(ctx, "dm/ana/bo", true, "ana"))
	empty := ok(s.Channels(ctx, bus.ChannelFilter{Prefix: "dm/ana/bo", IncludePrivate: true})).get(t)
	if len(empty) != 1 || empty[0].Count != 0 || empty[0].LastID != 0 || !empty[0].Private || empty[0].CreatedBy != "ana" {
		t.Fatalf("explicit empty channel = %+v", empty)
	}
	noErr(t, s.CreateChannel(ctx, "dm/ana/bo", false, "bo"))
	private := post(t, s, bus.PostInput{Channel: "dm/ana/bo", Author: "cy", Text: "not access controlled"})
	if got := ok(s.Read(ctx, bus.ReadFilter{Channel: "dm/ana/bo"})).get(t); !eq(ids(got), []int64{private.ID}) {
		t.Fatalf("read known private channel = %v", got)
	}
	post(t, s, bus.PostInput{Channel: "m/dotfiles", Private: true, Author: "ana", Text: "y"})
	paths := func(cs []bus.Channel) string {
		var out []string
		for _, c := range cs {
			out = append(out, c.Path)
		}
		return fmt.Sprint(out)
	}
	if got := paths(ok(s.Channels(ctx, bus.ChannelFilter{Prefix: "m/dotfiles"})).get(t)); got != "[m/dotfiles m/dotfiles/bus-store]" {
		t.Fatalf("prefix = %s", got)
	}
	if got := paths(ok(s.Channels(ctx, bus.ChannelFilter{})).get(t)); got != "[m/dotfiles m/dotfiles-other m/dotfiles/bus-store]" {
		t.Fatalf("public = %s", got)
	}
	all := ok(s.Channels(ctx, bus.ChannelFilter{IncludePrivate: true})).get(t)
	if paths(all) != "[dm/ana/bo m/dotfiles m/dotfiles-other m/dotfiles/bus-store]" || !all[0].Private {
		t.Fatalf("all = %+v", all)
	}
}

func channelReadPositions(t *testing.T, f Factory) {
	s, open := f(t)
	other := open(t)
	ctx := context.Background()
	a := post(t, s, bus.PostInput{Channel: "a", Author: "ana", Text: "first"})
	b := post(t, s, bus.PostInput{Channel: "b", Author: "ana", Text: "another channel"})
	post(t, s, bus.PostInput{Channel: "a", Author: "ana", Text: "second"})
	counts := func(actor string) []int64 {
		var got []int64
		for _, c := range ok(other.Channels(ctx, bus.ChannelFilter{Actor: actor})).get(t) {
			got = append(got, c.Unread)
		}
		return got
	}
	if got := counts("bo"); !eq(got, []int64{2, 1}) {
		t.Fatalf("no positions = %v", got)
	}
	noErr(t, s.SetReadPosition(ctx, "bo", "a", a.ID))
	noErr(t, s.SetReadPosition(ctx, "bo", "b", b.ID))
	noErr(t, other.SetReadPosition(ctx, "bo", "a", 0))
	positions := ok(other.ReadPositions(ctx, "bo")).get(t)
	if len(positions) != 2 || positions[0].Actor != "bo" || positions[0].Channel != "a" || positions[0].LastReadID != a.ID ||
		positions[0].UpdatedAt.IsZero() || positions[1].Channel != "b" || positions[1].LastReadID != b.ID {
		t.Fatalf("positions = %+v", positions)
	}
	if got := counts("bo"); !eq(got, []int64{1, 0}) {
		t.Fatalf("bo unread = %v", got)
	}
	if got := counts("cy"); !eq(got, []int64{2, 1}) {
		t.Fatalf("another actor's unread = %v", got)
	}
	if got := counts("ana"); !eq(got, []int64{0, 0}) {
		t.Fatalf("author's own unread = %v", got)
	}
	post(t, s, bus.PostInput{Channel: "b", Author: "ana", Text: "after cursor"})
	post(t, s, bus.PostInput{Channel: "b", Author: "bo", Text: "bo's own"})
	if got := counts("bo"); !eq(got, []int64{1, 1}) {
		t.Fatalf("unread after post = %v", got)
	}
	if got := counts("cy"); !eq(got, []int64{2, 3}) {
		t.Fatalf("another actor's unread after posts = %v", got)
	}
	if err := s.SetReadPosition(ctx, "bo", "missing", a.ID); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("position in unknown channel: %v", err)
	}
}

func follows(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	r := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "root"})
	reply := post(t, s, bus.PostInput{Re: r.ID, Author: "bo", Text: "reply"})
	channel := bus.FollowTarget{Channel: "ops"}
	thread := bus.FollowTarget{Thread: r.ID}
	noErr(t, s.Follow(ctx, "bo", bus.FollowTarget{Thread: reply.ID}))
	noErr(t, s.Follow(ctx, "bo", channel))
	if got := ok(s.Follows(ctx, "bo")).get(t); !slices.Equal(got, []bus.FollowTarget{channel, thread}) {
		t.Fatalf("bo follows = %+v", got)
	}
	if got := ok(s.Follows(ctx, "ana")).get(t); !slices.Equal(got, []bus.FollowTarget{thread}) {
		t.Fatalf("ana follows = %+v", got)
	}
	noErr(t, s.Unfollow(ctx, "bo", bus.FollowTarget{Thread: reply.ID}))
	if got := ok(s.Follows(ctx, "bo")).get(t); !slices.Equal(got, []bus.FollowTarget{channel}) {
		t.Fatalf("bo after unfollow = %+v", got)
	}
}

func validation(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	bad := []bus.PostInput{
		{Channel: "c", Author: "", Text: "x"},
		{Channel: "c", Author: "a/b/c", Text: "x"},
		{Channel: "/c", Author: "ana", Text: "x"},
		{Channel: "c//d", Author: "ana", Text: "x"},
		{Channel: "c", Author: "ana", Text: "  "},
		{Author: "ana", Text: "no channel"},
		{Channel: "c", Author: "ana", Text: "x", Labels: map[string]string{"bad key": "v"}},
		{Channel: "c", Author: "ana", Text: "x", Mentions: []string{"not valid!"}},
	}
	for _, in := range bad {
		if _, err := s.Post(ctx, in); !errors.Is(err, bus.ErrInvalid) {
			t.Errorf("Post(%+v) err = %v, want ErrInvalid", in, err)
		}
	}
	if err := s.Follow(ctx, "ana", bus.FollowTarget{Channel: "c", Thread: 1}); !errors.Is(err, bus.ErrInvalid) {
		t.Errorf("two targets: %v", err)
	}
	if n := len(ok(s.Read(ctx, bus.ReadFilter{})).get(t)); n != 0 {
		t.Fatalf("invalid posts stored %d messages", n)
	}
}

func wait(t *testing.T, f Factory) {
	s, open := f(t)
	other := open(t)
	ctx := context.Background()
	head := ok(s.Head(ctx)).get(t)
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := s.Wait(short, head); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("idle wait = %v", err)
	}
	for i, writer := range []bus.Store{other, s} {
		waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		done := make(chan result[int64], 1)
		go func(after int64) { done <- ok(s.Wait(waitCtx, after)) }(head)
		noErr(t, writer.CreateChannel(ctx, fmt.Sprintf("empty/%d", i), false, "ana"))
		select {
		case r := <-done:
			t.Fatalf("a non-message commit woke Wait: %+v", r)
		case <-time.After(125 * time.Millisecond):
		}
		m := post(t, writer, bus.PostInput{Channel: "c", Author: "ana", Text: "wake"})
		if h := (<-done).get(t); h != m.ID {
			t.Fatalf("wait head = %d, want %d", h, m.ID)
		}
		if h := ok(s.Wait(waitCtx, head)).get(t); h != m.ID {
			t.Fatalf("already-available head = %d, want %d", h, m.ID)
		}
		head = m.ID
		cancel()
	}
}

func revAdvancesOnEveryMutation(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	last := ok(s.Rev(ctx)).get(t)
	advanced := func(what string) {
		t.Helper()
		r := ok(s.Rev(ctx)).get(t)
		if r <= last {
			t.Fatalf("%s: rev %d did not advance past %d", what, r, last)
		}
		last = r
	}
	post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "one"})
	advanced("post")
	if _, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "two", IdempotencyKey: "k"}); err != nil {
		t.Fatal(err)
	}
	advanced("keyed post")
	if _, err := s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "two", IdempotencyKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if r := ok(s.Rev(ctx)).get(t); r != last {
		t.Fatalf("a duplicate post moved rev from %d to %d", last, r)
	}
	m := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "three"})
	last = ok(s.Rev(ctx)).get(t)
	ok(s.Edit(ctx, "ana", m.ID, "three, edited", bus.AnyRevision)).get(t)
	advanced("edit")
	ok(s.React(ctx, "bo", m.ID, "eyes", false)).get(t)
	advanced("react")
	ok(s.React(ctx, "bo", m.ID, "eyes", true)).get(t)
	advanced("unreact")
	ok(s.Delete(ctx, "ana", m.ID)).get(t)
	advanced("delete")
}

func waitRevWakes(t *testing.T, f Factory) {
	s, open := f(t)
	other := open(t)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "root"})
	for _, mutate := range []func(){
		func() { post(t, other, bus.PostInput{Channel: "c", Author: "bo", Text: "posted"}) },
		func() { ok(other.Edit(ctx, "ana", m.ID, "edited", bus.AnyRevision)).get(t) },
		func() { ok(other.React(ctx, "bo", m.ID, "tada", false)).get(t) },
		func() { noErr(t, other.Typing(ctx, "bo", "c", m.ID)) },
	} {
		after := ok(s.Rev(ctx)).get(t)
		waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		done := make(chan result[int64], 1)
		go func() { done <- ok(s.WaitRev(waitCtx, after)) }()
		time.Sleep(50 * time.Millisecond)
		mutate()
		start := time.Now()
		got := (<-done).get(t)
		if took := time.Since(start); took > 500*time.Millisecond {
			t.Fatalf("WaitRev woke after %v", took)
		}
		if got <= after || got != ok(s.Rev(ctx)).get(t) {
			t.Fatalf("WaitRev = %d after %d, rev %d", got, after, ok(s.Rev(ctx)).get(t))
		}
		cancel()
	}
}

func editByAuthorOnly(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "draft"})
	post(t, s, bus.PostInput{Channel: "c", Author: "bo", Text: "hi"})
	if _, err := s.Edit(ctx, "bo", m.ID, "hijack", bus.AnyRevision); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("edit by another actor: %v", err)
	}
	if _, err := s.Delete(ctx, "bo", m.ID); !errors.Is(err, bus.ErrForbidden) {
		t.Fatalf("delete by another actor: %v", err)
	}
	if _, err := s.Edit(ctx, "ana", m.ID, "  ", bus.AnyRevision); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("empty edit: %v", err)
	}
	if _, err := s.Edit(ctx, "ana", 9999, "x", bus.AnyRevision); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("edit unknown: %v", err)
	}
	e := ok(s.Edit(ctx, "ana", m.ID, "final", bus.AnyRevision)).get(t)
	if e.Text != "final" || e.Revision != 1 || e.EditedAt == nil || e.DeletedAt != nil || e.ID != m.ID {
		t.Fatalf("edited = %+v", e)
	}
	got := ok(s.Read(ctx, bus.ReadFilter{Thread: m.ID})).get(t)
	if len(got) != 1 || got[0].Text != "final" || got[0].Revision != 1 || got[0].EditedAt == nil {
		t.Fatalf("read after edit = %+v", got)
	}
}

func editRevisionConflict(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "v0"})
	ok(s.Edit(ctx, "ana", m.ID, "v1", 0)).get(t)
	if _, err := s.Edit(ctx, "ana", m.ID, "stale", 0); !errors.Is(err, bus.ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if e := ok(s.Edit(ctx, "ana", m.ID, "v2", 1)).get(t); e.Revision != 2 || e.Text != "v2" {
		t.Fatalf("edit at revision 1 = %+v", e)
	}
}

func editNewMentionReachesInbox(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	noErr(t, s.Follow(ctx, "cy/pi", bus.FollowTarget{Channel: "ops"}))
	post(t, s, bus.PostInput{Channel: "ops", Author: "bo/pi", Text: "here"})
	m := post(t, s, bus.PostInput{Channel: "ops", Author: "ana/pi", Text: "deploy?"})
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "bo/pi", Reason: bus.ReasonMention})).get(t); len(got) != 0 {
		t.Fatalf("inbox before edit = %+v", got)
	}
	e := ok(s.Edit(ctx, "ana/pi", m.ID, "deploy? @bo/pi @cy/pi", bus.AnyRevision)).get(t)
	if fmt.Sprint(e.Mentions) != "[bo/pi cy/pi]" {
		t.Fatalf("mentions = %v", e.Mentions)
	}
	for _, actor := range []string{"bo/pi", "cy/pi"} {
		got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: actor, Reason: bus.ReasonMention, UnreadOnly: true})).get(t)
		if len(got) != 1 || got[0].Message.ID != m.ID || got[0].Message.Text != e.Text {
			t.Fatalf("inbox(%s) after edit = %+v", actor, got)
		}
	}
	follows := ok(s.Follows(ctx, "bo/pi")).get(t)
	if !slices.Contains(follows, bus.FollowTarget{Thread: m.ID}) {
		t.Fatalf("follows(bo/pi) = %+v", follows)
	}
	if _, err := s.Edit(ctx, "ana/pi", m.ID, "@nobody", bus.AnyRevision); !errors.Is(err, bus.ErrUnknownMention) {
		t.Fatalf("unknown mention: %v", err)
	}
}

func reactToggleIdempotent(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "ship it"})
	ok(s.React(ctx, "bo", m.ID, ":eyes:", false)).get(t)
	ok(s.React(ctx, "bo", m.ID, "eyes", false)).get(t)
	rev := ok(s.Rev(ctx)).get(t)
	ok(s.React(ctx, "bo", m.ID, "👀", false)).get(t)
	if again := ok(s.Rev(ctx)).get(t); again != rev {
		t.Fatalf("a repeated reaction moved rev from %d to %d", rev, again)
	}
	ok(s.React(ctx, "ana", m.ID, "eyes", false)).get(t)
	r := ok(s.React(ctx, "ana", m.ID, "👍", false)).get(t)
	if fmt.Sprint(r.Reactions) != "map[eyes:[bo ana] thumbs_up:[ana]]" {
		t.Fatalf("reactions = %v", r.Reactions)
	}
	got := ok(s.Read(ctx, bus.ReadFilter{Thread: m.ID})).get(t)
	if fmt.Sprint(got[0].Reactions) != fmt.Sprint(r.Reactions) {
		t.Fatalf("read reactions = %v", got[0].Reactions)
	}
	ok(s.React(ctx, "bo", m.ID, "eyes", true)).get(t)
	ok(s.React(ctx, "bo", m.ID, "eyes", true)).get(t)
	ok(s.React(ctx, "ana", m.ID, "thumbs_up", true)).get(t)
	r = ok(s.React(ctx, "ana", m.ID, "eyes", true)).get(t)
	if len(r.Reactions) != 0 {
		t.Fatalf("reactions after removing all = %v", r.Reactions)
	}
	if _, err := s.React(ctx, "bo", m.ID, "Not An Emoji", false); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("bad emoji: %v", err)
	}
	if _, err := s.React(ctx, "bo", 9999, "eyes", false); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("react unknown: %v", err)
	}
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana"})).get(t); len(got) != 0 {
		t.Fatalf("a reaction reached the inbox: %+v", got)
	}
}

func labelAfterPost(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	m := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "ship it", Labels: map[string]string{"kind": "ask"}})
	before := ok(s.Rev(ctx)).get(t)
	r := ok(s.Label(ctx, "bo", m.ID, "blocked", true)).get(t)
	if fmt.Sprint(r.Labels) != "map[blocked: kind:ask]" {
		t.Fatalf("labels = %v", r.Labels)
	}
	rev := ok(s.Rev(ctx)).get(t)
	if rev <= before {
		t.Fatalf("a label did not move rev from %d", before)
	}
	changes := ok(s.Changes(ctx, before, 0)).get(t)
	if len(changes) != 1 || changes[0].Message != m.ID || changes[0].Kind != "label" || changes[0].Actor != "bo" || changes[0].Seq != rev {
		t.Fatalf("changes = %+v", changes)
	}
	ok(s.Label(ctx, "bo", m.ID, " blocked ", true)).get(t)
	if again := ok(s.Rev(ctx)).get(t); again != rev {
		t.Fatalf("a repeated label moved rev from %d to %d", rev, again)
	}
	ok(s.Label(ctx, "ana", m.ID, "kind=decision", true)).get(t)
	ok(s.Label(ctx, "ana", m.ID, "missing", false)).get(t)
	r = ok(s.Label(ctx, "ana", m.ID, "blocked", false)).get(t)
	if fmt.Sprint(r.Labels) != "map[kind:decision]" {
		t.Fatalf("labels after toggles = %v", r.Labels)
	}
	if got := ok(s.Read(ctx, bus.ReadFilter{Labels: map[string]string{"kind": "decision"}})).get(t); len(got) != 1 || got[0].ID != m.ID {
		t.Fatalf("read by new label = %+v", got)
	}
	if _, err := s.Label(ctx, "bo", m.ID, "mission.step=S01", true); !errors.Is(err, bus.ErrReservedLabel) {
		t.Fatalf("reserved label: %v", err)
	}
	if _, err := s.Label(ctx, "bo", m.ID, "two words", true); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("bad label: %v", err)
	}
	if _, err := s.Label(ctx, "bo", 9999, "done", true); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("label unknown: %v", err)
	}
	ok(s.Delete(ctx, "ana", m.ID)).get(t)
	if _, err := s.Label(ctx, "bo", m.ID, "done", true); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("label deleted: %v", err)
	}
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana", Tags: true})).get(t); len(got) != 0 {
		t.Fatalf("a label reached the inbox: %+v", got)
	}
}

func deleteTombstones(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "root",
		Attachments: []bus.AttachmentInput{{Name: "a.txt", Data: []byte("a")}}})
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "bo", Text: "reply"})
	d := ok(s.Delete(ctx, "ana", root.ID)).get(t)
	if d.Text != "" || d.DeletedAt == nil || d.ID != root.ID || d.Attachments != nil {
		t.Fatalf("deleted = %+v", d)
	}
	got := ok(s.Read(ctx, bus.ReadFilter{Thread: reply.ID})).get(t)
	if !eq(ids(got), []int64{root.ID, reply.ID}) || got[0].DeletedAt == nil || got[0].Text != "" || got[1].Text != "reply" {
		t.Fatalf("thread after delete = %+v", got)
	}
	if _, err := s.Edit(ctx, "ana", root.ID, "revive", bus.AnyRevision); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("edit deleted: %v", err)
	}
	post(t, s, bus.PostInput{Re: root.ID, Author: "bo", Text: "still a thread"})
}

func concurrentWriters(t *testing.T, f Factory) {
	a, open := f(t)
	b := open(t)
	ctx := context.Background()
	const per = 50
	var wg sync.WaitGroup
	errs := make(chan error, 2*per+2)
	write := func(s bus.Store, who string) {
		defer wg.Done()
		for i := 0; i < per; i++ {
			_, err := s.Post(ctx, bus.PostInput{Channel: "race", Author: who, Text: fmt.Sprintf("%s-%d", who, i), IdempotencyKey: fmt.Sprintf("%s-%d", who, i)})
			if err != nil {
				errs <- fmt.Errorf("%s post %d: %w", who, i, err)
				return
			}
		}
	}
	shared := make(chan int64, 2)
	same := func(s bus.Store) {
		defer wg.Done()
		r, err := s.Post(ctx, bus.PostInput{Channel: "race", Author: "shared", Text: "once", IdempotencyKey: "same"})
		if err != nil {
			errs <- err
			return
		}
		shared <- r.Message.ID
	}
	wg.Add(4)
	go write(a, "ana")
	go write(b, "bo")
	go same(a)
	go same(b)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if x, y := <-shared, <-shared; x != y {
		t.Fatalf("shared idempotency key produced %d and %d", x, y)
	}
	for _, s := range []bus.Store{a, b} {
		got := ok(s.Read(ctx, bus.ReadFilter{Channel: "race"})).get(t)
		if len(got) != 2*per+1 {
			t.Fatalf("messages = %d, want %d", len(got), 2*per+1)
		}
		seenID, seenText := map[int64]bool{}, map[string]bool{}
		for _, m := range got {
			if seenID[m.ID] || seenText[m.Text] {
				t.Fatalf("duplicate %+v", m)
			}
			seenID[m.ID], seenText[m.Text] = true, true
		}
		for _, who := range []string{"ana", "bo"} {
			for i := 0; i < per; i++ {
				if !seenText[fmt.Sprintf("%s-%d", who, i)] {
					t.Fatalf("lost %s-%d", who, i)
				}
			}
		}
	}
}

func slackLinks(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "root"})
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "aviral", Text: "reply"})
	link := bus.SlackLink{Message: root.ID, Channel: "C1", TS: "1.0001", Origin: bus.SlackOriginBus}
	noErr(t, s.LinkSlack(ctx, link))
	noErr(t, s.LinkSlack(ctx, link))
	if got := ok(s.SlackLinkByTS(ctx, "C1", "1.0001")).get(t); got != link {
		t.Fatalf("by ts = %+v", got)
	}
	if got := ok(s.SlackLinkByMessage(ctx, root.ID)).get(t); got != link {
		t.Fatalf("by message = %+v", got)
	}
	for _, bad := range []bus.SlackLink{
		{Message: reply.ID, Channel: "C1", TS: "1.0001", Origin: bus.SlackOriginSlack},
		{Message: root.ID, Channel: "C1", TS: "2.0002", Origin: bus.SlackOriginBus},
		{Message: reply.ID, Channel: "C1", TS: "3.0003", Origin: "irc"},
	} {
		if err := s.LinkSlack(ctx, bad); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("link %+v: %v", bad, err)
		}
	}
	if err := s.LinkSlack(ctx, bus.SlackLink{Message: reply.ID + 100, Channel: "C1", TS: "4.0004", Origin: bus.SlackOriginBus}); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("link to a missing message: %v", err)
	}
	if _, err := s.SlackLinkByTS(ctx, "C2", "1.0001"); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("missing ts: %v", err)
	}
	if _, err := s.SlackLinkByMessage(ctx, reply.ID); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("missing message link: %v", err)
	}
	noErr(t, s.LinkSlack(ctx, bus.SlackLink{Message: reply.ID, Channel: "C2", TS: "1.0001", Origin: bus.SlackOriginSlack}))
	if _, err := s.SlackCursor(ctx); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("unset cursor: %v", err)
	}
	noErr(t, s.SetSlackCursor(ctx, 5))
	noErr(t, s.SetSlackCursor(ctx, 3))
	if got := ok(s.SlackCursor(ctx)).get(t); got != 5 {
		t.Fatalf("cursor went back to %d", got)
	}
	if err := s.SetSlackCursor(ctx, -1); !errors.Is(err, bus.ErrInvalid) {
		t.Fatalf("negative cursor: %v", err)
	}
}

func typingIsEphemeral(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "root"})
	for _, bad := range []struct {
		actor, channel string
		thread         int64
	}{{"not valid!", "c", 0}, {"ana", "", 0}, {"ana", "c", -1}} {
		if err := s.Typing(ctx, bad.actor, bad.channel, bad.thread); !errors.Is(err, bus.ErrInvalid) {
			t.Fatalf("Typing(%+v) = %v", bad, err)
		}
	}
	before := ok(s.Rev(ctx)).get(t)
	start := time.Now()
	noErr(t, s.Typing(ctx, "ana", "c", 0))
	noErr(t, s.Typing(ctx, "ana", "c", 0))
	noErr(t, s.Typing(ctx, "bo", "c", root.ID))
	if r := ok(s.Rev(ctx)).get(t); r < before+3 {
		t.Fatalf("three typing calls moved rev from %d to %d", before, r)
	}
	got := ok(s.Typers(ctx)).get(t)
	slices.SortFunc(got, func(a, b bus.Typer) int { return strings.Compare(a.Actor, b.Actor) })
	if len(got) != 2 || got[0].Actor != "ana" || got[0].Channel != "c" || got[0].Thread != 0 || got[1].Actor != "bo" || got[1].Thread != root.ID {
		t.Fatalf("typers = %+v", got)
	}
	for _, ty := range got {
		if ty.Until.Before(start.Add(bus.TypingTTL-time.Second)) || ty.Until.After(time.Now().Add(bus.TypingTTL+time.Second)) {
			t.Fatalf("typer %s until %v, started %v", ty.Actor, ty.Until, start)
		}
	}
	post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "sent"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "ana", Text: "a reply by someone else"})
	got = ok(s.Typers(ctx)).get(t)
	if len(got) != 1 || got[0].Actor != "bo" {
		t.Fatalf("typers after ana posts = %+v", got)
	}
	post(t, s, bus.PostInput{Re: root.ID, Author: "bo", Text: "done"})
	if got := ok(s.Typers(ctx)).get(t); len(got) != 0 {
		t.Fatalf("typers after bo replies = %+v", got)
	}
}

func crewNamesScopedToTheirMissionChannel(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	for _, a := range []string{"ana/captain-bus-store", "ana/trooper-bus-store-1", "ana/scout-bus-store-2", "ana/judge-bus-store-1", "ana/captain-holo-comms", "bo/captain-bus-store"} {
		noErr(t, s.RegisterActor(ctx, a, ""))
	}
	actors := ok(s.Actors(ctx)).get(t)
	const channel = "m/dotfiles/bus-store"
	text := "@captain, @trooper-1 @scout-2 and @judge-1: ask @captain-holo-comms"
	in := bus.PostInput{Channel: channel, Author: "ana", Text: text}
	in.Mentions = ok(bus.ResolveMentions(in.Channel, in.Author, in.Text, actors)).get(t)
	root := post(t, s, in)
	want := []string{"ana/captain-bus-store", "ana/captain-holo-comms", "ana/judge-bus-store-1", "ana/scout-bus-store-2", "ana/trooper-bus-store-1"}
	if root.Text != text || !slices.Equal(root.Mentions, want) {
		t.Fatalf("mission channel post = %q %v, want the text as typed and %v", root.Text, root.Mentions, want)
	}
	reply := bus.PostInput{Channel: channel, Re: root.ID, Author: "ana/trooper-bus-store-1", Text: "done, @captain"}
	reply.Mentions = ok(bus.ResolveMentions(reply.Channel, reply.Author, reply.Text, actors)).get(t)
	if m := post(t, s, reply); !slices.Equal(m.Mentions, []string{"ana/captain-bus-store"}) {
		t.Fatalf("thread reply mentions = %v", m.Mentions)
	}
	if inbox := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "ana/captain-bus-store", UnreadOnly: true})).get(t); len(inbox) != 2 {
		t.Fatalf("captain inbox = %+v, want the post and the reply", inbox)
	}
	if _, err := bus.ResolveMentions("general", "ana", "@captain", actors); !errors.Is(err, bus.ErrUnknownMention) {
		t.Fatalf("@captain outside a mission channel: %v", err)
	}
	if got := ok(bus.ResolveMentions("m/dotfiles/holo-comms", "ana", "@captain and @captain-bus-store", actors)).get(t); !slices.Equal(got, []string{"ana/captain-holo-comms", "ana/captain-bus-store"}) {
		t.Fatalf("another mission channel resolved %v", got)
	}
	edited := ok(s.Edit(ctx, "ana", root.ID, "@judge-1 only", bus.AnyRevision)).get(t)
	if edited.Text != "@judge-1 only" || !slices.Equal(edited.Mentions, []string{"ana/judge-bus-store-1"}) {
		t.Fatalf("edit in a mission channel = %q %v", edited.Text, edited.Mentions)
	}
}
