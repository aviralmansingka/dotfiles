package main

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/slack"
	"mission.local/prototype/internal/adapters/slack/slacktest"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

const fakeCodyPi = `#!/bin/sh
n=$(ls "$FAKE_LOG" | grep -c '^brief\.')
for a; do case "$a" in @*) cp "${a#@}" "$FAKE_LOG/brief.$n";; esac; done
echo "Nothing is running, said $MISSION_DISPATCH_ACTOR."
`

var codyPersona, _ = filepath.Abs("../../../../pi/.pi/agent/extensions/interactive-subagents/agents/mission-commander.md")

type codyWorld struct {
	t      *testing.T
	ctx    context.Context
	store  *sqlitebus.Store
	api    *slacktest.API
	bridge *slack.Bridge
	logs   string
	lab    string
}

func newCodyWorld(t *testing.T) *codyWorld {
	t.Helper()
	bin, logs := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "pi"), []byte(fakeCodyPi), 0o755))
	t.Setenv("PATH", bin+":"+pathWithoutRex(t))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FAKE_LOG", logs)
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("USER", "aviral")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MISSION_DISPATCH_HARNESS", "MISSION_DISPATCH_MODEL"} {
		t.Setenv(k, "")
	}
	t.Setenv("MISSION_DISPATCH_CWD", t.TempDir())
	lab := filepath.Join(t.TempDir(), "dispatch-commander.yaml")
	must(t, os.WriteFile(lab, []byte("claim: [commander]\nactors:\n  commander: {harness: pi, prompt_file: "+codyPersona+"}\n"), 0o600))
	t.Setenv("MISSION_DISPATCH_CONFIG", lab)
	busPath := filepath.Join(t.TempDir(), "bus.db")
	t.Setenv("MISSION_BUS", busPath)
	ctx := context.Background()
	store, err := openSQLite(ctx, busPath)
	must(t, err)
	t.Cleanup(func() { store.Close() })
	_, err = store.DispatchFloor(ctx)
	must(t, err)
	must(t, store.SetSlackCursor(ctx, 0))
	args, err := parseArgs([]string{"slack", "run"})
	must(t, err)
	api := &slacktest.API{Names: map[string]string{"U0999": "Guest"}}
	bridge := &slack.Bridge{Store: decisionBus{Store: store, Args: args}, API: api, BotUser: "UCODY", Username: slackUsername, Assistant: true,
		Config: slack.Config{Channels: map[string]string{"C0123": "general", "C0777": "commander"}, Users: map[string]string{"U0456": "aviral"}}}
	return &codyWorld{t: t, ctx: ctx, store: store, api: api, bridge: bridge, logs: logs, lab: lab}
}

func (w *codyWorld) slack(m slack.Message) bus.Message {
	w.t.Helper()
	m.Channel = cmp.Or(m.Channel, "C0123")
	must(w.t, w.bridge.Inbound(w.ctx, m))
	link, err := w.store.SlackLinkByTS(w.ctx, m.Channel, m.TS)
	must(w.t, err)
	return w.message(link.Message)
}

func (w *codyWorld) message(id int64) bus.Message {
	w.t.Helper()
	ms, err := w.store.Read(w.ctx, bus.ReadFilter{After: id - 1, Before: id + 1})
	must(w.t, err)
	if len(ms) != 1 {
		w.t.Fatalf("message %d: %+v", id, ms)
	}
	return ms[0]
}

func (w *codyWorld) dispatch() []bus.DispatchJob {
	w.t.Helper()
	code, jobs, out := dispatchOnce(w.t)
	if code != 0 {
		w.t.Fatalf("dispatch --once exit %d\n%s", code, out)
	}
	return jobs
}

func (w *codyWorld) outbound() []slacktest.Post {
	w.t.Helper()
	cursor, err := w.bridge.Cursor(w.ctx)
	must(w.t, err)
	rev, err := w.store.Rev(w.ctx)
	must(w.t, err)
	must(w.t, w.bridge.Outbound(w.ctx, cursor, rev))
	return w.api.Posts()
}

func (w *codyWorld) briefs() []string {
	w.t.Helper()
	var out []string
	for i := 0; ; i++ {
		data, err := os.ReadFile(filepath.Join(w.logs, "brief."+string(rune('0'+i))))
		if err != nil {
			return out
		}
		out = append(out, string(data))
	}
}

func (w *codyWorld) replyIn(root int64) bus.Message {
	w.t.Helper()
	thread, err := w.store.Read(w.ctx, bus.ReadFilter{Thread: root})
	must(w.t, err)
	var replies []bus.Message
	for _, m := range thread {
		if m.Author == "aviral/commander" {
			replies = append(replies, m)
		}
	}
	if len(replies) != 1 {
		w.t.Fatalf("commander replies in thread %d: %+v", root, thread)
	}
	return replies[0]
}

func (w *codyWorld) answered(tag bus.Message, wantThreadTS string) slacktest.Post {
	w.t.Helper()
	jobs := w.dispatch()
	if len(jobs) != 1 || jobs[0].Actor != "aviral/commander" || jobs[0].Message != tag.ID || jobs[0].State != "done" {
		w.t.Fatalf("jobs = %+v, want one done job for the commander on #%d", jobs, tag.ID)
	}
	root := tag.ID
	if tag.Re != 0 {
		root = tag.Re
	}
	reply := w.replyIn(root)
	if reply.Re != root || reply.ReplyTo != tag.ID || reply.Text != "Nothing is running, said aviral/commander." {
		w.t.Fatalf("reply = %+v", reply)
	}
	if !slices.Contains(w.message(tag.ID).Reactions["eyes"], "aviral/commander") {
		w.t.Fatalf("no 👀 from the commander on %+v", w.message(tag.ID))
	}
	before := len(w.api.Posts())
	posts := w.outbound()
	var mine []slacktest.Post
	for _, p := range posts[before:] {
		if p.Text == reply.Text {
			mine = append(mine, p)
		}
	}
	if len(mine) != 1 || mine[0].Channel != slackChannel(tag.Channel) || mine[0].ThreadTS != wantThreadTS || mine[0].Username != "" || mine[0].Icon != "" {
		w.t.Fatalf("Slack got %+v, want Cody's reply once, threaded under %s, as the app", posts[before:], wantThreadTS)
	}
	must(w.t, w.bridge.Inbound(w.ctx, slack.Message{Channel: mine[0].Channel, User: "UCODY", BotID: "BCODY", Text: mine[0].Text, TS: mine[0].TS, ThreadTS: mine[0].ThreadTS}))
	if again := w.replyIn(root); again.ID != reply.ID {
		w.t.Fatalf("Cody's Slack post echoed into the bus: %+v", again)
	}
	return mine[0]
}

func assertCody(t *testing.T, brief, text string) {
	t.Helper()
	if !strings.HasPrefix(brief, "You are Cody, the commander.") || !strings.Contains(brief, "You are @commander (aviral/commander)") ||
		!strings.Contains(brief, text) || strings.Contains(brief, "name: mission-commander") {
		t.Fatalf("brief does not carry Cody's persona and the tag:\n%s", brief)
	}
}

func TestTaggingCodyInSlackEqualsMessagingTheCommanderInHolotable(t *testing.T) {
	w := newCodyWorld(t)

	tag := w.slack(slack.Message{User: "U0456", Text: "<@UCODY> what's running?", TS: "1700000000.000100"})
	if tag.Author != "aviral" || tag.Text != "@aviral/commander what's running?" || !slices.Equal(tag.Mentions, []string{"aviral/commander"}) {
		t.Fatalf("Slack tag became %+v", tag)
	}
	if ms, _ := w.store.Read(w.ctx, bus.ReadFilter{}); len(ms) != 1 {
		t.Fatalf("bus = %+v, want one post", ms)
	}
	fromSlack := w.answered(tag, "1700000000.000100")

	holo := busOK(t, "aviral", "post", "general", "@commander what's running?", "--as", "").Data.Message
	if !slices.Equal(holo.Mentions, tag.Mentions) || holo.Author != tag.Author {
		t.Fatalf("holotable post %+v mentions differently from the Slack tag %+v", holo, tag)
	}
	mirrored := w.outbound()
	holoTS := ""
	for _, p := range mirrored {
		if p.Text == "<@UCODY> what's running?" && p.ThreadTS == "" {
			holoTS = p.TS
		}
	}
	if holoTS == "" {
		t.Fatalf("the holotable post did not reach Slack: %+v", mirrored)
	}
	fromHolo := w.answered(holo, holoTS)

	briefs := w.briefs()
	if len(briefs) != 2 {
		t.Fatalf("briefs = %d, want one fresh Cody session per thread", len(briefs))
	}
	assertCody(t, briefs[0], "@aviral/commander what's running?")
	assertCody(t, briefs[1], "@commander what's running?")
	if fromSlack.Text != fromHolo.Text || fromSlack.Username != fromHolo.Username || fromSlack.Icon != fromHolo.Icon {
		t.Fatalf("Slack and holotable tags answered differently: %+v vs %+v", fromSlack, fromHolo)
	}
}

func TestOnAFreshBusTheCommanderCanBeTaggedOnceHisDispatcherRuns(t *testing.T) {
	w := newCodyWorld(t)
	if jobs := w.dispatch(); len(jobs) != 0 {
		t.Fatalf("an empty bus woke %+v", jobs)
	}
	holo := busOK(t, "aviral", "post", "general", "@commander what's running?", "--as", "").Data.Message
	if !slices.Equal(holo.Mentions, []string{"aviral/commander"}) {
		t.Fatalf("holotable tag became %+v", holo)
	}
	jobs := w.dispatch()
	if len(jobs) != 1 || jobs[0].Actor != "aviral/commander" || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v, want Cody to answer", jobs)
	}
	w.replyIn(holo.ID)
}

func TestAnUnmappedSlackPersonCannotWakeCody(t *testing.T) {
	w := newCodyWorld(t)
	tag := w.slack(slack.Message{User: "U0999", Text: "<@UCODY> what's running?", TS: "1700000000.000200"})
	if tag.Author != "slack.U0999" || len(tag.Mentions) != 0 {
		t.Fatalf("unmapped tag became %+v", tag)
	}
	if jobs := w.dispatch(); len(jobs) != 0 {
		t.Fatalf("an unmapped Slack person woke %+v", jobs)
	}
}

func TestTaggingCodyInsideASlackThreadAnswersInThatThread(t *testing.T) {
	w := newCodyWorld(t)
	root := w.slack(slack.Message{User: "U0456", Text: "deploy plan for tonight", TS: "1700000000.000300"})
	if jobs := w.dispatch(); len(jobs) != 0 {
		t.Fatalf("an untagged post woke %+v", jobs)
	}
	tag := w.slack(slack.Message{User: "U0456", Text: "<@UCODY> anything blocking?", TS: "1700000000.000301", ThreadTS: "1700000000.000300"})
	if tag.Re != root.ID {
		t.Fatalf("the Slack thread reply landed outside the bus thread: %+v", tag)
	}
	w.answered(tag, "1700000000.000300")
	assertCody(t, w.briefs()[0], "@aviral/commander anything blocking?")
	if !strings.Contains(w.briefs()[0], "deploy plan for tonight") {
		t.Fatalf("the brief lacks the thread so far:\n%s", w.briefs()[0])
	}
}

func TestADispatcherThatDoesNotClaimCodyLeavesHisTagsQueued(t *testing.T) {
	w := newCodyWorld(t)
	other := filepath.Join(t.TempDir(), "dispatch.yaml")
	must(t, os.WriteFile(other, []byte("claim: [\"captain-*\"]\n"), 0o600))

	tag := w.slack(slack.Message{User: "U0456", Text: "<@UCODY> what's running?", TS: "1700000000.000400"})
	t.Setenv("MISSION_DISPATCH_CONFIG", other)
	for range 2 {
		if jobs := w.dispatch(); len(jobs) != 0 {
			t.Fatalf("the other dispatcher took %+v", jobs)
		}
	}
	if thread, _ := w.store.Read(w.ctx, bus.ReadFilter{Thread: tag.ID}); len(thread) != 1 || len(thread[0].Reactions) != 0 {
		t.Fatalf("the other dispatcher touched the thread: %+v", thread)
	}
	if posts := w.outbound(); len(posts) != 0 {
		t.Fatalf("Slack saw %+v while the lab was down", posts)
	}
	jobs, err := w.store.DispatchJobs(w.ctx)
	must(t, err)
	if len(jobs) != 1 || jobs[0].State != "queued" || jobs[0].Tries != 0 {
		t.Fatalf("jobs = %+v, want the commander's tag still queued", jobs)
	}

	t.Setenv("MISSION_DISPATCH_CONFIG", w.lab)
	w.answered(tag, "1700000000.000400")
}

func TestTheLabDispatcherLeavesCrewItNeverRanQueued(t *testing.T) {
	w := newCodyWorld(t)
	lab, err := os.ReadFile(w.lab)
	must(t, err)
	must(t, os.WriteFile(w.lab, []byte(strings.Replace(string(lab), "claim: [commander]", `claim: [commander, "captain-*", "trooper-*", "scout-*", "judge-*"]`, 1)), 0o600))

	var tags []int64
	for _, crew := range []string{"captain-harness-smoke", "trooper-harness-smoke-1", "scout-harness-smoke-1", "judge-harness-smoke-1"} {
		id := "aviral/" + crew
		must(t, w.store.RegisterActor(w.ctx, id, ""))
		step, err := w.store.Post(w.ctx, bus.PostInput{Author: id, Channel: "m/sandbox/harness-smoke", Text: crew + " finished S01"})
		must(t, err)
		actors, err := w.store.Actors(w.ctx)
		must(t, err)
		in := bus.PostInput{Author: "aviral", Channel: step.Message.Channel, Re: step.Message.ID, Text: "@" + crew + " is this enough for you to validate it?"}
		in.Mentions, err = bus.ResolveMentions(in.Channel, "aviral", in.Text, actors)
		must(t, err)
		tag, err := w.store.Post(w.ctx, in)
		must(t, err)
		tags = append(tags, tag.Message.ID)
	}
	if jobs := w.dispatch(); len(jobs) != 0 {
		t.Fatalf("the lab took %+v, though no ledger attempt puts that crew on this machine", jobs)
	}
	jobs, err := w.store.DispatchJobs(w.ctx)
	must(t, err)
	if len(jobs) != len(tags) {
		t.Fatalf("jobs = %+v, want one per crew tag", jobs)
	}
	for i, j := range jobs {
		if j.Message != tags[i] || j.State != "queued" || j.Tries != 0 {
			t.Fatalf("jobs = %+v, want every crew tag still queued", jobs)
		}
	}
	if len(w.briefs()) != 0 {
		t.Fatal("a dispatcher ran a harness for the crew")
	}
}

func slackChannel(channel string) string {
	return map[string]string{"general": "C0123", "commander": "C0777"}[channel]
}

func (w *codyWorld) commanderSays(after int64) []bus.Message {
	w.t.Helper()
	ms, err := w.store.Read(w.ctx, bus.ReadFilter{Author: "aviral/commander", After: after})
	must(w.t, err)
	return ms
}

func (w *codyWorld) conversed(post bus.Message) slacktest.Post {
	w.t.Helper()
	jobs := w.dispatch()
	if len(jobs) != 1 || jobs[0].Actor != "aviral/commander" || jobs[0].Message != post.ID || jobs[0].Thread != 0 || jobs[0].State != "done" {
		w.t.Fatalf("jobs = %+v, want one done top-level job for the commander on #%d", jobs, post.ID)
	}
	said := w.commanderSays(post.ID)
	if len(said) != 1 || said[0].Channel != "commander" || said[0].Re != 0 || said[0].ReplyTo != 0 || said[0].Text != "Nothing is running, said aviral/commander." {
		w.t.Fatalf("Cody said %+v, want one top-level reply in commander", said)
	}
	before := len(w.api.Posts())
	posts := w.outbound()
	var mine []slacktest.Post
	for _, p := range posts[before:] {
		if p.Text == said[0].Text {
			mine = append(mine, p)
		}
	}
	if len(mine) != 1 || mine[0].Channel != "C0777" || mine[0].ThreadTS != "" || mine[0].Username != "" || mine[0].Icon != "" {
		w.t.Fatalf("Slack got %+v, want Cody's reply once, top-level in C0777, as the app", posts[before:])
	}
	must(w.t, w.bridge.Inbound(w.ctx, slack.Message{Channel: "C0777", User: "UCODY", BotID: "BCODY", Text: mine[0].Text, TS: mine[0].TS}))
	if again := w.commanderSays(post.ID); len(again) != 1 {
		w.t.Fatalf("Cody's Slack post echoed into the bus: %+v", again)
	}
	return mine[0]
}

func TestInTheCommanderChannelCodyAnswersUntaggedTopLevelPostsAtTheTopLevel(t *testing.T) {
	w := newCodyWorld(t)
	w.dispatch()
	holo := busOK(t, "aviral", "post", "commander", "what's running?", "--as", "").Data.Message
	if len(holo.Mentions) != 0 {
		t.Fatalf("an untagged post mentions %v", holo.Mentions)
	}
	w.conversed(holo)

	fromSlack := w.slack(slack.Message{Channel: "C0777", User: "U0456", Text: "and the deploy?", TS: "1700000000.000500"})
	if fromSlack.Channel != "commander" || fromSlack.Re != 0 || len(fromSlack.Mentions) != 0 {
		t.Fatalf("the Slack post became %+v", fromSlack)
	}
	w.conversed(fromSlack)

	briefs := w.briefs()
	if len(briefs) != 1 {
		t.Fatalf("briefs = %d, want one Cody session for the channel's top level", len(briefs))
	}
	assertCody(t, briefs[0], "what's running?")
	if !strings.Contains(briefs[0], "the top level of commander") || !strings.Contains(briefs[0], "posts your output at the top level of commander") {
		t.Fatalf("the brief does not place the reply at the top level:\n%s", briefs[0])
	}
	sess, err := w.store.DispatchSession(w.ctx, "aviral/commander", 0)
	if err != nil || sess.Session == "" || sess.LastMessage == 0 {
		t.Fatalf("top-level session = %+v, %v", sess, err)
	}

	w.slack(slack.Message{Channel: "C0777", User: "U0999", Text: "what's running?", TS: "1700000000.000600"})
	busOK(t, "aviral", "--as", "captain-demo", "post", "commander", "S02 is green")
	if jobs := w.dispatch(); len(jobs) != 0 {
		t.Fatalf("an unmapped Slack person or an agent woke Cody: %+v", jobs)
	}
}

func TestInTheCommanderChannelCodyJoinsAThreadOnlyOnceTaggedThere(t *testing.T) {
	w := newCodyWorld(t)
	root := w.slack(slack.Message{Channel: "C0777", User: "U0456", Text: "deploy plan for tonight", TS: "1700000000.000700"})
	w.conversed(root)

	quiet := w.slack(slack.Message{Channel: "C0777", User: "U0456", Text: "who owns the rollback?", TS: "1700000000.000701", ThreadTS: "1700000000.000700"})
	if quiet.Re != root.ID {
		t.Fatalf("the Slack thread reply landed outside the bus thread: %+v", quiet)
	}
	if jobs := w.dispatch(); len(jobs) != 0 {
		t.Fatalf("an untagged reply in a thread Cody was never tagged in woke %+v", jobs)
	}

	tag := w.slack(slack.Message{Channel: "C0777", User: "U0456", Text: "<@UCODY> anything blocking?", TS: "1700000000.000702", ThreadTS: "1700000000.000700"})
	jobs := w.dispatch()
	if len(jobs) != 1 || jobs[0].Message != tag.ID || jobs[0].Thread != root.ID || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v, want Cody to answer the tag in its thread", jobs)
	}
	reply := w.replyIn(root.ID)
	if reply.Re != root.ID || reply.ReplyTo != tag.ID {
		t.Fatalf("reply = %+v", reply)
	}
	posts := w.outbound()
	if last := posts[len(posts)-1]; last.Text != reply.Text || last.Channel != "C0777" || last.ThreadTS != "1700000000.000700" {
		t.Fatalf("Slack got %+v, want Cody's reply in the thread", last)
	}

	again := busOK(t, "aviral", "reply", strconv.FormatInt(root.ID, 10), "and after midnight?").Data.Message
	jobs = w.dispatch()
	if len(jobs) != 1 || jobs[0].Message != again.ID || jobs[0].Thread != root.ID || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v, want Cody to keep answering in the thread he joined", jobs)
	}
	said := w.commanderSays(again.ID)
	if len(said) != 1 || said[0].Re != root.ID {
		t.Fatalf("Cody said %+v, want one reply in the thread only", said)
	}
}

func TestCodyAnswersInTheChatUntilAReplyTagsHim(t *testing.T) {
	newCodyWorld(t)
	busOK(t, "aviral", "actors", "register", "--as", "commander")
	busOK(t, "aviral", "actors", "register", "--as", "captain-demo")
	id := func(m bus.Message) string { return strconv.FormatInt(m.ID, 10) }
	cody := func(verb string, to bus.Message) bus.Message {
		t.Helper()
		return busOK(t, "aviral", "--as", "commander", verb, id(to), "Nothing is running.").Data.Message
	}
	for _, chat := range []string{"commander", bus.CommanderChat("dotfiles")} {
		ask := busOK(t, "aviral", "post", chat, "what's running?", "--as", "").Data.Message
		for _, verb := range []string{"reply", "post"} {
			if said := cody(verb, ask); said.Channel != chat || said.Re != 0 || said.ReplyTo != 0 {
				t.Fatalf("%s in %s landed at %+v, want the chat itself", verb, chat, said)
			}
		}
		if crew := busOK(t, "aviral", "--as", "captain-demo", "reply", id(ask), "S02 is green").Data.Message; crew.Re != ask.ID {
			t.Fatalf("a captain's reply left its thread: %+v", crew)
		}
		under := busOK(t, "aviral", "reply", id(ask), "and the deploy?", "--as", "").Data.Message
		if said := cody("reply", under); said.Re != 0 || said.ReplyTo != under.ID {
			t.Fatalf("the answer to an untagged reply is %+v, want it in the chat, quoting #%d", said, under.ID)
		}
		tag := busOK(t, "aviral", "reply", id(ask), "@commander in here please", "--as", "").Data.Message
		if said := cody("reply", tag); said.Re != ask.ID || said.ReplyTo != tag.ID {
			t.Fatalf("the answer to a tag is %+v, want it in thread #%d", said, ask.ID)
		}
	}
	elsewhere := busOK(t, "aviral", "post", "m/dotfiles/demo", "@commander why?", "--as", "").Data.Message
	if said := cody("reply", elsewhere); said.Re != elsewhere.ID {
		t.Fatalf("the answer in a mission's channel is %+v, want its thread", said)
	}
}

func TestAnUntaggedReplyUnderCodysPostIsAnsweredInTheChat(t *testing.T) {
	w := newCodyWorld(t)
	w.dispatch()
	busOK(t, "aviral", "actors", "register", "--as", "commander")
	post := busOK(t, "aviral", "--as", "commander", "post", "commander", "S02 is done").Data.Message
	under := busOK(t, "aviral", "reply", strconv.FormatInt(post.ID, 10), "what is next?", "--as", "").Data.Message
	if jobs := w.dispatch(); len(jobs) != 1 || jobs[0].Message != under.ID || jobs[0].State != "done" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if said := w.commanderSays(under.ID); len(said) != 1 || said[0].Re != 0 || said[0].ReplyTo != under.ID {
		t.Fatalf("Cody said %+v, want one top-level answer that quotes #%d", said, under.ID)
	}
	if brief := w.briefs()[0]; !strings.Contains(brief, "S02 is done") || !strings.Contains(brief, "posts your output at the top level of commander") {
		t.Fatalf("the brief lacks the thread or misplaces the answer:\n%s", brief)
	}
}
