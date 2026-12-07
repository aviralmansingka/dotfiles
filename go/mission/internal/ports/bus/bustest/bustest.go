// Package bustest is the bus port conformance suite. Every adapter runs it,
// so a later external adapter proves itself against the same contract.
package bustest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

// Factory returns a fresh, empty store and a function that opens another,
// independent handle (its own connection) onto the same underlying store.
type Factory func(t *testing.T) (first bus.Store, open func(t *testing.T) bus.Store)

// Run exercises the whole port contract.
func Run(t *testing.T, f Factory) {
	cases := []struct {
		name string
		fn   func(*testing.T, Factory)
	}{
		{"PostCreatesChannelAndActor", postCreatesChannelAndActor},
		{"Threads", threads},
		{"ReadFiltersAndCursors", readFiltersAndCursors},
		{"Labels", labels},
		{"Idempotency", idempotency},
		{"InboxMentionsFollowsMarkRead", inbox},
		{"ChannelsPrefixAndPrivate", channels},
		{"Validation", validation},
		{"Wait", wait},
		{"ConcurrentWriters", concurrentWriters},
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
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/captain", Text: "again"})
	as := ok(s.Actors(ctx)).get(t)
	if len(as) != 1 || as[0].ID != "aviral/captain" || as[0].Name != "Captain" || as[0].LastSeen.Before(as[0].FirstSeen) {
		t.Fatalf("actors = %+v", as)
	}
	if h := ok(s.Head(ctx)).get(t); h != m.ID+1 {
		t.Fatalf("head = %d", h)
	}
}

func threads(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	root := post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "root"})
	r1 := post(t, s, bus.PostInput{Re: root.ID, Author: "bo", Text: "r1"})
	r2 := post(t, s, bus.PostInput{ReplyTo: r1.ID, Author: "ana", Text: "r2"})
	post(t, s, bus.PostInput{Channel: "general", Author: "ana", Text: "other root"})
	if r1.Re != root.ID || r1.Channel != "general" || r2.Re != root.ID || r2.ReplyTo != r1.ID {
		t.Fatalf("r1 = %+v, r2 = %+v", r1, r2)
	}
	got := ok(s.Read(ctx, bus.ReadFilter{Thread: root.ID})).get(t)
	if !eq(ids(got), []int64{root.ID, r1.ID, r2.ID}) {
		t.Fatalf("thread = %v", ids(got))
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

func labels(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	a := post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "a", Labels: map[string]string{"kind": "ask", "prio": "high"}})
	post(t, s, bus.PostInput{Channel: "c", Author: "ana", Text: "b", Labels: map[string]string{"kind": "note"}})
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
}

func idempotency(t *testing.T, f Factory) {
	s, open := f(t)
	other := open(t)
	ctx := context.Background()
	first := ok(s.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "first", IdempotencyKey: "k1"})).get(t)
	if first.Duplicate {
		t.Fatal("first post marked duplicate")
	}
	again := ok(other.Post(ctx, bus.PostInput{Channel: "c", Author: "ana", Text: "second", IdempotencyKey: "k1"})).get(t)
	if !again.Duplicate || again.Message.ID != first.Message.ID || again.Message.Text != "first" {
		t.Fatalf("repeat = %+v, first = %+v", again, first.Message)
	}
	// The key is scoped per author.
	bo := ok(s.Post(ctx, bus.PostInput{Channel: "c", Author: "bo", Text: "bo", IdempotencyKey: "k1"})).get(t)
	if bo.Duplicate || bo.Message.ID == first.Message.ID {
		t.Fatalf("other author reused key = %+v", bo)
	}
	if n := len(ok(s.Read(ctx, bus.ReadFilter{})).get(t)); n != 2 {
		t.Fatalf("messages = %d, want 2", n)
	}
}

func inbox(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	noErr(t, s.Follow(ctx, "cy", bus.FollowTarget{Channel: "ops"}))
	noErr(t, s.Follow(ctx, "cy", bus.FollowTarget{Channel: "ops"})) // idempotent
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "deploy? @bo/pi please", Mentions: []string{"dee"}})
	if fmt.Sprint(root.Mentions) != "[bo/pi dee]" {
		t.Fatalf("mentions = %v", root.Mentions)
	}
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "bo/pi", Text: "on it @ana"})
	// ana started the thread; bo/pi replied; cy follows the channel.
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
	check("ana", map[int64]string{reply.ID: bus.ReasonMention})
	check("bo/pi", map[int64]string{root.ID: bus.ReasonMention})
	check("dee", map[int64]string{root.ID: bus.ReasonMention})
	check("cy", map[int64]string{root.ID: bus.ReasonChannel, reply.ID: bus.ReasonChannel})

	// A thread follower gets later replies with reason thread.
	noErr(t, s.Follow(ctx, "dee", bus.FollowTarget{Thread: reply.ID})) // resolves to root
	r2 := post(t, s, bus.PostInput{ReplyTo: reply.ID, Author: "ana", Text: "thanks"})
	check("dee", map[int64]string{root.ID: bus.ReasonMention, r2.ID: bus.ReasonThread})
	check("bo/pi", map[int64]string{root.ID: bus.ReasonMention, r2.ID: bus.ReasonThread})

	n := ok(s.MarkRead(ctx, "cy", reply.ID)).get(t)
	if n != 2 {
		t.Fatalf("MarkRead = %d", n)
	}
	unread := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "cy", UnreadOnly: true})).get(t)
	if len(unread) != 1 || unread[0].Message.ID != r2.ID {
		t.Fatalf("unread = %+v", unread)
	}
	all := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "cy"})).get(t)
	if all[0].ReadAt == nil || all[2].ReadAt != nil {
		t.Fatalf("read_at = %+v", all)
	}
	if n := ok(s.MarkRead(ctx, "cy", 0)).get(t); n != 1 {
		t.Fatalf("MarkRead all = %d", n)
	}
	noErr(t, s.Unfollow(ctx, "cy", bus.FollowTarget{Channel: "ops"}))
	post(t, s, bus.PostInput{Channel: "ops", Author: "ana", Text: "quiet"})
	if got := ok(s.Inbox(ctx, bus.InboxQuery{Actor: "cy", UnreadOnly: true})).get(t); len(got) != 0 {
		t.Fatalf("after unfollow = %+v", got)
	}
	if err := s.Follow(ctx, "cy", bus.FollowTarget{Thread: 9999}); !errors.Is(err, bus.ErrNotFound) {
		t.Fatalf("follow unknown thread: %v", err)
	}
}

func channels(t *testing.T, f Factory) {
	s, _ := f(t)
	ctx := context.Background()
	post(t, s, bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "ana", Text: "x"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles-other", Author: "ana", Text: "x"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles", Author: "ana", Text: "x"})
	post(t, s, bus.PostInput{Channel: "dm/ana/bo", Private: true, Author: "ana", Text: "x"})
	// Private applies only on creation.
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
	done := make(chan int64, 1)
	errc := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		h, err := s.Wait(ctx, head)
		done <- h
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	m := post(t, other, bus.PostInput{Channel: "c", Author: "ana", Text: "wake"})
	if h := <-done; h != m.ID {
		t.Fatalf("wait head = %d, want %d (%v)", h, m.ID, <-errc)
	}
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
}

// concurrentWriters posts from two independent handles at once and checks
// every post landed exactly once with distinct ids, and that racing the same
// idempotency key from both handles yields one message.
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
