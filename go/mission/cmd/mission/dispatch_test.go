package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

const fakeDispatchHarness = `#!/bin/sh
run="$FAKE_LOG/run.$(date +%s%N)"
printf '%s\037' "$@" > "$run.argv"
lock="$FAKE_LOG/lock.${MISSION_DISPATCH_ACTOR##*/}.$MISSION_DISPATCH_THREAD"
mkdir "$lock" 2>/dev/null || touch "$FAKE_LOG/overlap"
echo "start $(date +%s%N)" > "$run.span"
sleep "${FAKE_DELAY:-0}"
echo "end $(date +%s%N)" >> "$run.span"
rmdir "$lock" 2>/dev/null
if [ -n "$FAKE_FAIL" ]; then echo "warming up" >&2; echo "model key missing" >&2; exit 1; fi
echo "pong from $MISSION_DISPATCH_ACTOR"
`

type dispatchFixture struct {
	t     *testing.T
	store *sqlitebus.Store
	logs  string
	cfg   dispatchConfig
}

func newDispatchFixture(t *testing.T, agents ...string) *dispatchFixture {
	t.Helper()
	bin, logs := t.TempDir(), t.TempDir()
	for _, name := range []string{"pi", "claude", "codex"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte(fakeDispatchHarness), 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FAKE_LOG", logs)
	t.Setenv("FAKE_DELAY", "0")
	t.Setenv("FAKE_FAIL", "")
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MISSION_DISPATCH_CONFIG", "MISSION_DISPATCH_HARNESS", "MISSION_DISPATCH_MODEL", "MISSION_DISPATCH_CWD"} {
		t.Setenv(k, "")
	}
	busPath := filepath.Join(t.TempDir(), "bus.db")
	t.Setenv("MISSION_BUS", busPath)
	store, err := sqlitebus.Open(context.Background(), busPath)
	must(t, err)
	t.Cleanup(func() { store.Close() })
	for _, a := range agents {
		must(t, store.RegisterActor(context.Background(), "aviral/"+a, ""))
	}
	_, err = store.DispatchFloor(context.Background())
	must(t, err)
	cfg := defaultDispatchConfig()
	cfg.Backoff, cfg.Tries = 20*time.Millisecond, 3
	return &dispatchFixture{t: t, store: store, logs: logs, cfg: cfg}
}

func (f *dispatchFixture) say(target, text string) bus.Message {
	f.t.Helper()
	return busOK(f.t, "aviral", "post", target, text, "--as", "").Data.Message
}

func (f *dispatchFixture) once() []bus.DispatchJob {
	f.t.Helper()
	d := newDispatcher(f.store, f.cfg, io.Discard)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must(f.t, d.run(ctx, true))
	jobs, err := d.jobs(context.Background())
	must(f.t, err)
	return jobs
}

func (f *dispatchFixture) replies(root int64) []bus.Message {
	f.t.Helper()
	msgs, err := f.store.Read(context.Background(), bus.ReadFilter{Thread: root})
	must(f.t, err)
	var out []bus.Message
	for _, m := range msgs {
		if m.ID != root && bus.IsAgent(m.Author) {
			out = append(out, m)
		}
	}
	return out
}

type fakeRun struct {
	argv       []string
	start, end int64
}

func (f *dispatchFixture) runs() []fakeRun {
	f.t.Helper()
	matches, _ := filepath.Glob(filepath.Join(f.logs, "run.*.argv"))
	slices.Sort(matches)
	var out []fakeRun
	for _, m := range matches {
		argv, err := os.ReadFile(m)
		must(f.t, err)
		r := fakeRun{argv: strings.Split(strings.TrimSuffix(string(argv), "\x1f"), "\x1f")}
		span, _ := os.ReadFile(strings.TrimSuffix(m, ".argv") + ".span")
		for _, line := range strings.Split(strings.TrimSpace(string(span)), "\n") {
			k, v, _ := strings.Cut(line, " ")
			n, _ := strconv.ParseInt(v, 10, 64)
			if k == "start" {
				r.start = n
			} else {
				r.end = n
			}
		}
		out = append(out, r)
	}
	return out
}

func (r fakeRun) flag(name string) string {
	if i := slices.Index(r.argv, name); i >= 0 && i+1 < len(r.argv) {
		return r.argv[i+1]
	}
	return ""
}

func (f *dispatchFixture) noOverlap() {
	f.t.Helper()
	if _, err := os.Stat(filepath.Join(f.logs, "overlap")); err == nil {
		f.t.Fatal("two harness runs for one agent and thread overlapped")
	}
}

func (f *dispatchFixture) changeSeq(id int64, kind string) int64 {
	f.t.Helper()
	changes, err := f.store.Changes(context.Background(), 0, 10000)
	must(f.t, err)
	for _, c := range changes {
		if c.Message == id && c.Kind == kind {
			return c.Seq
		}
	}
	return 0
}

func replyTos(ms []bus.Message) []int64 {
	var out []int64
	for _, m := range ms {
		out = append(out, m.ReplyTo)
	}
	return out
}

func TestDispatchColdTagReactsThenReplies(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo")
	m := f.say("general", "@captain-demo what is the plan?")
	var code int
	out := captureStdout(t, func() { code = execute([]string{"--json", "dispatch", "--once"}) })
	if code != 0 || !strings.Contains(out, `"state": "done"`) {
		t.Fatalf("dispatch --once exit %d\n%s", code, out)
	}
	replies := f.replies(m.ID)
	if len(replies) != 1 || replies[0].Author != "aviral/captain-demo" || replies[0].Re != m.ID || replies[0].ReplyTo != m.ID ||
		replies[0].Text != "pong from aviral/captain-demo" {
		t.Fatalf("replies = %+v", replies)
	}
	got, err := f.store.Read(context.Background(), bus.ReadFilter{Thread: m.ID, Limit: 1})
	must(t, err)
	if !slices.Contains(got[0].Reactions["eyes"], "aviral/captain-demo") {
		t.Fatalf("no 👀 from the agent: %+v", got[0].Reactions)
	}
	if react, reply := f.changeSeq(m.ID, "react"), f.changeSeq(replies[0].ID, "post"); react == 0 || react > reply {
		t.Fatalf("👀 at change %d, reply at %d", react, reply)
	}
	runs := f.runs()
	if len(runs) != 1 || runs[0].argv[0] != "-p" || !strings.HasSuffix(runs[0].flag("--session"), ".jsonl") || !strings.HasPrefix(runs[0].argv[len(runs[0].argv)-1], "@") {
		t.Fatalf("pi argv = %v", runs)
	}
	unread, err := f.store.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral/captain-demo", UnreadOnly: true, Tags: true})
	must(t, err)
	if len(unread) != 0 {
		t.Fatalf("the mention stays unread: %+v", unread)
	}
	if again := f.once(); len(again) != 0 {
		t.Fatalf("a second pass started %+v", again)
	}
}

func TestDispatchRunsOneThreadInOrder(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1")
	t.Setenv("FAKE_DELAY", "0.2")
	root := f.say("general", "@trooper-demo-1 first")
	second := f.say(strconv.FormatInt(root.ID, 10), "@trooper-demo-1 second")
	third := f.say(strconv.FormatInt(root.ID, 10), "@trooper-demo-1 third")
	jobs := f.once()
	if len(jobs) != 3 {
		t.Fatalf("jobs = %+v", jobs)
	}
	f.noOverlap()
	if got, want := replyTos(f.replies(root.ID)), []int64{root.ID, second.ID, third.ID}; !slices.Equal(got, want) {
		t.Fatalf("replies answer %v, want %v", got, want)
	}
}

func TestDispatchRunsThreadsInParallel(t *testing.T) {
	f := newDispatchFixture(t, "trooper-demo-1", "trooper-demo-2")
	t.Setenv("FAKE_DELAY", "0.5")
	roots := []bus.Message{f.say("general", "@trooper-demo-1 a"), f.say("general", "@trooper-demo-1 b"), f.say("general", "@trooper-demo-2 c")}
	f.cfg.Concurrency = 3
	started := time.Now()
	jobs := f.once()
	runs := f.runs()
	if len(runs) != 3 {
		t.Fatalf("runs = %d %+v %v", len(runs), jobs, runs)
	}
	latestStart, earliestEnd := int64(0), runs[0].end
	for _, r := range runs {
		latestStart, earliestEnd = max(latestStart, r.start), min(earliestEnd, r.end)
	}
	if latestStart >= earliestEnd {
		t.Fatalf("threads ran one after another (%s total)", time.Since(started))
	}
	for _, r := range roots {
		if len(f.replies(r.ID)) != 1 {
			t.Fatalf("thread %d replies = %+v", r.ID, f.replies(r.ID))
		}
	}
}

func TestDispatchRetriesThenSaysItCouldNotStart(t *testing.T) {
	f := newDispatchFixture(t, "scout-demo")
	t.Setenv("FAKE_FAIL", "1")
	m := f.say("general", "@scout-demo look around")
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].State != "failed" || jobs[0].Tries != 3 || jobs[0].Error != "pi: model key missing" {
		t.Fatalf("jobs = %+v", jobs)
	}
	if n := len(f.runs()); n != 3 {
		t.Fatalf("harness ran %d times, want 3", n)
	}
	replies := f.replies(m.ID)
	if len(replies) != 1 || replies[0].Text != "aviral/scout-demo couldn't start: pi: model key missing" || replies[0].Labels["dispatch"] != "failed" {
		t.Fatalf("replies = %+v", replies)
	}
}

func TestDispatchLeavesALiveActorToItsSession(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo")
	busOK(t, "aviral", "--as", "captain-demo", "presence", "--ttl", "30s")
	actors := busOK(t, "aviral", "actors").Data.Actors
	if i := slices.IndexFunc(actors, func(a bus.Actor) bool { return a.ID == "aviral/captain-demo" }); i < 0 || actors[i].LiveUntil == nil {
		t.Fatalf("actors = %+v", actors)
	}
	m := f.say("general", "@captain-demo you are up")
	if jobs := f.once(); len(jobs) != 0 {
		t.Fatalf("dispatch double-started a live agent: %+v", jobs)
	}
	if len(f.runs()) != 0 || len(f.replies(m.ID)) != 0 {
		t.Fatal("dispatch answered for a live agent")
	}
	busOK(t, "aviral", "--as", "captain-demo", "presence", "--off")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("after the lease dropped, jobs = %+v", jobs)
	}
}

func TestDispatchResumesTheThreadSession(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo", "trooper-demo-1")
	root := f.say("general", "@captain-demo first question")
	f.once()
	busOK(t, "aviral", "--as", "trooper-demo-1", "reply", strconv.FormatInt(root.ID, 10), "unrelated aside")
	busOK(t, "aviral", "--as", "trooper-demo-1", "inbox", "unfollow", strconv.FormatInt(root.ID, 10))
	follow := f.say(strconv.FormatInt(root.ID, 10), "@captain-demo second question")
	other := f.say("general", "@captain-demo another thread")
	f.once()
	runs := f.runs()
	if len(runs) != 3 {
		t.Fatalf("runs = %v", runs)
	}
	first := runs[0].flag("--session")
	var resumed, fresh []fakeRun
	for _, r := range runs[1:] {
		if r.flag("--session") == first {
			resumed = append(resumed, r)
		} else {
			fresh = append(fresh, r)
		}
	}
	if first == "" || len(resumed) != 1 || len(fresh) != 1 || !strings.HasPrefix(fresh[0].argv[len(fresh[0].argv)-1], "@") {
		t.Fatalf("one resumed and one fresh session expected: %v", runs)
	}
	prompt := resumed[0].argv[len(resumed[0].argv)-1]
	if !strings.Contains(prompt, "unrelated aside") || !strings.Contains(prompt, "second question") || strings.Contains(prompt, "first question") {
		t.Fatalf("resumed prompt:\n%s", prompt)
	}
	if got := replyTos(f.replies(root.ID)); len(got) != 3 || got[2] != follow.ID || len(f.replies(other.ID)) != 1 {
		t.Fatalf("replies landed in the wrong threads: %v", got)
	}
}

func TestDispatchQueuesAMidTurnMention(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo")
	t.Setenv("FAKE_DELAY", "0.8")
	root := f.say("general", "@captain-demo long task")
	done := make(chan error, 1)
	d := newDispatcher(f.store, f.cfg, io.Discard)
	go func() { done <- d.run(context.Background(), true) }()
	deadline := time.Now().Add(5 * time.Second)
	for f.changeSeq(root.ID, "react") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	typers, err := f.store.Typers(context.Background())
	must(t, err)
	if len(typers) != 1 || typers[0].Actor != "aviral/captain-demo" || typers[0].Thread != root.ID {
		t.Fatalf("typers while the turn runs = %+v", typers)
	}
	mid := f.say(strconv.FormatInt(root.ID, 10), "@captain-demo also check the tests")
	must(t, <-done)
	f.noOverlap()
	replies := f.replies(root.ID)
	if got, want := replyTos(replies), []int64{root.ID, mid.ID}; !slices.Equal(got, want) {
		t.Fatalf("replies answer %v, want %v", got, want)
	}
	if f.changeSeq(mid.ID, "react") < f.changeSeq(replies[0].ID, "post") {
		t.Fatal("the mid-turn mention started before the running turn replied")
	}
	runs := f.runs()
	if len(runs) != 2 || runs[1].flag("--session") != runs[0].flag("--session") {
		t.Fatalf("the mid-turn mention did not resume the running session: %v", runs)
	}
}

func TestDispatchNeverAnswersAgents(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo", "trooper-demo-1")
	roll := f.say("general", "@captain-demo @trooper-demo-1 roll call")
	if jobs := f.once(); len(jobs) != 2 {
		t.Fatalf("jobs = %+v", jobs)
	}
	busOK(t, "aviral", "--as", "captain-demo", "reply", strconv.FormatInt(roll.ID, 10), "@trooper-demo-1 take S01")
	busOK(t, "aviral", "--as", "trooper-demo-1", "post", "general", "@captain-demo done")
	if jobs := f.once(); len(jobs) != 0 {
		t.Fatalf("an agent post started %+v", jobs)
	}
	if n := len(f.replies(roll.ID)); n != 3 {
		t.Fatalf("thread has %d agent replies, want 2 dispatch replies and the captain's", n)
	}
}

func TestDispatchConfigPicksHarnessPerActor(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "dispatch.yaml")
	must(t, os.WriteFile(file, []byte(`harness: pi
model: base-model
tries: 5
backoff: 1s
actors:
  trooper-*: {harness: claude}
  trooper-demo-9: {harness: codex, model: big}
  scout-*: {harness: none}
`), 0o600))
	for _, k := range []string{"MISSION_DISPATCH_HARNESS", "MISSION_DISPATCH_MODEL", "MISSION_DISPATCH_CWD", "MISSION_DISPATCH_CONFIG"} {
		t.Setenv(k, "")
	}
	c, err := loadDispatchConfig(file)
	must(t, err)
	for actor, want := range map[string]dispatchActor{
		"a/captain-x":      {Harness: "pi", Model: "base-model"},
		"a/trooper-x-1":    {Harness: "claude", Model: "base-model"},
		"a/trooper-demo-9": {Harness: "codex", Model: "big"},
		"a/scout-x":        {Harness: "none", Model: "base-model"},
	} {
		if got := c.actor(actor); got != want {
			t.Errorf("%s: %+v, want %+v", actor, got, want)
		}
	}
	if c.Tries != 5 || c.Backoff != time.Second || c.Concurrency != 4 {
		t.Fatalf("config = %+v", c)
	}
	t.Setenv("MISSION_DISPATCH_HARNESS", "codex")
	t.Setenv("MISSION_DISPATCH_MODEL", "env-model")
	if got := c.actor("a/captain-x"); got.Harness != "codex" || got.Model != "env-model" {
		t.Fatalf("env override: %+v", got)
	}
	if got := c.actor("a/scout-x"); got.Harness != "none" {
		t.Fatalf("env override revived a disabled actor: %+v", got)
	}
	must(t, os.WriteFile(file, []byte("harness: gemini\n"), 0o600))
	if _, err := loadDispatchConfig(file); err == nil {
		t.Fatal("an unknown harness loaded")
	}
}

func TestDispatchWakesWatchers(t *testing.T) {
	f := newDispatchFixture(t, "judge-demo-1", "scout-demo-1", "captain-demo")
	root := f.say("general", "the deploy plan")
	busOK(t, "aviral", "--as", "judge-demo-1", "watch", strconv.FormatInt(root.ID, 10))
	busOK(t, "aviral", "--as", "scout-demo-1", "watch", "ops")
	busOK(t, "aviral", "--as", "captain-demo", "reply", strconv.FormatInt(root.ID, 10), "an agent's note")
	busOK(t, "aviral", "--as", "captain-demo", "post", "ops", "an agent's root")
	if jobs := f.once(); len(jobs) != 0 {
		t.Fatalf("an agent's post woke a watcher: %+v", jobs)
	}
	reply := f.say(strconv.FormatInt(root.ID, 10), "is this ready?")
	opsRoot := f.say("ops", "ops is on fire")
	jobs := f.once()
	got := map[string]int64{}
	for _, j := range jobs {
		got[j.Actor] = j.Message
	}
	if len(jobs) != 3 || got["aviral/judge-demo-1"] != reply.ID || got["aviral/captain-demo"] != reply.ID || got["aviral/scout-demo-1"] != opsRoot.ID {
		t.Fatalf("jobs = %+v", jobs)
	}
	if r := f.replies(opsRoot.ID); len(r) != 1 || r[0].Author != "aviral/scout-demo-1" {
		t.Fatalf("scout replies = %+v", r)
	}
	f.say(strconv.FormatInt(opsRoot.ID, 10), "thanks")
	if jobs := f.once(); len(jobs) != 1 || jobs[0].Actor != "aviral/scout-demo-1" {
		t.Fatalf("a reply in the thread the watcher answered = %+v", jobs)
	}
	f.noOverlap()
}

const fakeRunner = `#!/bin/sh
echo "in=${MISSION_DISPATCH_STATE_IN:+$(cat "$MISSION_DISPATCH_STATE_IN")} harness=$MISSION_DISPATCH_HARNESS" >> "$FAKE_LOG/runner"
printf 'turn after [%s]' "$(cat "${MISSION_DISPATCH_STATE_IN:-/dev/null}")" > "$MISSION_DISPATCH_STATE_OUT"
exec "$@"
`

func TestDispatchRunnerCarriesHarnessStateAcrossTurns(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo")
	runner := filepath.Join(t.TempDir(), "sandbox-run")
	must(t, os.WriteFile(runner, []byte(fakeRunner), 0o755))
	t.Setenv("MISSION_DISPATCH_RUNNER", runner)
	root := f.say("general", "@captain-demo first")
	f.once()
	f.say(strconv.FormatInt(root.ID, 10), "@captain-demo second")
	f.once()
	log, err := os.ReadFile(filepath.Join(f.logs, "runner"))
	must(t, err)
	if got := strings.Split(strings.TrimSpace(string(log)), "\n"); len(got) != 2 || got[0] != "in= harness=pi" || got[1] != "in=turn after [] harness=pi" {
		t.Fatalf("runner saw %q", got)
	}
	sess, err := f.store.DispatchSession(context.Background(), "aviral/captain-demo", root.ID)
	must(t, err)
	path := f.store.BlobPath(sess.State)
	if state, _ := os.ReadFile(path); string(state) != "turn after [turn after []]" {
		t.Fatalf("stored state %q at %q", state, path)
	}
	if len(f.replies(root.ID)) != 2 || len(f.runs()) != 2 {
		t.Fatalf("replies %v, runs %v", f.replies(root.ID), f.runs())
	}
}

func TestDispatchDrainLeavesOtherDispatchersRunningJobs(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo")
	f.say("general", "@captain-demo hello")
	ctx := context.Background()
	floor, err := f.store.DispatchFloor(ctx)
	must(t, err)
	_, err = f.store.QueueDispatch(ctx, floor)
	must(t, err)
	claimed, err := f.store.ClaimDispatch(ctx, 1, time.Hour)
	must(t, err)
	if len(claimed) != 1 {
		t.Fatalf("claimed %v", claimed)
	}
	d := newDispatcher(f.store, f.cfg, io.Discard)
	d.drain = true
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	must(t, d.run(wctx, true))
	if wctx.Err() != nil || len(f.runs()) != 0 {
		t.Fatalf("drain waited on another dispatcher's job: %v, runs %v", wctx.Err(), f.runs())
	}
}
