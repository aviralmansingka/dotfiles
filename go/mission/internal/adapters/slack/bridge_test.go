package slack

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/slack/slacktest"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

type harness struct {
	t       *testing.T
	ctx     context.Context
	store   *sqlitebus.Store
	api     *slacktest.API
	bridge  *Bridge
	reports []string
	debugs  []string
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	store, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	api := &slacktest.API{Names: map[string]string{"U0999": "Guest"}}
	cfg := Config{Channels: map[string]string{"C0123": "general", "C0456": "commander"}, Users: map[string]string{"U0456": "aviral"}}
	blob := func(ctx context.Context, a bus.Attachment) ([]byte, error) {
		_, path, err := store.Attachment(ctx, strconv.FormatInt(a.ID, 10))
		if err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	}
	h := &harness{t: t, ctx: ctx, store: store, api: api}
	h.bridge = &Bridge{Store: store, API: api, Config: cfg, BotUser: "UBOT", Username: func(_, name string) string { return "badge " + name }, Blob: blob,
		Report: func(err error) { h.reports = append(h.reports, err.Error()) },
		Debug:  func(format string, args ...any) { h.debugs = append(h.debugs, fmt.Sprintf(format, args...)) }}
	return h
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
	rev, err := h.store.Rev(h.ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	cursor, err := h.store.SlackCursor(h.ctx)
	if err != nil && !errors.Is(err, bus.ErrNotFound) {
		h.t.Fatal(err)
	}
	if err := h.bridge.Outbound(h.ctx, cursor, rev); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) reaction(r Reaction) {
	h.t.Helper()
	if err := h.bridge.InboundReaction(h.ctx, r); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) message(id int64) bus.Message {
	h.t.Helper()
	m, err := h.bridge.message(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	return m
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

func TestCursorResumesFromTheLastSyncedChange(t *testing.T) {
	h := newHarness(t)
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "before the first run"})
	if cursor, err := h.bridge.Cursor(h.ctx); err != nil || cursor != 1 {
		t.Fatalf("first run cursor = %d, %v", cursor, err)
	}
	h.outbound()
	synced := h.messages()[0]
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "while down"})
	if _, err := h.store.Edit(h.ctx, "aviral", synced.ID, "edited while down", bus.AnyRevision); err != nil {
		t.Fatal(err)
	}
	if cursor, err := h.bridge.Cursor(h.ctx); err != nil || cursor != 1 {
		t.Fatalf("restart cursor = %d, %v", cursor, err)
	}
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 2 || posts[0].Text != "edited while down" || posts[1].Text != "while down" {
		t.Fatalf("posts = %+v", posts)
	}
}

func TestEditsAndDeletesSyncBothWays(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "frm slack", TS: "1.000100"})
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "guest", TS: "1.000200"})
	h.inbound(Message{Channel: "C0123", User: "U0456", SubType: "message_changed", Text: "from <@U0999>", TS: "1.000100"})
	h.inbound(Message{Channel: "C0123", User: "U0999", SubType: "message_deleted", TS: "1.000200"})
	h.inbound(Message{Channel: "C0123", User: "U0456", SubType: "message_changed", Text: "unlinked", TS: "9.000100"})
	ms := h.messages()
	if ms[0].Text != "from @**Guest**" || ms[0].Revision != 1 || ms[1].DeletedAt == nil {
		t.Fatalf("messages after Slack edits = %+v", ms)
	}
	h.outbound()
	if calls := h.api.Calls(); calls != 0 {
		t.Fatalf("Slack edits echoed back with %d calls", calls)
	}
	m := h.post(bus.PostInput{Channel: "general", Author: "aviral/captain-bus", Text: "draft"})
	gone := h.post(bus.PostInput{Channel: "general", Author: "aviral/captain-bus", Text: "oops"})
	h.outbound()
	if _, err := h.store.Edit(h.ctx, m.Author, m.ID, "final for @aviral", bus.AnyRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.Delete(h.ctx, gone.Author, gone.ID); err != nil {
		t.Fatal(err)
	}
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 2 || posts[0].Text != "final for <@U0456>" || !posts[1].Deleted {
		t.Fatalf("posts = %+v", posts)
	}
	h.inbound(Message{Channel: "C0123", User: "UBOT", BotID: "B1", SubType: "message_changed", Text: "echo", TS: posts[0].TS})
	h.inbound(Message{Channel: "C0123", SubType: "message_deleted", TS: posts[0].TS})
	if got := h.message(m.ID); got.Text != "final for @aviral" || got.DeletedAt != nil {
		t.Fatalf("our own edit came back in: %+v", got)
	}
}

func TestReactionsSyncBothWays(t *testing.T) {
	h := newHarness(t)
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "from slack", TS: "1.000100"})
	id := h.messages()[0].ID
	h.reaction(Reaction{Channel: "C0123", TS: "1.000100", User: "U0456", Name: "+1::skin-tone-3"})
	h.reaction(Reaction{Channel: "C0123", TS: "1.000100", User: "U0999", Name: "eyes"})
	h.reaction(Reaction{Channel: "C0123", TS: "1.000100", User: "U0999", Name: "rocket"})
	h.reaction(Reaction{Channel: "C0123", TS: "1.000100", User: "U0999", Name: "Not An Emoji"})
	h.reaction(Reaction{Channel: "C0123", TS: "1.000100", User: "UBOT", Name: "tada"})
	h.reaction(Reaction{Channel: "C0123", TS: "9.000100", User: "U0456", Name: "eyes"})
	if got := h.message(id); fmt.Sprint(got.Reactions) != "map[eyes:[slack.U0999] rocket:[slack.U0999] thumbs_up:[aviral]]" {
		t.Fatalf("reactions = %v", got.Reactions)
	}
	if len(h.debugs) != 1 || !strings.Contains(h.debugs[0], ":Not An Emoji:") {
		t.Fatalf("debug = %q", h.debugs)
	}
	h.reaction(Reaction{Channel: "C0123", TS: "1.000100", User: "U0999", Name: "eyes", Removed: true})
	h.outbound()
	if calls := h.api.Calls(); calls != 0 {
		t.Fatalf("Slack reactions echoed back with %d calls", calls)
	}
	m := h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "from the bus"})
	h.outbound()
	for _, r := range []struct {
		actor, emoji string
		remove       bool
	}{{"aviral/captain-bus", "thumbs_up", false}, {"aviral/captain-bus", "tada", false}, {"aviral", "heart", false}, {"aviral/captain-bus", "tada", true},
		{"aviral/judge", "eyes", false}, {"bo", "eyes", false}, {"aviral/judge", "🚀", false}, {"aviral/judge", "thumbs_down", false}} {
		if _, err := h.store.React(h.ctx, r.actor, m.ID, r.emoji, r.remove); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.store.React(h.ctx, "aviral/judge", id, "smile", false); err != nil {
		t.Fatal(err)
	}
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 1 || fmt.Sprint(h.api.Reactions("C0123", posts[0].TS)) != "[+1 -1 eyes rocket]" || fmt.Sprint(h.api.Reactions("C0123", "1.000100")) != "[smile]" {
		t.Fatalf("Slack reactions = %v and %v", h.api.Reactions("C0123", posts[0].TS), h.api.Reactions("C0123", "1.000100"))
	}
}

func TestFilesSyncBothWays(t *testing.T) {
	h := newHarness(t)
	h.api.SetFile("https://files.slack.test/a", []byte("hello"))
	h.api.SetFile("https://files.slack.test/big", make([]byte, bus.MaxAttachmentSize+1))
	h.inbound(Message{Channel: "C0123", User: "U0456", SubType: "file_share", TS: "1.000100", Files: []File{
		{Name: "notes.txt", Size: 5, URL: "https://files.slack.test/a"},
		{Name: "huge.bin", Size: bus.MaxAttachmentSize + 1, URL: "https://files.slack.test/big"},
		{Name: "liar.bin", Size: 10, URL: "https://files.slack.test/big"},
	}})
	ms := h.messages()
	if len(ms) != 1 || ms[0].Text != "notes.txt" || len(ms[0].Attachments) != 1 || ms[0].Attachments[0].Size != 5 {
		t.Fatalf("messages = %+v", ms)
	}
	if len(h.reports) != 2 || !strings.Contains(h.reports[0], "huge.bin") || !strings.Contains(h.reports[1], "liar.bin") {
		t.Fatalf("reports = %q", h.reports)
	}
	h.outbound()
	if ups := h.api.Uploads(); len(ups) != 0 {
		t.Fatalf("a Slack file echoed back: %+v", ups)
	}
	root := h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "logs", Attachments: []bus.AttachmentInput{{Name: "a.log", Data: []byte("one")}}})
	h.post(bus.PostInput{Re: root.ID, Author: "aviral", Text: "more", Attachments: []bus.AttachmentInput{{Name: "b.log", Data: []byte("two")}}})
	h.outbound()
	posts, ups := h.api.Posts(), h.api.Uploads()
	if len(posts) != 2 || len(ups) != 2 || ups[0].Name != "a.log" || string(ups[0].Data) != "one" || ups[0].ThreadTS != posts[0].TS ||
		ups[1].Name != "b.log" || ups[1].ThreadTS != posts[0].TS || ups[1].Channel != "C0123" {
		t.Fatalf("posts = %+v, uploads = %+v", posts, ups)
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

type typers struct {
	*sqlitebus.Store
	list []bus.Typer
}

func (s *typers) Typers(context.Context) ([]bus.Typer, error) { return s.list, nil }

func (h *harness) slackThread() (root, trigger bus.Message) {
	h.t.Helper()
	h.inbound(Message{Channel: "C0123", User: "U0456", Text: "can someone look", TS: "1.000100"})
	h.inbound(Message{Channel: "C0123", User: "U0999", Text: "@captain-bus please", TS: "1.000200", ThreadTS: "1.000100"})
	ms := h.messages()
	return ms[0], ms[1]
}

func TestWorkingStatusShowsUntilTheReply(t *testing.T) {
	h := newHarness(t)
	h.bridge.Assistant = true
	root, trigger := h.slackThread()
	h.outbound()
	if err := h.store.Typing(h.ctx, "aviral/captain-bus", "general", root.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Typing(h.ctx, "aviral/judge", "general", root.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.store.Typing(h.ctx, "aviral", "general", root.ID); err != nil {
		t.Fatal(err)
	}
	h.outbound()
	want := []slacktest.Status{{Channel: "C0123", ThreadTS: "1.000100", Status: "is thinking…"}}
	if got := h.api.Statuses(); !slices.Equal(got, want) {
		t.Fatalf("statuses = %+v", got)
	}
	if _, err := h.store.React(h.ctx, "aviral/captain-bus", trigger.ID, "eyes", false); err != nil {
		t.Fatal(err)
	}
	h.post(bus.PostInput{Re: root.ID, Author: "aviral/captain-bus", Text: "on it"})
	h.post(bus.PostInput{Re: root.ID, Author: "aviral/judge", Text: "seconded"})
	h.outbound()
	want = append(want, slacktest.Status{Channel: "C0123", ThreadTS: "1.000100"})
	if got := h.api.Statuses(); !slices.Equal(got, want) {
		t.Fatalf("statuses after the replies = %+v", got)
	}
	if r := h.api.Reactions("C0123", "1.000200"); len(r) != 0 {
		t.Fatalf("an agent's 👀 ack mirrored as a lasting reaction: %v", r)
	}
}

func TestWorkingFallsBackToEyesWithoutTheAssistantScope(t *testing.T) {
	h := newHarness(t)
	h.bridge.Assistant = true
	h.api.NoStatus = true
	root, _ := h.slackThread()
	if err := h.store.Typing(h.ctx, "aviral/captain-bus", "general", root.ID); err != nil {
		t.Fatal(err)
	}
	h.outbound()
	if got := h.api.Reactions("C0123", "1.000200"); fmt.Sprint(got) != "[eyes]" || h.bridge.Assistant || len(h.reports) != 1 {
		t.Fatalf("reactions = %v, assistant %v, reports %q", got, h.bridge.Assistant, h.reports)
	}
	if _, err := h.store.React(h.ctx, "aviral/captain-bus", root.ID, "tada", false); err != nil {
		t.Fatal(err)
	}
	h.outbound()
	if got := h.api.Reactions("C0123", "1.000200"); fmt.Sprint(got) != "[eyes]" {
		t.Fatalf("a reaction sync dropped the 👀 while the agent works: %v", got)
	}
	h.post(bus.PostInput{Re: root.ID, Author: "aviral/captain-bus", Text: "done"})
	h.outbound()
	if got := h.api.Reactions("C0123", "1.000200"); len(got) != 0 {
		t.Fatalf("the 👀 outlived the reply: %v", got)
	}
}

func TestWorkingClearsWhenTypingStopsWithoutAReply(t *testing.T) {
	h := newHarness(t)
	root, _ := h.slackThread()
	busy := &typers{Store: h.store, list: []bus.Typer{{Actor: "aviral/captain-bus", Channel: "general", Thread: root.ID}, {Actor: "aviral/captain-bus", Channel: "general", Thread: 0}}}
	h.bridge.Store = busy
	if err := h.bridge.Working(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.api.Reactions("C0123", "1.000200"); fmt.Sprint(got) != "[eyes]" || !h.bridge.busy() {
		t.Fatalf("reactions = %v", got)
	}
	busy.list = nil
	if err := h.bridge.Working(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.api.Reactions("C0123", "1.000200"); len(got) != 0 || h.bridge.busy() {
		t.Fatalf("a failed turn left the 👀: %v", got)
	}
}

func TestAgentsPostUnderTheirOwnNameAndIcon(t *testing.T) {
	h := newHarness(t)
	root := h.post(bus.PostInput{Channel: "general", Author: "aviral/captain-bus", Text: "## Status\n- **green**"})
	h.post(bus.PostInput{Re: root.ID, Author: "aviral/judge", Text: "agreed"})
	h.post(bus.PostInput{Re: root.ID, Author: "aviral/captain-bus", Text: "thanks"})
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 3 || posts[0].Text != "*Status*\n• *green*" || posts[1].ThreadTS != posts[0].TS || posts[2].ThreadTS != posts[0].TS {
		t.Fatalf("posts = %+v", posts)
	}
	if posts[0].Username != "badge aviral/captain-bus" || posts[1].Username != "badge aviral/judge" ||
		posts[0].Icon != posts[2].Icon || posts[0].Icon != Icon("aviral/captain-bus") || !strings.HasPrefix(posts[0].Icon, ":") {
		t.Fatalf("identities = %+v", posts)
	}
}

func TestCodyAnsweringAtTheTopLevelOfCommanderMarksThePostWithEyes(t *testing.T) {
	h := newHarness(t)
	h.bridge.Assistant = true
	h.inbound(Message{Channel: "C0456", User: "U0456", Text: "what's running?", TS: "1.000100"})
	h.inbound(Message{Channel: "C0456", User: "U0456", Text: "and the deploy?", TS: "1.000200"})
	busy := &typers{Store: h.store, list: []bus.Typer{{Actor: "aviral/commander", Channel: "commander", Thread: 0}, {Actor: "aviral/captain-bus", Channel: "general", Thread: 0}}}
	h.bridge.Store = busy
	if err := h.bridge.Working(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.api.Reactions("C0456", "1.000200"); fmt.Sprint(got) != "[eyes]" || len(h.api.Reactions("C0456", "1.000100")) != 0 || len(h.api.Statuses()) != 0 {
		t.Fatalf("reactions = %v, statuses = %+v", got, h.api.Statuses())
	}
	busy.list = nil
	if err := h.bridge.Working(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.api.Reactions("C0456", "1.000200"); len(got) != 0 || h.bridge.busy() {
		t.Fatalf("the 👀 outlived Cody's turn: %v", got)
	}
}

func TestAMissionChannelMirrorsItsCrewByShortName(t *testing.T) {
	h := newHarness(t)
	h.bridge.Config.Channels["C0789"] = "m/dotfiles/bus-store"
	for _, a := range []string{"aviral/captain-bus-store", "aviral/trooper-bus-store-1"} {
		if err := h.store.RegisterActor(h.ctx, a, ""); err != nil {
			t.Fatal(err)
		}
	}
	h.post(bus.PostInput{Channel: "m/dotfiles/bus-store", Author: "aviral/trooper-bus-store-1", Text: "@captain-bus-store S02 is done", Mentions: []string{"aviral/captain-bus-store"}})
	h.post(bus.PostInput{Channel: "general", Author: "aviral/trooper-bus-store-1", Text: "@captain-bus-store lunch?", Mentions: []string{"aviral/captain-bus-store"}})
	h.outbound()
	posts := h.api.Posts()
	if len(posts) != 2 || posts[0].Channel != "C0789" || posts[0].Username != "badge trooper-1" || posts[0].Text != "@captain S02 is done" {
		t.Fatalf("mission channel posts = %+v", posts)
	}
	if posts[1].Channel != "C0123" || posts[1].Username != "badge aviral/trooper-bus-store-1" || posts[1].Text != "@captain-bus-store lunch?" {
		t.Fatalf("general keeps full names: %+v", posts[1])
	}
	h.inbound(Message{Channel: "C0789", User: "U0456", Text: "@captain status?", TS: "1700000000.000900"})
	ms := h.messages()
	if last := ms[len(ms)-1]; last.Text != "@captain status?" || !slices.Equal(last.Mentions, []string{"aviral/captain-bus-store"}) {
		t.Fatalf("Slack @captain became %+v", last)
	}
}
