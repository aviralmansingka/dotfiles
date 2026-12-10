package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestWatcherRecentProgress(t *testing.T) {
	_, s, h, fake, beats := watchFixture(t, mission.Labels{"update_every": "1m"})
	a := stepClaim(t, s, h, "S01")
	now := time.Now()
	recent := now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	old := now.Add(-4 * time.Minute).UTC().Format(time.RFC3339Nano)
	_, err := s.progress(h, a.ID, a.Agent, mission.Progress{ID: "ordinary", Status: "working", Summary: "still working"}, nil)
	must(t, err)
	_, err = s.update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, a.ID)
		if e != nil {
			return e
		}
		a.Started, a.Updated = old, recent
		for i := range a.Events {
			a.Events[i].At = old
		}
		a.Progress[0].At = recent
		return nil
	})
	must(t, err)
	must(t, beats.Beat(a.ID, now))
	must(t, s.watch(h, 1, now))
	if r := load(t, s, h); r.State.Active != a.ID || len(r.State.Attempts) != 1 || len(fake.Messages()) != 0 {
		t.Fatalf("progress without a hook must count: %+v", r.State.Attempts)
	}
}

func TestWatcherDoesNotSignalPIDInsideOldWindow(t *testing.T) {
	_, s, h, _, beats := watchFixture(t, nil)
	a := stepClaim(t, s, h, "S01")
	pid, done := stubProcess(t)
	now := time.Now()
	attachProcess(t, s, h, a.ID, pid, now, now)
	must(t, beats.Beat(a.ID, now))
	_ = s.watch(h, 1, now.Add(liveWindow))
	if ended(done) || !alive(pid) || load(t, s, h).State.Active != a.ID {
		t.Fatal("an unverified live PID must be left alone, not treated as gone")
	}
}

func TestWatcherWaitsForConfirmedStart(t *testing.T) {
	c, s, h, fake, beats := watchFixture(t, nil)
	c.mu.Lock()
	c.rex.spawn = nil
	c.mu.Unlock()
	a := stepClaim(t, s, h, "S01")
	now := time.Now()
	must(t, beats.Beat(a.ID, now))
	must(t, s.watch(h, 1, now.Add(liveWindow)))
	next := latestRun(t, s, h)
	if next.ID == a.ID || next.PID != 0 {
		t.Fatal("expected a saved retry, before any replacement process")
	}
	for _, m := range fake.Messages() {
		if m.IdempotencyKey == "retried/"+next.ID {
			t.Fatal("a requested launch is not a confirmed start")
		}
	}
}

func TestWatcherSlowRetryLaunchDoesNotStartAnotherHarness(t *testing.T) {
	_, s, h, _, beats := watchFixture(t, nil)
	a := stepClaim(t, s, h, "S01")
	must(t, beats.Beat(a.ID, time.Now().Add(-3*liveWindow)))
	c, _, _, _, e := s.prepareRetry(h, "S01", "general", "try again", nil)
	must(t, e)
	entry := filepath.Join(t.TempDir(), "started")
	argv := []string{"/bin/sh", "-c", `echo $$ >> "$1"; exec "$2" 30`, "sh", entry, os.Getenv("FAKE_TEST_SLEEP")}
	start := func() { _, _ = s.runProcess(c, argv, false, false) }
	go start()
	waitFor(t, "the first retry process", func() bool { return latestRun(t, s, h).PID > 0 })
	pid := latestRun(t, s, h).PID
	t.Cleanup(func() { stopTestProcess(pid) })
	go start()
	time.Sleep(200 * time.Millisecond)
	run := latestRun(t, s, h)
	if run.PID != pid || strings.Count(fileText(t, entry), "\n") != 1 {
		t.Cleanup(func() { stopTestProcess(run.PID) })
		t.Fatal("late retry wrapper started a second harness")
	}
}

func stopTestProcess(pid int) { _ = syscall.Kill(pid, syscall.SIGTERM) }

func watcherFailedRecord(t *testing.T, s *App, h string) mission.Record {
	t.Helper()
	a := stepClaim(t, s, h, "S01")
	now := time.Now()
	must(t, s.Beats.Beat(a.ID, now))
	_, err := s.update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, a.ID)
		if e != nil {
			return e
		}
		a.Briefing = true
		s.endRun(r, a, "failed", "stale: no heartbeat for 2m (last seen "+now.UTC().Format(time.RFC3339Nano)+")")
		return failRun(r, a, "stale")
	})
	must(t, err)
	return load(t, s, h)
}

func TestWatcherUnresolvedMentionDoesNotBlockOtherPosts(t *testing.T) {
	_, s, h, fake, _ := watchFixture(t, mission.Labels{"attempts": "1"})
	r := watcherFailedRecord(t, s, h)
	later := r.State.Attempts[0]
	later.ID = "attempt-later"
	r.State.Attempts = append(r.State.Attempts, later)
	if e := s.deliver(r); !errors.Is(e, bus.ErrUnknownMention) {
		t.Fatalf("expected unresolved mention: %v", e)
	}
	if ms := fake.Messages(); len(ms) != 3 || ms[2].Labels["attempt"] != later.ID {
		t.Fatalf("other stuck replies must get through: %+v", ms)
	}
}

func TestWatcherShutdownDelivery(t *testing.T) {
	for _, recovery := range []bool{true, false} {
		name := "reopen after deadline"
		if recovery {
			name = "recover before deadline"
		}
		t.Run(name, func(t *testing.T) {
			_, s, h, fake, beats := watchFixture(t, mission.Labels{"attempts": "1"})
			r := watcherFailedRecord(t, s, h)
			a := r.State.Attempts[0]
			at := time.Now()
			now := at
			commander := func() {
				_, e := fake.Post(context.Background(), bus.PostInput{Channel: "general", Author: watchCommander, Text: "on watch"})
				must(t, e)
			}
			s.flushWatch(context.Background(), h, 1, func() time.Time { return now }, func(d time.Duration) {
				now = now.Add(d)
				if recovery && !now.Before(at.Add(time.Second)) {
					commander()
				}
			})
			if recovery {
				if !now.Before(at.Add(liveWindow)) {
					t.Fatal("successful delivery must exit early")
				}
			} else {
				if !now.Equal(at.Add(liveWindow)) || len(captainPosts(fake.Messages())) != 2 {
					t.Fatalf("left at %s with %v", now.Sub(at), fake.Messages())
				}
				commander()
				reopened, e := openApp(t, s.Repo.VaultPath())
				must(t, e)
				reopened.Bus, reopened.Beats = s.Bus, beats
				must(t, reopened.watch(h, 2, now))
			}
			ms := captainPosts(fake.Messages())
			assertPosts(t, ms, threadPost(), eventPost(ms[0].ID, "stuck", a.ID, "stuck/"+a.ID+"/"+a.HeartbeatAt), eventPost(ms[0].ID, "stuck-exhausted", a.ID, "exhausted/"+a.ID, watchCommander))
		})
	}
}
