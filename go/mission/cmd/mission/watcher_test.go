package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

const (
	watchUser      = "tester"
	watchAuthor    = watchUser + "/" + crewCaptain
	watchCommander = watchUser + "/commander"
	watchChannel   = "m/dotfiles/" + crewSlug
	watchThreadKey = "thread/dotfiles/" + crewSlug + "/S01"
)

type clockBeats struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (b *clockBeats) Beat(run string, at time.Time) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.at[run] = at
	return nil
}

func (b *clockBeats) LastBeat(run string) (time.Time, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	at, ok := b.at[run]
	return at, ok, nil
}

func watchFixture(t *testing.T, labels mission.Labels) (*crew, *App, string, *bustest.Fake, *clockBeats) {
	t.Helper()
	c := stubCrew(t)
	c.inRex(t)
	t.Setenv("USER", watchUser)
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("FAKE_TROOPER", `exec "$FAKE_TEST_SLEEP" 30`)
	s, h := crewMission(t)
	r := load(t, s, h)
	m := r.Mission
	m.Steps, m.Checkpoints = m.Steps[:1], nil
	m.Labels["sorties"], m.Labels["attempts"] = "1", "2"
	maps.Copy(m.Labels, labels)
	m.Steps[0].Labels["harness"] = "pi"
	_, e := s.editMission(h, m, r.State.Revision, false)
	must(t, e)
	fake, beats := bustest.NewFake(), &clockBeats{at: map[string]time.Time{}}
	s.Bus = func(context.Context) (bus.Store, error) { return fake, nil }
	s.Beats = beats
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	return c, s, h, fake, beats
}

func stubProcess(t *testing.T) (int, chan struct{}) {
	t.Helper()
	cmd := exec.Command(os.Getenv("FAKE_TEST_SLEEP"), "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
		}
	})
	return cmd.Process.Pid, done
}

func attachProcess(t *testing.T, s *App, h, id string, pid int, started, progress time.Time) {
	t.Helper()
	stamp := progress.UTC().Format(time.RFC3339Nano)
	_, e := s.update(h, func(r *mission.Record) error {
		run, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		run.PID, run.Started, run.Updated = pid, stamp, stamp
		for i := range run.Events {
			run.Events[i].At = stamp
		}
		run.Events = append(run.Events, mission.Event{ID: mission.UID("event-"), Type: "process-start", At: started.UTC().Format(time.RFC3339Nano), Summary: "test stub"})
		return nil
	})
	must(t, e)
}

func stuckClaim(t *testing.T, s *App, h string) (mission.Attempt, time.Time, chan struct{}) {
	t.Helper()
	a := stepClaim(t, s, h, "S01")
	cmd := exec.Command("mission", "run", h, "S01", "--harness", "claude", "--here", "--headless")
	cmd.Env = append(os.Environ(), "MISSION_RUN="+a.ID, "MISSION_VAULT="+s.Repo.VaultPath(), "MISSION_ACTOR="+a.Agent)
	must(t, cmd.Start())
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		<-done
	})
	waitFor(t, "the owning wrapper to start its stub", func() bool { return startedProcess(latestRun(t, s, h)) })
	a = latestRun(t, s, h)
	start, _ := endEvent(a, "process-start")
	at, e := time.Parse(time.RFC3339Nano, start.At)
	must(t, e)
	return a, at, done
}

func finishWatcherRetry(t *testing.T, s *App, h string, now time.Time, stopped func() bool) error {
	t.Helper()
	waitFor(t, "the owning wrapper to stop its stub", stopped)
	if e := s.watch(h, 1, now); e != nil {
		return e
	}
	waitFor(t, "the replacement harness to start", func() bool { return startedProcess(latestRun(t, s, h)) })
	must(t, s.Beats.Beat(latestRun(t, s, h).ID, now))
	return s.watch(h, 1, now)
}

func ended(done chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

type wantPost struct {
	key      string
	re       int64
	labels   map[string]string
	mentions []string
}

func threadPost() wantPost {
	return wantPost{key: watchThreadKey, labels: map[string]string{"kind": "thread", "step": "S01"}}
}

func eventPost(root int64, event, attempt, key string, mentions ...string) wantPost {
	return wantPost{key: key, re: root, labels: map[string]string{"kind": "event", "step": "S01", "mission.event": event, "attempt": attempt}, mentions: mentions}
}

func wantStuckKey(id string, at time.Time) string {
	return "stuck/" + id + "/" + at.UTC().Format(time.RFC3339Nano)
}

func captainPosts(ms []bus.Message) []bus.Message {
	out := []bus.Message{}
	for _, m := range ms {
		if m.Channel == watchChannel {
			out = append(out, m)
		}
	}
	return out
}

func assertPosts(t *testing.T, got []bus.Message, want ...wantPost) {
	t.Helper()
	got = captainPosts(got)
	if len(got) != len(want) {
		t.Fatalf("want %d posts in %s, got %d: %+v", len(want), watchChannel, len(got), got)
	}
	for i, w := range want {
		m := got[i]
		if m.Author != watchAuthor || m.IdempotencyKey != w.key || m.Re != w.re || !maps.Equal(m.Labels, w.labels) || !slices.Equal(m.Mentions, w.mentions) {
			t.Fatalf("post %d = %+v\nwant author %s key %s re %d labels %v mentions %v", i, m, watchAuthor, w.key, w.re, w.labels, w.mentions)
		}
		if tagged := strings.Contains(m.Text, "@commander"); tagged != (len(w.mentions) > 0) {
			t.Fatalf("post %d tags @commander = %v: %q", i, tagged, m.Text)
		}
	}
}

func TestWatcherRestartsStale(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, nil)
	a, at, done := stuckClaim(t, s, h)
	must(t, beats.Beat(a.ID, at))
	must(t, s.watch(h, 1, at.Add(liveWindow-time.Nanosecond)))
	if r := load(t, s, h); len(fake.Messages()) != 0 || len(r.State.Attempts) != 1 || ended(done) {
		t.Fatalf("a heartbeat younger than 2m is healthy: %+v", fake.Messages())
	}
	must(t, s.watch(h, 1, at.Add(2*time.Minute)))
	must(t, finishWatcherRetry(t, s, h, at.Add(2*time.Minute), func() bool { return ended(done) }))
	if !ended(done) {
		t.Fatal("the stale trooper's process is still running")
	}
	r := load(t, s, h)
	if len(r.State.Attempts) != 2 || r.State.Steps["S01"].Attempts != 2 {
		t.Fatalf("one retry spends one attempt: %+v %+v", r.State.Attempts, r.State.Steps["S01"])
	}
	old, fresh := r.State.Attempts[0], r.State.Attempts[1]
	note := "restarted after 2m without a heartbeat"
	if old.ID != a.ID || old.Status != takenOver || old.TakenOverBy != fresh.ID || mission.Active(old) {
		t.Fatalf("the stale attempt is taken over by the retry: %+v", old)
	}
	if fresh.Status != "running" || fresh.RetryNote != note || !strings.Contains(fresh.Brief, "## What to do differently\n\n"+note+"\n") || r.State.Active != fresh.ID {
		t.Fatalf("the retry starts one attempt with the note: %+v", fresh)
	}
	if layers := c.rexArgs("session.new_layer"); len(layers) != 1 {
		t.Fatalf("the retry floats one trooper: %+v", layers)
	}
	ms := fake.Messages()
	assertPosts(t, ms, threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)), eventPost(ms[0].ID, "retried", fresh.ID, "retried/"+fresh.ID))
}

func TestWatcherRestartsQuiet(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels mission.Labels
		quiet  time.Duration
		note   string
	}{
		{"default update_every", nil, 15 * time.Minute, "restarted after 15m without progress"},
		{"update_every 1m", mission.Labels{"update_every": "1m"}, 3 * time.Minute, "restarted after 3m without progress"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, s, h, fake, beats := watchFixture(t, tc.labels)
			a, at, done := stuckClaim(t, s, h)
			must(t, beats.Beat(a.ID, at.Add(tc.quiet-time.Minute)))
			must(t, s.watch(h, 1, at.Add(tc.quiet-time.Nanosecond)))
			if r := load(t, s, h); len(fake.Messages()) != 0 || len(r.State.Attempts) != 1 || ended(done) {
				t.Fatalf("progress younger than 3 x update_every is healthy: %+v", fake.Messages())
			}
			must(t, s.watch(h, 1, at.Add(tc.quiet)))
			must(t, finishWatcherRetry(t, s, h, at.Add(tc.quiet), func() bool { return ended(done) }))
			if !ended(done) {
				t.Fatal("the quiet trooper's process is still running")
			}
			r := load(t, s, h)
			if len(r.State.Attempts) != 2 || r.State.Steps["S01"].Attempts != 2 {
				t.Fatalf("one retry spends one attempt: %+v", r.State.Attempts)
			}
			old, fresh := r.State.Attempts[0], r.State.Attempts[1]
			if old.Status != takenOver || old.TakenOverBy != fresh.ID || fresh.RetryNote != tc.note {
				t.Fatalf("the quiet attempt is retried with %q: %+v %+v", tc.note, old, fresh)
			}
			ms := fake.Messages()
			assertPosts(t, ms, threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)), eventPost(ms[0].ID, "retried", fresh.ID, "retried/"+fresh.ID))
		})
	}
}

var errBusDown = errors.New("bus down")

type flakyBus struct {
	*bustest.Fake
	fail func(bus.PostInput) error
}

func (f *flakyBus) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	if f.fail != nil {
		if e := f.fail(in); e != nil {
			return bus.PostResult{}, e
		}
	}
	return f.Fake.Post(ctx, in)
}

func TestWatcherEscalatesOnLastAttempt(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, mission.Labels{"attempts": "1", "sorties": "2"})
	down := &flakyBus{Fake: fake, fail: func(bus.PostInput) error { return errBusDown }}
	s.Bus = func(context.Context) (bus.Store, error) { return down, nil }
	a, at, done := stuckClaim(t, s, h)
	must(t, beats.Beat(a.ID, at))
	now := at.Add(4 * time.Minute)
	if e := s.watch(h, 1, now); !errors.Is(e, errBusDown) {
		t.Fatalf("a bus outage is reported, got %v", e)
	}
	waitFor(t, "the failed run's owning wrapper to stop", func() bool { return ended(done) })
	r := load(t, s, h)
	failed := r.State.Attempts[0]
	if len(r.State.Attempts) != 1 || failed.Status != "failed" || !failed.Briefing || len(fake.Messages()) != 0 {
		t.Fatalf("the last attempt fails with a briefing even while the bus is down: %+v", r.State.Attempts)
	}
	if so := r.State.Sorties[0]; so.Outcome != mission.StatusFailed || so.Ended == "" || r.State.Sortie != 2 || r.State.Status != mission.StatusRunning {
		t.Fatalf("the sortie ends and the next one starts: %+v", r.State)
	}
	if pis := c.waitCalls(t, "pi", 2); pis[1].Env["MISSION_SORTIE"] != "2" {
		t.Fatalf("a fresh captain is seated for sortie 2: %+v", pis[1].Env)
	}
	brief := fileText(t, stepFile(t, s, h, failed.Artifact))
	for _, part := range []string{"## Cause\nstale: no heartbeat for 4m\n", "## What was tried\n", "1 of 1 attempts", a.ID, a.Agent, "## Next time\n", "## Checks\n"} {
		if !strings.Contains(brief, part) {
			t.Fatalf("the generated briefing misses %q:\n%s", part, brief)
		}
	}

	down.fail = nil
	if e := s.watch(h, 2, now.Add(time.Minute)); !errors.Is(e, bus.ErrUnknownMention) {
		t.Fatalf("an unknown commander is reported, got %v", e)
	}
	ms := fake.Messages()
	assertPosts(t, ms, threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)))

	_, e := fake.Post(context.Background(), bus.PostInput{Channel: "general", Author: watchCommander, Text: "on watch"})
	must(t, e)
	restarted, e := openApp(t, s.Repo.VaultPath())
	must(t, e)
	restarted.Bus, restarted.Beats = s.Bus, s.Beats
	must(t, restarted.watch(h, 2, now.Add(2*time.Minute)))
	must(t, restarted.watch(h, 2, now.Add(3*time.Minute)))
	must(t, s.watch(h, 1, now.Add(time.Hour)))
	assertPosts(t, fake.Messages(), threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)), eventPost(ms[0].ID, "stuck-exhausted", a.ID, "exhausted/"+a.ID, watchCommander))
	if r := load(t, s, h); len(r.State.Attempts) != 1 || r.State.Sortie != 2 {
		t.Fatalf("delivery changes nothing in the ledger: %+v", r.State)
	}
}

func TestWatcherSparesUnownedProcess(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, nil)
	a := stepClaim(t, s, h, "S01")
	pid, done := stubProcess(t)
	at := time.Now().UTC()
	attachProcess(t, s, h, a.ID, pid, at.Add(-time.Hour), at)
	must(t, beats.Beat(a.ID, at))
	must(t, s.watch(h, 1, at.Add(liveWindow)))
	time.Sleep(200 * time.Millisecond)
	if ended(done) || !alive(pid) {
		t.Fatal("a process that started before the run was recorded must never be signaled")
	}
	r := load(t, s, h)
	if r.State.Active != a.ID || len(r.State.Attempts) != 1 || len(fake.Messages()) != 0 {
		t.Fatal("an unverified live process must not be treated as gone")
	}
	stopTestProcess(pid)
	must(t, finishWatcherRetry(t, s, h, at.Add(liveWindow), func() bool { return ended(done) }))
	r = load(t, s, h)
	if len(r.State.Attempts) != 2 || r.State.Attempts[0].Status != takenOver {
		t.Fatalf("the run is restarted once its recorded PID is gone: %+v", r.State.Attempts)
	}
	ms := fake.Messages()
	assertPosts(t, ms, threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)), eventPost(ms[0].ID, "retried", r.State.Attempts[1].ID, "retried/"+r.State.Attempts[1].ID))
}

func TestWatcherStaleSnapshot(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, nil)
	a1 := stepClaim(t, s, h, "S01")
	at := time.Now().UTC()
	must(t, beats.Beat(a1.ID, at.Add(-3*liveWindow)))
	now := at.Add(liveWindow)
	beat := map[string]time.Time{a1.ID: at.Add(-3 * liveWindow)}
	snapshot := stuckRuns(load(t, s, h), beat, now, nil)
	if len(snapshot) != 1 || snapshot[0].Action != "restart" {
		t.Fatalf("snapshot: %+v", snapshot)
	}
	_, _, _, _, e := s.prepareRetry(h, "S01", "general", "a person retried it", nil)
	must(t, e)
	a2 := latestRun(t, s, h)
	pid, done := stubProcess(t)
	attachProcess(t, s, h, a2.ID, pid, time.Now().UTC(), now)
	must(t, beats.Beat(a2.ID, now))
	for _, action := range []string{"restart", "escalate"} {
		in := snapshot[0]
		in.Action = action
		if e := s.act(h, load(t, s, h), in, now); e == nil {
			t.Fatalf("%s acted on an outdated snapshot", action)
		}
	}
	must(t, s.watch(h, 1, now))
	time.Sleep(200 * time.Millisecond)
	r := load(t, s, h)
	if ended(done) || len(r.State.Attempts) != 2 || r.State.Active != a2.ID || r.State.Attempts[1].Status != "running" || r.State.Steps["S01"].Attempts != 2 || len(fake.Messages()) != 0 {
		t.Fatalf("a healthy replacement is left alone: %+v %+v", r.State.Attempts, fake.Messages())
	}
}

func TestWatcherRedeliversRetried(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, nil)
	flaky := &flakyBus{Fake: fake, fail: func(in bus.PostInput) error {
		if strings.HasPrefix(in.IdempotencyKey, "retried/") {
			return errBusDown
		}
		return nil
	}}
	s.Bus = func(context.Context) (bus.Store, error) { return flaky, nil }
	a, at, done := stuckClaim(t, s, h)
	must(t, beats.Beat(a.ID, at))
	now := at.Add(liveWindow)
	must(t, s.watch(h, 1, now))
	if e := finishWatcherRetry(t, s, h, now, func() bool { return ended(done) }); !errors.Is(e, errBusDown) {
		t.Fatalf("the failed post is reported, got %v", e)
	}
	r := load(t, s, h)
	if !ended(done) || len(r.State.Attempts) != 2 {
		t.Fatalf("the restart happened: %+v", r.State.Attempts)
	}
	a2 := r.State.Attempts[1]
	must(t, beats.Beat(a2.ID, now))
	ms := fake.Messages()
	assertPosts(t, ms, threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)))
	restarted, e := openApp(t, s.Repo.VaultPath())
	must(t, e)
	restarted.Bus, restarted.Beats = func(context.Context) (bus.Store, error) { return fake, nil }, s.Beats
	must(t, restarted.watch(h, 1, now.Add(time.Second)))
	must(t, restarted.watch(h, 1, now.Add(2*time.Second)))
	assertPosts(t, fake.Messages(), threadPost(), eventPost(ms[0].ID, "stuck", a.ID, wantStuckKey(a.ID, at)), eventPost(ms[0].ID, "retried", a2.ID, "retried/"+a2.ID))
	if r := load(t, s, h); len(r.State.Attempts) != 2 || r.State.Steps["S01"].Attempts != 2 {
		t.Fatalf("redelivery restarts nothing: %+v", r.State.Attempts)
	}
}

func TestWatcherRetryValidation(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, nil)
	a, at, done := stuckClaim(t, s, h)
	must(t, beats.Beat(a.ID, at))
	spec := stepFile(t, s, h, "mission.md")
	original := fileText(t, spec)
	must(t, os.WriteFile(spec, []byte(original+"\nEdited during the run.\n"), 0o600))
	e := s.watch(h, 1, at.Add(liveWindow))
	if e == nil || !strings.Contains(e.Error(), "brief changed") {
		t.Fatalf("the refused retry is reported, got %v", e)
	}
	time.Sleep(200 * time.Millisecond)
	r := load(t, s, h)
	if ended(done) || len(r.State.Attempts) != 1 || r.State.Active != a.ID || r.State.Attempts[0].Status != "running" || len(fake.Messages()) != 0 {
		t.Fatalf("a refused retry ends nothing: %+v %+v", r.State.Attempts, fake.Messages())
	}
	must(t, os.WriteFile(spec, []byte(original), 0o600))
	must(t, s.watch(h, 1, at.Add(liveWindow)))
	must(t, finishWatcherRetry(t, s, h, at.Add(liveWindow), func() bool { return ended(done) }))
	if r := load(t, s, h); !ended(done) || len(r.State.Attempts) != 2 || r.State.Steps["S01"].Attempts != 2 {
		t.Fatalf("the restart goes ahead once the brief is current: %+v", r.State.Attempts)
	}
}

func TestWatcherRelaunchesUnlaunchedReplacement(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, nil)
	a1 := stepClaim(t, s, h, "S01")
	must(t, beats.Beat(a1.ID, time.Now().Add(-3*liveWindow)))
	_, _, _, _, e := s.prepareRetry(h, "S01", "general", "try again", nil)
	must(t, e)
	a2 := latestRun(t, s, h)
	started, e := time.Parse(time.RFC3339Nano, a2.Started)
	must(t, e)
	if len(c.rexArgs("session.new_layer")) != 0 {
		t.Fatal("the interrupted retry launched nothing")
	}
	must(t, s.watch(h, 1, started.Add(liveWindow-time.Nanosecond)))
	if n := len(c.rexArgs("session.new_layer")); n != 0 {
		t.Fatalf("a replacement younger than 2m may still be launching: %d floats", n)
	}
	now := started.Add(liveWindow)
	must(t, s.watch(h, 1, now))
	must(t, beats.Beat(latestRun(t, s, h).ID, now))
	must(t, s.watch(h, 1, now))
	restarted, e := openApp(t, s.Repo.VaultPath())
	must(t, e)
	restarted.Bus, restarted.Beats = s.Bus, s.Beats
	must(t, restarted.watch(h, 1, now.Add(time.Minute)))
	layers := c.rexArgs("session.new_layer")
	if len(layers) != 1 {
		t.Fatalf("the unlaunched replacement is launched once: %d floats", len(layers))
	}
	argv := layers[0]["layout"].(map[string]any)["block"].(map[string]any)["options"].(map[string]any)["command"].([]any)
	command := text(argv[len(argv)-1])
	if !strings.Contains(command, "MISSION_RUN="+a2.ID) {
		t.Fatalf("the float runs the saved attempt: %s", command)
	}
	waitFor(t, "the replacement to start", func() bool { return latestRun(t, s, h).PID != 0 })
	r := load(t, s, h)
	if len(r.State.Attempts) != 2 || r.State.Steps["S01"].Attempts != 2 || r.State.Active != a2.ID || len(fake.Messages()) != 0 {
		t.Fatalf("relaunching spends no attempt and posts nothing: %+v %+v", r.State.Attempts, r.State.Steps["S01"])
	}
}

func TestWatcherHealthy(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, nil)
	a, at, done := stuckClaim(t, s, h)
	now := at.Add(15*time.Minute - time.Nanosecond)
	must(t, beats.Beat(a.ID, now.Add(-liveWindow+time.Nanosecond)))
	must(t, s.watch(h, 1, now))
	must(t, s.watch(h, 2, at.Add(time.Hour)))
	general(t, s, "stop", h, "--note", "hold")
	must(t, s.watch(h, 1, at.Add(time.Hour)))
	r := load(t, s, h)
	if len(fake.Messages()) != 0 || len(r.State.Attempts) != 1 || ended(done) || r.State.Steps["S01"].Attempts != 1 {
		t.Fatalf("a healthy, foreign-sortie or stopped run is left alone: %+v %+v", fake.Messages(), r.State.Attempts)
	}
	running := r
	running.State.Status, running.State.Attempts = mission.StatusRunning, slices.Clone(r.State.Attempts)
	running.State.Attempts[0].Status = "running"
	beat := map[string]time.Time{a.ID: at}
	if got := stuckRuns(running, beat, at.Add(liveWindow-time.Nanosecond), nil); len(got) != 0 {
		t.Fatalf("healthy run: %+v", got)
	}
	if got := stuckRuns(running, map[string]time.Time{}, at.Add(time.Hour), nil); len(got) != 0 {
		t.Fatalf("a run without a local heartbeat is not watched: %+v", got)
	}
	for _, status := range []string{mission.StatusWaiting, mission.StatusStopped, mission.StatusRetrying, mission.StatusFailed, mission.StatusSucceeded, mission.StatusCanceled} {
		other := running
		other.State.Status = status
		if got := stuckRuns(other, beat, at.Add(time.Hour), nil); len(got) != 0 {
			t.Fatalf("a %s mission is not watched: %+v", status, got)
		}
	}
}

func TestWatcherDedupe(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, mission.Labels{"attempts": "3"})
	actor, e := busActor(crewCaptain)
	must(t, e)
	if actor != watchAuthor {
		t.Fatalf("the captain's bus identity is %s, want %s", actor, watchAuthor)
	}
	args, e := platform.ParseArgs([]string{"post", watchChannel, "S01 thread opened from the CLI", "--label", "kind=thread", "--label", "step=S01", "--idempotency-key", watchThreadKey})
	must(t, e)
	cli, e := cliPost(context.Background(), fake, args, actor)
	must(t, e)
	root := cli.Message.ID

	a1, at, done1 := stuckClaim(t, s, h)
	must(t, beats.Beat(a1.ID, at))
	now := at.Add(3 * time.Minute)
	must(t, s.watch(h, 1, now))
	must(t, finishWatcherRetry(t, s, h, now, func() bool { return ended(done1) }))
	restarted, e := openApp(t, s.Repo.VaultPath())
	must(t, e)
	restarted.Bus, restarted.Beats = s.Bus, s.Beats
	must(t, restarted.watch(h, 1, now))
	if !ended(done1) {
		t.Fatal("the first stale trooper is still running")
	}
	a2 := load(t, s, h).State.Attempts[1]
	want := []wantPost{
		{key: watchThreadKey, labels: map[string]string{"kind": "thread", "step": "S01"}},
		eventPost(root, "stuck", a1.ID, wantStuckKey(a1.ID, at)),
		eventPost(root, "retried", a2.ID, "retried/"+a2.ID),
	}
	assertPosts(t, fake.Messages(), want...)

	waitFor(t, "the retried trooper's process", func() bool { return latestRun(t, s, h).PID != 0 })
	a2 = latestRun(t, s, h)
	must(t, beats.Beat(a2.ID, now))
	must(t, restarted.watch(h, 1, now.Add(liveWindow)))
	must(t, finishWatcherRetry(t, restarted, h, now.Add(liveWindow), func() bool {
		a := load(t, s, h).State.Attempts[1]
		return a.ProcessExited
	}))
	must(t, s.watch(h, 1, now.Add(liveWindow)))
	waitFor(t, "the second stale trooper to end", func() bool { return !alive(a2.PID) })
	r := load(t, s, h)
	if len(r.State.Attempts) != 3 || r.State.Steps["S01"].Attempts != 3 {
		t.Fatalf("two restarts spend two attempts: %+v", r.State.Attempts)
	}
	a3 := r.State.Attempts[2]
	want = append(want, eventPost(root, "stuck", a2.ID, wantStuckKey(a2.ID, now)), eventPost(root, "retried", a3.ID, "retried/"+a3.ID))
	assertPosts(t, fake.Messages(), want...)

	stale := r
	stale.State.Attempts = slices.Clone(r.State.Attempts)
	stale.State.Attempts[2].Status = "running"
	beat := map[string]time.Time{a3.ID: now}
	later := now.Add(liveWindow)
	posted := map[string]bool{}
	for _, m := range fake.Messages() {
		posted[m.IdempotencyKey] = true
	}
	got := stuckRuns(stale, beat, later, posted)
	if len(got) != 1 || got[0].Action != "escalate" || got[0].Run.ID != a3.ID || got[0].Cause != "stale" || !got[0].Since.Equal(now) || got[0].For != liveWindow || !got[0].Final || len(got[0].Posts) != 0 {
		t.Fatalf("a stale final run escalates and every outcome is delivered: %+v", got)
	}
	delete(posted, "retried/"+a3.ID)
	got = stuckRuns(stale, beat, later, posted)
	if len(got) != 2 || got[1].Action != "" || got[1].Run.ID != a2.ID || len(got[1].Posts) != 1 || got[1].Posts[0].Key != "retried/"+a3.ID || got[1].Posts[0].Event != "retried" || got[1].Posts[0].Attempt != a3.ID || got[1].Posts[0].Commander {
		t.Fatalf("an undelivered retried event is derived from the ledger: %+v", got)
	}
}

func TestWatcherOnlyInCaptain(t *testing.T) {
	crewBus := func(t *testing.T) (*sqlitebus.Store, *App, string) {
		t.Helper()
		t.Setenv("USER", watchUser)
		path := filepath.Join(t.TempDir(), "bus.db")
		t.Setenv("MISSION_BUS", path)
		st, e := sqlitebus.Open(context.Background(), path)
		must(t, e)
		t.Cleanup(func() { st.Close() })
		_, e = st.Post(context.Background(), bus.PostInput{Channel: "general", Author: watchCommander, Text: "on watch"})
		must(t, e)
		t.Setenv("FAKE_TROOPER", `exec "$FAKE_TEST_SLEEP" 30`)
		s, h := crewMission(t)
		r := load(t, s, h)
		m := r.Mission
		m.Steps, m.Checkpoints = m.Steps[:1], nil
		m.Labels["sorties"], m.Labels["attempts"], m.Labels["update_every"] = "1", "2", "200ms"
		_, e = s.editMission(h, m, r.State.Revision, false)
		must(t, e)
		return st, s, h
	}
	read := func(t *testing.T, st *sqlitebus.Store) []bus.Message {
		t.Helper()
		ms, e := st.Read(context.Background(), bus.ReadFilter{Channel: watchChannel})
		must(t, e)
		return ms
	}

	t.Run("trooper wrapper", func(t *testing.T) {
		c := stubCrew(t)
		st, s, h := crewBus(t)
		general(t, s, "start", h)
		captain := c.waitCalls(t, "pi", 1)[0]
		waitFor(t, "the captain to leave", func() bool { return !alive(captain.PID) })
		run := exec.Command("mission", "run", h, "S01")
		run.Env = append(os.Environ(), "MISSION_ACTOR="+crewCaptain)
		run.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		must(t, run.Start())
		t.Cleanup(func() { _ = syscall.Kill(-run.Process.Pid, syscall.SIGKILL); _ = run.Wait() })
		trooper := c.waitCalls(t, "claude", 1)[0]
		time.Sleep(1500 * time.Millisecond)
		r := load(t, s, h)
		if len(r.State.Attempts) != 1 || r.State.Attempts[0].Status != "running" || !alive(trooper.PID) || len(read(t, st)) != 0 {
			t.Fatalf("a trooper's wrapper watches nobody, not even itself: %+v %+v", r.State.Attempts, read(t, st))
		}
	})

	t.Run("captain wrapper", func(t *testing.T) {
		c := stubCrew(t)
		st, s, h := crewBus(t)
		t.Setenv("FAKE_CAPTAIN", `mission run S01; exec "$FAKE_TEST_SLEEP" 30`)
		general(t, s, "start", h)
		waitFor(t, "the watcher to fail the mission", func() bool { return load(t, s, h).State.Status == mission.StatusFailed })
		r := load(t, s, h)
		if len(r.State.Attempts) != 2 {
			t.Fatalf("one restart, then the escalation: %+v", r.State.Attempts)
		}
		a1, a2 := r.State.Attempts[0], r.State.Attempts[1]
		if a1.Status != takenOver || a1.TakenOverBy != a2.ID || a2.Status != "failed" || !a2.Briefing || !strings.HasPrefix(a2.RetryNote, "restarted after ") || !strings.HasSuffix(a2.RetryNote, " without progress") {
			t.Fatalf("the captain restarts the quiet trooper and fails the last one: %+v %+v", a1, a2)
		}
		if !strings.Contains(fileText(t, stepFile(t, s, h, a2.Artifact)), "## Cause\nquiet: no progress for ") || r.State.Sorties[0].Outcome != mission.StatusFailed {
			t.Fatalf("the final failure carries a generated briefing and ends the sortie: %+v", r.State.Sorties)
		}
		for _, call := range c.waitCalls(t, "claude", 2) {
			waitFor(t, "every stuck trooper to end", func() bool { return !alive(call.PID) })
		}
		waitFor(t, "the escalation to reach the bus", func() bool { return len(read(t, st)) >= 5 })
		ms := read(t, st)
		if len(ms) != 5 {
			t.Fatalf("five posts on the real bus: %+v", ms)
		}
		root := ms[0].ID
		assertPosts(t, ms, threadPost(),
			eventPost(root, "stuck", a1.ID, ms[1].IdempotencyKey),
			eventPost(root, "retried", a2.ID, "retried/"+a2.ID),
			eventPost(root, "stuck", a2.ID, ms[3].IdempotencyKey),
			eventPost(root, "stuck-exhausted", a2.ID, "exhausted/"+a2.ID, watchCommander))
		for i, id := range map[int]string{1: a1.ID, 3: a2.ID} {
			if !strings.HasPrefix(ms[i].IdempotencyKey, "stuck/"+id+"/") {
				t.Fatalf("stuck key %d = %s", i, ms[i].IdempotencyKey)
			}
		}
	})
}
