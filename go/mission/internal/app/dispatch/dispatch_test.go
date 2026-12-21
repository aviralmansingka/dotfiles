package dispatch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/osproc"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/grant"
)

const fakeDispatchHarness = `#!/bin/sh
run="$FAKE_LOG/run.$(date +%s%N)"
printf '%s\037' "$@" > "$run.argv"
pwd -P > "$run.cwd"
basename "$0" > "$run.bin"
env > "$run.env"
for a; do case "$a" in @*) cp "${a#@}" "$run.brief";; esac; done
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
	t      *testing.T
	store  *sqlitebus.Store
	logs   string
	cfg    Config
	crew   Crew
	github grant.Issuer
	linear grant.Issuer
	ran    func(context.Context, Ran)
}

type fakeHarness string

func (h fakeHarness) Fresh(cwd, briefText, briefFile, model string) ([]string, string) {
	raw := make([]byte, 8)
	rand.Read(raw)
	session := filepath.Join(os.Getenv("HOME"), hex.EncodeToString(raw)+".jsonl")
	return h.argv(model, "-p", "--session", session, "@"+briefFile), session
}

func (h fakeHarness) Resume(session, message, model string) []string {
	return h.argv(model, "-p", "--session", session, message)
}

func (h fakeHarness) Discover(cwd string, since time.Time) string { return "" }

func (h fakeHarness) argv(model string, args ...string) []string {
	argv := []string{string(h)}
	if model != "" {
		argv = append(argv, "--model", model)
	}
	return append(argv, args...)
}

func fakeHarnesses(name string) (Harness, error) {
	switch name {
	case "pi", "claude", "codex":
		return fakeHarness(name), nil
	}
	return nil, errors.New("unknown harness " + name)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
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
	store, err := sqlitebus.Open(context.Background(), filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	must(t, err)
	t.Cleanup(func() { store.Close() })
	for _, a := range agents {
		must(t, store.RegisterActor(context.Background(), "aviral/"+a, ""))
	}
	_, err = store.DispatchFloor(context.Background())
	must(t, err)
	cfg := defaultConfig()
	cfg.Backoff, cfg.Tries = 20*time.Millisecond, 3
	return &dispatchFixture{t: t, store: store, logs: logs, cfg: cfg}
}

func (f *dispatchFixture) say(target, text string) bus.Message {
	f.t.Helper()
	return f.post("aviral", target, text, false)
}

func (f *dispatchFixture) post(author, target, text string, reply bool) bus.Message {
	f.t.Helper()
	ctx := context.Background()
	in := bus.PostInput{Author: author, Channel: target, Text: text}
	if id, err := strconv.ParseInt(target, 10, 64); err == nil {
		thread, err := f.store.Read(ctx, bus.ReadFilter{Thread: id, Limit: 1})
		must(f.t, err)
		in.Re, in.Channel = thread[0].ID, thread[0].Channel
		if reply {
			in.ReplyTo = id
		}
	}
	actors, err := f.store.Actors(ctx)
	must(f.t, err)
	in.Mentions, err = bus.ResolveMentions(in.Channel, author, text, actors)
	must(f.t, err)
	p, err := f.store.Post(ctx, in)
	must(f.t, err)
	return p.Message
}

func (f *dispatchFixture) once() []bus.DispatchJob {
	f.t.Helper()
	d := New(f.store, f.cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	if f.crew != nil {
		d.Crew = f.crew
	}
	d.GitHub, d.Linear, d.Ran = f.github, f.linear, f.ran
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	must(f.t, d.Run(ctx, true))
	jobs, err := d.Jobs(context.Background())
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
	cwd, bin   string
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
		cwd, _ := os.ReadFile(strings.TrimSuffix(m, ".argv") + ".cwd")
		r.cwd = strings.TrimSpace(string(cwd))
		bin, _ := os.ReadFile(strings.TrimSuffix(m, ".argv") + ".bin")
		r.bin = strings.TrimSpace(string(bin))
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
	if len(jobs) != 1 || jobs[0].State != "failed" || jobs[0].Tries != 3 || jobs[0].Note != "pi: model key missing" {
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
	must(t, f.store.SetPresence(context.Background(), "aviral/captain-demo", 30*time.Second))
	actors, err := f.store.Actors(context.Background())
	must(t, err)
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
	must(t, f.store.SetPresence(context.Background(), "aviral/captain-demo", 0))
	if jobs := f.once(); len(jobs) != 1 || jobs[0].State != "done" {
		t.Fatalf("after the lease dropped, jobs = %+v", jobs)
	}
}

func TestDispatchResumesTheThreadSession(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo", "trooper-demo-1")
	root := f.say("general", "@captain-demo first question")
	f.once()
	f.post("aviral/trooper-demo-1", strconv.FormatInt(root.ID, 10), "unrelated aside", true)
	must(t, f.store.Unfollow(context.Background(), "aviral/trooper-demo-1", bus.FollowTarget{Thread: root.ID}))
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
	d := New(f.store, f.cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	go func() { done <- d.Run(context.Background(), true) }()
	deadline := time.Now().Add(5 * time.Second)
	var typers []bus.Typer
	for time.Now().Before(deadline) {
		var err error
		typers, err = f.store.Typers(context.Background())
		must(t, err)
		if f.changeSeq(root.ID, "react") != 0 && len(typers) != 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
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
	f.post("aviral/captain-demo", strconv.FormatInt(roll.ID, 10), "@trooper-demo-1 take S01", true)
	f.post("aviral/trooper-demo-1", "general", "@captain-demo done", false)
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
	c, err := LoadConfig(file, fakeHarnesses)
	must(t, err)
	for actor, want := range map[string]Actor{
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
	if _, err := LoadConfig(file, fakeHarnesses); err == nil {
		t.Fatal("an unknown harness loaded")
	}
}

func TestDispatchWakesWatchers(t *testing.T) {
	f := newDispatchFixture(t, "judge-demo-1", "scout-demo-1", "captain-demo")
	root := f.say("general", "the deploy plan")
	must(t, f.store.Follow(context.Background(), "aviral/judge-demo-1", bus.FollowTarget{Thread: root.ID}))
	must(t, f.store.Follow(context.Background(), "aviral/scout-demo-1", bus.FollowTarget{Channel: "ops"}))
	f.post("aviral/captain-demo", strconv.FormatInt(root.ID, 10), "an agent's note", true)
	f.post("aviral/captain-demo", "ops", "an agent's root", false)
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

func TestDispatchReportsEachTurnItRanForUsage(t *testing.T) {
	f := newDispatchFixture(t, "captain-demo")
	var got []Ran
	f.ran = func(_ context.Context, r Ran) { got = append(got, r) }
	root := f.say("general", "@captain-demo first")
	f.once()
	if len(got) != 1 || got[0].Actor != "aviral/captain-demo" || got[0].Thread != root.ID || got[0].Session == "" || got[0].Harness == "" || got[0].Remote || got[0].Cwd == "" {
		t.Fatalf("a local turn reports its actor, thread, harness, session and folder: %+v", got)
	}
	runner := filepath.Join(t.TempDir(), "sandbox-run")
	must(t, os.WriteFile(runner, []byte(fakeRunner), 0o755))
	t.Setenv("MISSION_DISPATCH_RUNNER", runner)
	f.say(strconv.FormatInt(root.ID, 10), "@captain-demo second")
	f.once()
	if len(got) != 2 || !got[1].Remote || got[1].State == "" || got[1].Session != got[0].Session {
		t.Fatalf("a sandboxed turn reports the state blob that holds its transcript: %+v", got)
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
	claimed, err := f.store.ClaimDispatch(ctx, 1, time.Hour, nil)
	must(t, err)
	if len(claimed) != 1 {
		t.Fatalf("claimed %v", claimed)
	}
	d := New(f.store, f.cfg, fakeHarnesses, osproc.Starter{}, io.Discard)
	d.Drain = true
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	must(t, d.Run(wctx, true))
	if wctx.Err() != nil || len(f.runs()) != 0 {
		t.Fatalf("drain waited on another dispatcher's job: %v, runs %v", wctx.Err(), f.runs())
	}
}

func (f *dispatchFixture) briefs() []string {
	f.t.Helper()
	matches, _ := filepath.Glob(filepath.Join(f.logs, "run.*.brief"))
	slices.Sort(matches)
	var out []string
	for _, m := range matches {
		data, err := os.ReadFile(m)
		must(f.t, err)
		out = append(out, string(data))
	}
	return out
}

func writeConfig(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600))
	}
	return filepath.Join(dir, "dispatch.yaml")
}

func TestDispatchLeavesElsewhereActorsQueuedForAnotherDispatcher(t *testing.T) {
	f := newDispatchFixture(t, "commander", "captain-x")
	cloud, err := LoadConfig(writeConfig(t, map[string]string{"dispatch.yaml": "actors:\n  commander: {harness: elsewhere}\n"}), fakeHarnesses)
	must(t, err)
	lab, err := LoadConfig(writeConfig(t, map[string]string{"dispatch.yaml": "claim: [commander]\n"}), fakeHarnesses)
	must(t, err)
	tag := f.say("general", "@commander what's running?")
	other := f.say("general", "@captain-x status?")
	f.cfg.Actors, f.cfg.Claim = cloud.Actors, cloud.Claim
	jobs := f.once()
	if len(jobs) != 1 || jobs[0].Actor != "aviral/captain-x" || jobs[0].State != "done" {
		t.Fatalf("the cloud dispatcher handled %+v, want only the captain's job", jobs)
	}
	if got := f.replies(tag.ID); len(got) != 0 {
		t.Fatalf("the cloud dispatcher answered the commander: %+v", got)
	}
	if n, _ := f.store.DispatchQueued(context.Background(), nil); n != 1 {
		t.Fatalf("queued = %d, want the commander's job still waiting", n)
	}
	if len(f.replies(other.ID)) != 1 {
		t.Fatal("the captain got no reply")
	}
	f.cfg.Actors, f.cfg.Claim = lab.Actors, lab.Claim
	jobs = f.once()
	if len(jobs) != 1 || jobs[0].Actor != "aviral/commander" || jobs[0].State != "done" {
		t.Fatalf("the lab dispatcher handled %+v, want the commander's job", jobs)
	}
	if got := f.replies(tag.ID); len(got) != 1 || got[0].Author != "aviral/commander" {
		t.Fatalf("replies = %+v", got)
	}
}

func TestDispatchClaimListIgnoresOtherActors(t *testing.T) {
	f := newDispatchFixture(t, "captain-x")
	f.cfg.Claim = []string{"commander"}
	f.say("general", "@captain-x status?")
	if jobs := f.once(); len(jobs) != 0 {
		t.Fatalf("jobs = %+v", jobs)
	}
	if n, _ := f.store.DispatchQueued(context.Background(), nil); n != 1 {
		t.Fatalf("queued = %d", n)
	}
}

func TestDispatchNamesTheActorsItsClaimSpellsOut(t *testing.T) {
	c := Config{Claim: []string{"commander", "captain-*", "bo/scout-x-1", "general"}, Actors: map[string]Actor{"general": {Harness: Elsewhere}}}
	if got := c.Named("ana"); !slices.Equal(got, []string{"ana/commander", "bo/scout-x-1"}) {
		t.Fatalf("Named = %v, want the plain profile and the full id, not the glob or an elsewhere actor", got)
	}
}

func TestDispatchBriefsAFreshSessionWithThePersona(t *testing.T) {
	f := newDispatchFixture(t, "commander")
	cfg, err := LoadConfig(writeConfig(t, map[string]string{
		"dispatch.yaml": "actors:\n  commander: {prompt_file: persona.md}\n",
		"persona.md":    "---\nname: mission-commander\n---\n\nYou are Cody, the commander.\n",
	}), fakeHarnesses)
	must(t, err)
	f.cfg.Actors = cfg.Actors
	f.cfg.personas = cfg.personas
	root := f.say("general", "@commander what's running?")
	f.once()
	f.say(strconv.FormatInt(root.ID, 10), "@commander and now?")
	f.once()
	briefs := f.briefs()
	if len(briefs) != 1 || !strings.HasPrefix(briefs[0], "You are Cody, the commander.\n\nYou are @commander") || strings.Contains(briefs[0], "name: mission-commander") {
		t.Fatalf("briefs = %q", briefs)
	}
	runs := f.runs()
	if len(runs) != 2 || strings.Contains(strings.Join(runs[1].argv, " "), "Cody") {
		t.Fatalf("the resumed turn repeats the persona: %+v", runs)
	}
}

func TestDispatchConfigRefusesAMissingPromptFile(t *testing.T) {
	_, err := LoadConfig(writeConfig(t, map[string]string{"dispatch.yaml": "actors:\n  commander: {prompt_file: gone.md}\n"}), fakeHarnesses)
	if err == nil || !strings.Contains(err.Error(), "prompt_file") {
		t.Fatalf("err = %v", err)
	}
}

func TestDispatchTellsCrewTheirShortNameInTheirMissionChannel(t *testing.T) {
	f := newDispatchFixture(t, "captain-bus-store")
	tag := f.say("m/dotfiles/bus-store", "@captain what's left?")
	if !slices.Equal(tag.Mentions, []string{"aviral/captain-bus-store"}) {
		t.Fatalf("@captain in the mission channel resolved %v", tag.Mentions)
	}
	f.once()
	f.say("general", "@captain-bus-store and here?")
	f.once()
	briefs := f.briefs()
	if len(briefs) != 2 || !strings.Contains(briefs[0], "In m/dotfiles/bus-store and its threads you are @captain,") {
		t.Fatalf("the mission channel brief lacks the short name:\n%s", strings.Join(briefs, "\n---\n"))
	}
	if strings.Contains(briefs[1], "you are @captain,") {
		t.Fatalf("a brief outside the mission channel names the short name:\n%s", briefs[1])
	}
}
