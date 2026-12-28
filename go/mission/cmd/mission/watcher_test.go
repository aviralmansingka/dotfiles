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
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/bus/bustest"
)

const (
	watchUser      = "tester"
	watchAuthor    = watchUser + "/" + crewCaptain
	watchCommander = watchUser + "/commander"
	watchChannel   = "m/dotfiles/" + crewSlug
	watchThreadKey = "thread/dotfiles/" + crewSlug + "/S01"
	watchOpen      = "mission open dotfiles/" + crewSlug + " S01"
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

type flakyBus struct {
	*bustest.Fake
	bus.Reporter
	fail    func(bus.PostInput) error
	reports []bus.ReportInput
}

func (f *flakyBus) QueueReport(_ context.Context, in bus.ReportInput) (bool, error) {
	if slices.ContainsFunc(f.reports, func(r bus.ReportInput) bool { return r.Message == in.Message }) {
		return false, nil
	}
	f.reports = append(f.reports, in)
	return true, nil
}

func (f *flakyBus) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	if f.fail != nil {
		if e := f.fail(in); e != nil {
			return bus.PostResult{}, e
		}
	}
	return f.Fake.Post(ctx, in)
}

var errBusDown = errors.New("bus down")

func watchFixture(t *testing.T, labels mission.Labels) (*crew, *app, string, *flakyBus, *clockBeats) {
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
	_, e := s.definer().EditMission(h, m, r.State.Revision, false)
	must(t, e)
	fake, beats := &flakyBus{Fake: bustest.NewFake()}, &clockBeats{at: map[string]time.Time{}}
	_, e = fake.Post(context.Background(), bus.PostInput{Channel: "general", Author: watchCommander, Text: "on watch"})
	must(t, e)
	s.Bus = func() (bus.Store, error) { return fake, nil }
	s.Beats = beats
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	return c, s, h, fake, beats
}

func stuckClaim(t *testing.T, s *app, h string) (mission.Attempt, time.Time, chan struct{}) {
	t.Helper()
	a := stepClaim(t, s, h, "S01")
	cmd := exec.Command(os.Getenv("FAKE_TEST_SLEEP"), "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-done
	})
	at := time.Now().UTC()
	stamp := at.Format(time.RFC3339Nano)
	_, e := s.ledger().Update(h, func(r *mission.Record) error {
		run, e := mission.FindAttempt(&r.State, a.ID)
		if e != nil {
			return e
		}
		run.PID, run.Started, run.Updated = cmd.Process.Pid, stamp, stamp
		for i := range run.Events {
			run.Events[i].At = stamp
		}
		return nil
	})
	must(t, e)
	return latestRun(t, s, h), at, done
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
	key, attempt, text string
	re                 int64
}

func threadPost() wantPost { return wantPost{key: watchThreadKey} }

func wantStuck(root int64, a mission.Attempt, since time.Time, cause string) wantPost {
	return wantPost{key: "stuck/" + a.ID + "/" + since.UTC().Format(time.RFC3339Nano), attempt: a.ID, re: root, text: cause}
}

func captainPosts(ms []bus.Message) []bus.Message {
	out := []bus.Message{}
	for _, m := range ms {
		if m.Channel == watchChannel && (m.IdempotencyKey == watchThreadKey || m.Labels["mission.event"] == "stuck") {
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
		labels := map[string]string{"kind": "thread", "step": "S01"}
		if w.attempt != "" {
			labels = map[string]string{"kind": "event", "step": "S01", "mission.event": "stuck", "attempt": w.attempt}
		}
		if m.Author != watchAuthor || m.IdempotencyKey != w.key || m.Re != w.re || !maps.Equal(m.Labels, labels) || len(m.Mentions) != 0 || strings.Contains(m.Text, "@") {
			t.Fatalf("post %d = %+v\nwant author %s key %s re %d labels %v and no mention", i, m, watchAuthor, w.key, w.re, labels)
		}
		if w.attempt != "" && (!strings.Contains(m.Text, w.text) || !strings.Contains(m.Text, watchOpen)) {
			t.Fatalf("post %d names neither %q nor %q: %q", i, w.text, watchOpen, m.Text)
		}
	}
}

type lifecycle struct {
	Status, Active, Step, Sortie string
	Attempts, Sorties, Captains  int
	Runs                         []string
}

func lifecycleOf(t *testing.T, c *crew, s *app, h string) lifecycle {
	t.Helper()
	r := load(t, s, h)
	l := lifecycle{Status: string(r.State.Status), Active: r.State.Active, Step: string(r.State.Steps["S01"].Status), Attempts: r.State.Steps["S01"].Attempts, Sorties: len(r.State.Sorties), Captains: len(c.calls(t, "pi"))}
	l.Sortie = string(r.State.Sorties[len(r.State.Sorties)-1].Outcome)
	for _, a := range r.State.Attempts {
		l.Runs = append(l.Runs, a.ID+":"+string(a.Status))
	}
	return l
}

func assertUntouched(t *testing.T, before, after lifecycle, done chan struct{}) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	if ended(done) || !slices.Equal(before.Runs, after.Runs) || before.Status != after.Status || before.Active != after.Active || before.Step != after.Step || before.Attempts != after.Attempts || before.Sorties != after.Sorties || before.Sortie != after.Sortie || before.Captains != after.Captains {
		t.Fatalf("an alert changes no process or lifecycle state:\nbefore %+v\nafter  %+v\nprocess ended %v", before, after, ended(done))
	}
}

func TestWatcherAlertsStale(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, nil)
	a, at, done := stuckClaim(t, s, h)
	must(t, beats.Beat(a.ID, at))
	before := lifecycleOf(t, c, s, h)
	must(t, s.watcher().Watch(h, 1, at.Add(ledger.LiveWindow-time.Nanosecond)))
	assertPosts(t, fake.Messages(), threadPost())
	must(t, s.watcher().Watch(h, 1, at.Add(ledger.LiveWindow)))
	assertUntouched(t, before, lifecycleOf(t, c, s, h), done)
	ms := captainPosts(fake.Messages())
	assertPosts(t, ms, threadPost(), wantStuck(rootOf(t, ms), a, at, "stale: no heartbeat for 2m"))
}

func TestWatcherAlertsQuiet(t *testing.T) {
	for _, tc := range []struct {
		name   string
		labels mission.Labels
		quiet  time.Duration
		cause  string
	}{
		{"default update_every", nil, 15 * time.Minute, "quiet: no progress for 15m"},
		{"update_every 1m", mission.Labels{"update_every": "1m"}, 3 * time.Minute, "quiet: no progress for 3m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, s, h, fake, beats := watchFixture(t, tc.labels)
			a, at, done := stuckClaim(t, s, h)
			must(t, beats.Beat(a.ID, at.Add(tc.quiet-time.Minute)))
			before := lifecycleOf(t, c, s, h)
			must(t, s.watcher().Watch(h, 1, at.Add(tc.quiet-time.Nanosecond)))
			assertPosts(t, fake.Messages(), threadPost())
			must(t, s.watcher().Watch(h, 1, at.Add(tc.quiet)))
			assertUntouched(t, before, lifecycleOf(t, c, s, h), done)
			ms := captainPosts(fake.Messages())
			assertPosts(t, ms, threadPost(), wantStuck(rootOf(t, ms), a, at, tc.cause))
		})
	}
}

func TestWatcherAlertsOnLastAttempt(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, mission.Labels{"attempts": "1", "sorties": "2"})
	a, at, done := stuckClaim(t, s, h)
	must(t, beats.Beat(a.ID, at))
	before := lifecycleOf(t, c, s, h)
	for _, d := range []time.Duration{4 * time.Minute, 5 * time.Minute, time.Hour} {
		must(t, s.watcher().Watch(h, 1, at.Add(d)))
	}
	assertUntouched(t, before, lifecycleOf(t, c, s, h), done)
	ms := captainPosts(fake.Messages())
	assertPosts(t, ms, threadPost(), wantStuck(rootOf(t, ms), a, at, "stale: no heartbeat for 4m"))
}

func TestWatcherHealthy(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, mission.Labels{"update_every": "1m"})
	a, at, done := stuckClaim(t, s, h)
	before := lifecycleOf(t, c, s, h)
	must(t, beats.Beat(a.ID, at.Add(2*time.Minute)))
	must(t, s.watcher().Watch(h, 1, at.Add(3*time.Minute-time.Nanosecond)))

	_, e := s.reports().Progress(h, a.ID, a.Agent, mission.Progress{ID: "ordinary", Status: "working", Summary: "still working"}, nil)
	must(t, e)
	_, e = s.ledger().Update(h, func(r *mission.Record) error {
		run, e := mission.FindAttempt(&r.State, a.ID)
		if e == nil {
			run.Progress[0].At = at.Add(2 * time.Minute).UTC().Format(time.RFC3339Nano)
			run.Updated = run.Started
		}
		return e
	})
	must(t, e)
	must(t, beats.Beat(a.ID, at.Add(4*time.Minute)))
	must(t, s.watcher().Watch(h, 1, at.Add(4*time.Minute)))

	must(t, s.watcher().Watch(h, 2, at.Add(time.Hour)))
	general(t, s, "stop", h, "--note", "hold")
	must(t, s.watcher().Watch(h, 1, at.Add(time.Hour)))
	assertPosts(t, fake.Messages(), threadPost())
	after := lifecycleOf(t, c, s, h)
	after.Status, after.Runs = before.Status, before.Runs
	assertUntouched(t, before, after, done)
}

func TestWatcherDedupe(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, mission.Labels{"attempts": "3"})
	actor, e := ledger.Actor(crewCaptain)
	must(t, e)
	if actor != watchAuthor {
		t.Fatalf("the captain's bus identity is %s, want %s", actor, watchAuthor)
	}
	args, e := parseArgs([]string{"post", watchChannel, "S01 thread opened from the CLI", "--label", "kind=thread", "--label", "step=S01", "--idempotency-key", watchThreadKey})
	must(t, e)
	cli, e := cliPost(context.Background(), fake, args, actor)
	must(t, e)
	root := cli.Message.ID

	a1, at, done1 := stuckClaim(t, s, h)
	if got := load(t, s, h).State.Steps["S01"].ThreadID; got != root {
		t.Fatalf("claim must store the existing thread %d, got %d", root, got)
	}
	must(t, beats.Beat(a1.ID, at))
	now := at.Add(3 * time.Minute)
	must(t, s.watcher().Watch(h, 1, now))
	must(t, s.watcher().Watch(h, 1, now.Add(time.Minute)))
	restarted, e := openApp(t, s.Store.Root())
	must(t, e)
	restarted.Bus, restarted.Beats = s.Bus, s.Beats
	must(t, restarted.watcher().Watch(h, 1, now.Add(2*time.Minute)))
	want := []wantPost{threadPost(), wantStuck(root, a1, at, "stale: no heartbeat for 3m")}
	assertPosts(t, fake.Messages(), want...)

	_ = syscall.Kill(a1.PID, syscall.SIGKILL)
	<-done1
	must(t, beats.Beat(a1.ID, time.Now().Add(-ledger.LiveWindow)))
	_, e = generalCLI(t, s, "retry", h, "S01", "--note", "inspected by hand", "--as", "general")
	must(t, e)
	a2 := latestRun(t, s, h)
	if a2.ID == a1.ID || load(t, s, h).State.Steps["S01"].Attempts != 2 {
		t.Fatalf("the manual retry starts the second attempt: %+v", a2)
	}
	at2 := time.Now().UTC()
	must(t, beats.Beat(a2.ID, at2))
	must(t, restarted.watcher().Watch(h, 1, at2.Add(ledger.LiveWindow)))
	must(t, s.watcher().Watch(h, 1, at2.Add(ledger.LiveWindow+time.Minute)))
	assertPosts(t, fake.Messages(), append(want, wantStuck(root, a2, at2, "stale: no heartbeat for 2m"))...)
}

func TestWatcherIsolatesPostFailures(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, nil)
	a, at, done := stuckClaim(t, s, h)
	other := a
	other.ID = "attempt-parallel"
	_, e := s.ledger().Update(h, func(r *mission.Record) error {
		r.State.Attempts = append(r.State.Attempts, other)
		return nil
	})
	must(t, e)
	must(t, beats.Beat(a.ID, at))
	must(t, beats.Beat(other.ID, at))
	before := lifecycleOf(t, c, s, h)
	failKey := "stuck/" + a.ID + "/"
	fake.fail = func(in bus.PostInput) error {
		if strings.HasPrefix(in.IdempotencyKey, failKey) {
			return errBusDown
		}
		return nil
	}
	if e := s.watcher().Watch(h, 1, at.Add(ledger.LiveWindow)); !errors.Is(e, errBusDown) {
		t.Fatalf("the failed post is reported, got %v", e)
	}
	ms := captainPosts(fake.Messages())
	assertPosts(t, ms, threadPost(), wantStuck(rootOf(t, ms), other, at, "stale: no heartbeat for 2m"))
	fake.fail = nil
	must(t, s.watcher().Watch(h, 1, at.Add(ledger.LiveWindow+time.Minute)))
	must(t, s.watcher().Watch(h, 1, at.Add(ledger.LiveWindow+2*time.Minute)))
	assertPosts(t, fake.Messages(), threadPost(), wantStuck(rootOf(t, ms), other, at, "stale: no heartbeat for 2m"), wantStuck(rootOf(t, ms), a, at, "stale: no heartbeat for 3m"))
	assertUntouched(t, before, lifecycleOf(t, c, s, h), done)
}

func TestWatcherOnlyInCaptain(t *testing.T) {
	crewBus := func(t *testing.T) (*sqlitebus.Store, *app, string) {
		t.Helper()
		t.Setenv("USER", watchUser)
		path := filepath.Join(t.TempDir(), "bus.db")
		t.Setenv("MISSION_BUS", path)
		st, e := openSQLite(context.Background(), path)
		must(t, e)
		t.Cleanup(func() { st.Close() })
		_, e = st.Post(context.Background(), bus.PostInput{Channel: "general", Author: watchCommander, Text: "on watch"})
		must(t, e)
		t.Setenv("FAKE_TROOPER", `exec "$FAKE_TEST_SLEEP" 30`)
		s, h := crewMission(t)
		r := load(t, s, h)
		m := r.Mission
		m.Steps, m.Checkpoints = m.Steps[:1], nil
		m.Labels["sorties"], m.Labels["attempts"], m.Labels["update_every"] = "1", "1", "100ms"
		_, e = s.definer().EditMission(h, m, r.State.Revision, false)
		must(t, e)
		return st, s, h
	}
	read := func(t *testing.T, st *sqlitebus.Store) []bus.Message {
		t.Helper()
		ms, e := st.Read(context.Background(), bus.ReadFilter{Channel: watchChannel})
		must(t, e)
		return captainPosts(ms)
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
		time.Sleep(750 * time.Millisecond)
		r := load(t, s, h)
		if len(r.State.Attempts) != 1 || r.State.Attempts[0].Status != "running" || !alive(trooper.PID) || len(read(t, st)) != 1 {
			t.Fatalf("a trooper's wrapper watches nobody, not even itself: %+v %+v", r.State.Attempts, read(t, st))
		}
		assertPosts(t, read(t, st), threadPost())
		if r.State.Steps["S01"].ThreadID != rootOf(t, read(t, st)) {
			t.Fatal("the claim must store the thread before any watcher alert")
		}
	})

	t.Run("captain wrapper", func(t *testing.T) {
		c := stubCrew(t)
		st, s, h := crewBus(t)
		t.Setenv("FAKE_CAPTAIN", `mission run S01; exec "$FAKE_TEST_SLEEP" 30`)
		general(t, s, "start", h)
		trooper := c.waitCalls(t, "claude", 1)[0]
		waitFor(t, "the captain's alert", func() bool { return len(read(t, st)) >= 2 })
		time.Sleep(500 * time.Millisecond)
		r := load(t, s, h)
		a := r.State.Attempts[0]
		if len(r.State.Attempts) != 1 || a.Status != "running" || r.State.Active != a.ID || r.State.Status != mission.StatusRunning || r.State.Steps["S01"].Attempts != 1 || r.State.Sorties[0].Outcome != "" || !alive(trooper.PID) || len(c.calls(t, "pi")) != 1 {
			t.Fatalf("the captain alerts on its quiet last-attempt trooper and changes nothing: %+v %+v", r.State, a)
		}
		ms := read(t, st)
		if len(ms) != 2 || !strings.HasPrefix(ms[1].IdempotencyKey, "stuck/"+a.ID+"/") || !strings.Contains(ms[1].Text, "quiet: no progress for ") {
			t.Fatalf("one thread and one quiet alert on the real bus: %+v", ms)
		}
		assertPosts(t, ms, threadPost(), wantPost{key: ms[1].IdempotencyKey, attempt: a.ID, re: rootOf(t, ms), text: "quiet: no progress for "})
	})
}

func rootOf(t *testing.T, ms []bus.Message) int64 {
	t.Helper()
	if len(ms) == 0 {
		t.Fatal("no step thread was posted")
	}
	return ms[0].ID
}
