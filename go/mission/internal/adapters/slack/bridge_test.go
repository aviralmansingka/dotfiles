package slack

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/slack/slacktest"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

type harness struct {
	t      *testing.T
	ctx    context.Context
	store  *sqlitebus.Store
	api    *slacktest.API
	bridge *Bridge
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	store, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	api := &slacktest.API{Names: map[string]string{"U0999": "Guest"}}
	cfg := Config{Channels: map[string]string{"C0123": "general", "C0456": "commander"}, Users: map[string]string{"U0456": "aviral"}}
	return &harness{t: t, ctx: ctx, store: store, api: api, bridge: &Bridge{Store: store, API: api, Config: cfg, BotUser: "UBOT", Username: func(a string) string { return "badge " + a }}}
}

func (h *harness) inbound(m Message) {
	h.t.Helper()
	if err := h.bridge.Inbound(h.ctx, m); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) post(in bus.PostInput) bus.Message {
	h.t.Helper()
	r, err := h.store.Post(h.ctx, in)
	if err != nil {
		h.t.Fatal(err)
	}
	return r.Message
}

func (h *harness) messages() []bus.Message {
	h.t.Helper()
	ms, err := h.store.Read(h.ctx, bus.ReadFilter{})
	if err != nil {
		h.t.Fatal(err)
	}
	return ms
}

func (h *harness) outbound() {
	h.t.Helper()
	head, err := h.store.Head(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.bridge.Outbound(h.ctx, 0, head); err != nil {
		h.t.Fatal(err)
	}
}

func TestInboundPostsAsMappedActor(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "hello from slack", TS: "1.000100"})
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "guest here", TS: "1.000200"})
	h.inbound(Message{Channel: "C9999", User: "U0456", Text: "unmapped channel", TS: "1.000300"})
	h.inbound(Message{Channel: "C0123", User: "UBOT", Text: "our own echo", TS: "1.000400"})
	h.inbound(Message{Channel: "C0123", User: "U0777", BotID: "B1", Text: "another bot", TS: "1.000500"})
	h.inbound(Message{Channel: "C0123", User: "U0456", SubType: "message_changed", Text: "edit", TS: "1.000600"})
	ms := h.messages()
	if len(ms) != 2 || ms[0].Author != "aviral" || ms[0].Channel != "general" || ms[0].IdempotencyKey != "slack:C0123:1.000100" || ms[1].Author != "slack.U0999" {
		t.Fatalf("messages = %+v", ms)
	}
	link, err := h.store.SlackLinkByMessage(h.ctx, ms[0].ID)
	if err != nil || link != (bus.SlackLink{Message: ms[0].ID, Channel: "C0123", TS: "1.000100", Origin: bus.SlackOriginSlack}) {
		t.Fatalf("link = %+v, %v", link, err)
	}
	actors, _ := h.store.Actors(h.ctx)
	if i := slices.IndexFunc(actors, func(a bus.Actor) bool { return a.ID == "slack.U0999" }); i < 0 || actors[i].Name != "Guest" {
		t.Fatalf("actors = %+v", actors)
	}
}

func TestInboundReplyThreads(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "root", TS: "1.000100"})
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "reply", TS: "1.000200", ThreadTS: "1.000100"})
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "orphan", TS: "1.000300", ThreadTS: "0.000001"})
	ms := h.messages()
	if len(ms) != 3 || ms[1].Re != ms[0].ID || ms[2].Re != 0 {
		t.Fatalf("messages = %+v", ms)
	}
}

func TestInboundDedupesRedelivery(t *testing.T) {
	h := newHarness(t)
	m := Message{Channel: "C0123", User: "U0456", Text: "once", TS: "1.000100"}
	h.inbound(m)
	h.inbound(m)
	if ms := h.messages(); len(ms) != 1 {
		t.Fatalf("redelivery posted twice: %+v", ms)
	}
}

func TestInboundUnknownMentionKeptAsText(t *testing.T) {
	h := newHarness(t)
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "seen"})
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "ping @nobody, <@U0888> and <@U0456>", TS: "1.000100"})
	ms := h.messages()
	got := ms[len(ms)-1]
	if got.Text != "ping @nobody, @slack.U0888 and @aviral" || !slices.Equal(got.Mentions, []string{"aviral"}) {
		t.Fatalf("message = %+v", got)
	}
}

func TestOutboundSkipsSlackOrigin(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "from slack", TS: "1.000100"})
	h.outbound()
	if posts := h.api.Posts(); len(posts) != 0 {
		t.Fatalf("echoed a Slack message: %+v", posts)
	}
	m := h.post(bus.PostInput{Channel: "general", Author: "aviral/captain-bus", Text: "from the bus"})
	h.outbound()
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 1 || posts[0].Channel != "C0123" || posts[0].Username != "badge aviral/captain-bus" || posts[0].Text != "from the bus" {
		t.Fatalf("posts = %+v", posts)
	}
	link, err := h.store.SlackLinkByMessage(h.ctx, m.ID)
	if err != nil || link.TS != posts[0].TS || link.Origin != bus.SlackOriginBus {
		t.Fatalf("link = %+v, %v", link, err)
	}
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "from the bus", TS: posts[0].TS})
	if ms := h.messages(); len(ms) != 2 {
		t.Fatalf("our own post came back in: %+v", ms)
	}
}

func TestOutboundThreadsReply(t *testing.T) {
	h := newHarness(t)
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "hello"})
	root := h.post(bus.PostInput{Channel: "commander", Author: "aviral/commander", Text: "question for @aviral", Mentions: []string{"aviral"}})
	h.post(bus.PostInput{Channel: "elsewhere", Author: "aviral", Text: "not synced"})
	h.post(bus.PostInput{Re: root.ID, Author: "aviral/commander", Text: "more <detail>"})
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 3 || posts[1].Text != "question for <@U0456>" || posts[1].ThreadTS != "" || posts[2].ThreadTS != posts[1].TS || posts[2].Text != "more &lt;detail&gt;" || posts[2].Channel != "C0456" {
		t.Fatalf("posts = %+v", posts)
	}
}

func TestCursorResumesAfterLastSyncedMessage(t *testing.T) {
	h := newHarness(t)
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "before the first run"})
	if cursor, err := h.bridge.Cursor(h.ctx); err != nil || cursor != 1 {
		t.Fatalf("first run cursor = %d, %v", cursor, err)
	}
	h.outbound()
	missed := h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "while down"})
	if cursor, err := h.bridge.Cursor(h.ctx); err != nil || cursor != missed.ID-1 {
		t.Fatalf("restart cursor = %d, %v", cursor, err)
	}
}

func TestSyncPostsNewBusMessages(t *testing.T) {
	h := newHarness(t)
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	cursor, err := h.bridge.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- h.bridge.Sync(ctx, cursor) }()
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "live"})
	deadline := time.Now().Add(5 * time.Second)
	for len(h.api.Posts()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	if posts := h.api.Posts(); len(posts) != 1 || posts[0].Text != "live" {
		t.Fatalf("posts = %+v", posts)
	}
}
