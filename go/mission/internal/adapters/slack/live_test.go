package slack_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/slack-go/slack"

	"mission.local/prototype/internal/adapters/blobstore"
	mslack "mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/unfurl"
	"mission.local/prototype/internal/ports/bus"
)

func TestLiveRoundTrip(t *testing.T) {
	appToken, botToken := os.Getenv("SLACK_APP_TOKEN"), os.Getenv("SLACK_BOT_TOKEN")
	if appToken == "" || botToken == "" || os.Getenv("MISSION_SLACK_LIVE") != "1" {
		t.Skip("scripts/verify-missions slack --live runs this with SLACK_BOT_TOKEN and SLACK_APP_TOKEN set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	client, err := mslack.Dial(appToken, botToken)
	if err != nil {
		t.Fatal(err)
	}
	api := slack.New(botToken)
	botUser, scopes, err := client.BotUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := api.CreateConversationContext(ctx, slack.CreateConversationParams{ChannelName: fmt.Sprintf("mission-live-%d", time.Now().Unix())})
	if err != nil {
		t.Fatalf("conversations.create (needs channels:manage): %v", err)
	}
	t.Cleanup(func() { cleanup(t, api, ch.ID) })

	store, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	bridge := &mslack.Bridge{Store: store, API: client, BotUser: botUser, Assistant: slices.Contains(scopes, "assistant:write"),
		Config:   mslack.Config{Channels: map[string]string{ch.ID: "live"}, Users: map[string]string{botUser: "live-human"}},
		Username: func(_, name string) string { return name },
		Blob: func(ctx context.Context, a bus.Attachment) ([]byte, error) {
			_, path, err := store.Attachment(ctx, strconv.FormatInt(a.ID, 10))
			if err != nil {
				return nil, err
			}
			return os.ReadFile(path)
		},
		Report: func(err error) { t.Logf("bridge: %v", err) }}
	events := make(chan mslack.Message, 64)
	lctx, stop := context.WithCancel(ctx)
	defer stop()
	go client.Listen(lctx, func(m mslack.Message) {
		select {
		case events <- m:
		default:
		}
	}, func(mslack.Reaction) {})
	cursor, err := bridge.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sync := func() {
		t.Helper()
		rev, err := store.Rev(ctx)
		if err == nil {
			err = bridge.Outbound(ctx, cursor, rev)
		}
		if err != nil {
			t.Fatal(err)
		}
		cursor = rev
	}
	post := func(in bus.PostInput) (bus.Message, bus.SlackLink) {
		t.Helper()
		p, err := store.Post(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		sync()
		link, err := store.SlackLinkByMessage(ctx, p.Message.ID)
		if err != nil {
			t.Fatalf("message %d never reached Slack: %v", p.Message.ID, err)
		}
		return p.Message, link
	}
	one := func(ts string) slack.Message {
		t.Helper()
		h, err := api.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{ChannelID: ch.ID, Latest: ts, Oldest: ts, Inclusive: true, Limit: 1})
		if err != nil || len(h.Messages) != 1 {
			t.Fatalf("conversations.history %s: %v", ts, err)
		}
		return h.Messages[0]
	}

	root, rootLink := post(bus.PostInput{Channel: "live", Author: "aviral/captain-live", Text: "**live** check for @live-human :rocket:"})
	if got := one(rootLink.TS); got.Text != "*live* check for <@"+botUser+"> :rocket:" || got.Username != "aviral/captain-live" {
		t.Fatalf("post = %q by %q", got.Text, got.Username)
	}
	t.Log("post and mention: ok")

	deadline := time.After(20 * time.Second)
	for seen := false; !seen; {
		select {
		case m := <-events:
			if m.TS == rootLink.TS {
				seen = true
				if err := bridge.Inbound(ctx, m); err != nil {
					t.Fatal(err)
				}
			}
		case <-deadline:
			t.Fatal("Socket Mode delivered no message event for the post; check message.channels and the app token")
		}
	}
	if ms, _ := store.Read(ctx, bus.ReadFilter{Channel: "live"}); len(ms) != 1 {
		t.Fatalf("our own post echoed back in: %+v", ms)
	}
	t.Log("socket mode event, no echo: ok")

	if err := store.Typing(ctx, "aviral/judge-live", "live", root.ID); err != nil {
		t.Fatal(err)
	}
	sync()
	if !bridge.Assistant {
		if r, _ := client.BotReactions(ctx, ch.ID, rootLink.TS); !slices.Contains(r, "eyes") {
			t.Fatalf("working 👀 missing: %v", r)
		}
	}
	_, replyLink := post(bus.PostInput{Re: root.ID, Author: "aviral/judge-live", Text: "reply with a file",
		Attachments: []bus.AttachmentInput{{Name: "live.txt", Data: []byte("hello live")}}})
	if r, _ := client.BotReactions(ctx, ch.ID, rootLink.TS); slices.Contains(r, "eyes") {
		t.Fatalf("working 👀 outlived the reply: %v", r)
	}
	t.Logf("working status (assistant %v): ok", bridge.Assistant)

	replies, _, _, err := api.GetConversationRepliesContext(ctx, &slack.GetConversationRepliesParameters{ChannelID: ch.ID, Timestamp: rootLink.TS})
	if err != nil {
		t.Fatal(err)
	}
	var reply, file *slack.Message
	for i := range replies {
		switch {
		case replies[i].Timestamp == replyLink.TS:
			reply = &replies[i]
		case len(replies[i].Files) > 0:
			file = &replies[i]
		}
	}
	if reply == nil || reply.Text != "reply with a file" || reply.ThreadTimestamp != rootLink.TS || file == nil {
		t.Fatalf("thread = %+v", replies)
	}
	data, err := client.DownloadFile(ctx, file.Files[0].URLPrivateDownload, 1<<20)
	if err != nil || string(data) != "hello live" {
		t.Fatalf("file round trip = %q, %v", data, err)
	}
	t.Log("reply and file: ok")

	if _, err := store.Edit(ctx, root.Author, root.ID, "~~live~~ edited", bus.AnyRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := store.React(ctx, "aviral/captain-live", root.ID, "tada", false); err != nil {
		t.Fatal(err)
	}
	sync()
	if got := one(rootLink.TS); got.Text != "~live~ edited" {
		t.Fatalf("edit = %q", got.Text)
	}
	if r, err := client.BotReactions(ctx, ch.ID, rootLink.TS); err != nil || !slices.Contains(r, "tada") {
		t.Fatalf("reaction = %v, %v", r, err)
	}
	t.Log("edit and reaction: ok")

	permalink, err := api.GetPermalinkContext(ctx, &slack.PermalinkParameters{Channel: ch.ID, Ts: rootLink.TS})
	if err != nil {
		t.Fatal(err)
	}
	r := unfurl.New(nil, nil)
	r.Getenv = func(k string) string {
		if k == unfurl.SlackTokenEnv {
			return botToken
		}
		return ""
	}
	if u, err := r.Fetch(ctx, permalink); err != nil || u.Kind != bus.UnfurlSlack || !strings.Contains(u.Title, "edited") {
		t.Fatalf("permalink card = %+v, %v", u, err)
	}
	t.Log("permalink preview: ok")
}

func cleanup(t *testing.T, api *slack.Client, channel string) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	h, err := api.GetConversationHistoryContext(ctx, &slack.GetConversationHistoryParameters{ChannelID: channel, Limit: 100})
	if err == nil {
		for _, m := range h.Messages {
			replies, _, _, _ := api.GetConversationRepliesContext(ctx, &slack.GetConversationRepliesParameters{ChannelID: channel, Timestamp: m.Timestamp})
			for _, r := range append(replies, m) {
				for _, f := range r.Files {
					api.DeleteFileContext(ctx, f.ID)
				}
				api.DeleteMessageContext(ctx, channel, r.Timestamp)
			}
		}
	}
	if err := api.ArchiveConversationContext(ctx, channel); err != nil {
		t.Logf("archive the scratch channel by hand: %v", err)
	}
}
