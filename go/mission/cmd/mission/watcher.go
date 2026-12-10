package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type watchPost struct {
	Step, Event, Attempt, Key, Text string
	Commander                       bool
}

type incident struct {
	Action        string
	Posts         []watchPost
	Run           mission.Attempt
	Cause         string
	Since         time.Time
	For           time.Duration
	Final         bool
	PostStuck     bool
	PostExhausted bool
}

func stuckRuns(r mission.Record, beats map[string]time.Time, now time.Time, posted map[string]bool) []incident {
	if r.State.Status != mission.StatusRunning {
		return nil
	}
	var out []incident
	for _, a := range r.State.Attempts {
		beat, ok := beats[a.ID]
		if !ok || a.Status != "running" || a.Sortie != r.State.Sortie {
			continue
		}
		in := incident{Run: a, Final: r.State.Steps[a.Step].Attempts >= r.Mission.AttemptBudget(a.Step)}
		if progress := lastProgress(a); now.Sub(beat) >= liveWindow {
			in.Cause, in.Since = "stale", beat
		} else if now.Sub(progress) >= 3*r.Mission.UpdateEvery() {
			in.Cause, in.Since = "quiet", progress
		} else {
			continue
		}
		in.For = now.Sub(in.Since)
		in.PostStuck = !posted[stuckKey(a.ID, in.Since)]
		in.PostExhausted = in.Final && !posted[exhaustedKey(a.ID)]
		out = append(out, in)
	}
	return out
}

func lastProgress(a mission.Attempt) time.Time {
	var last time.Time
	for _, at := range append([]string{a.Started, a.Updated}, eventTimes(a)...) {
		if t, e := time.Parse(time.RFC3339Nano, at); e == nil && t.After(last) {
			last = t
		}
	}
	return last
}

func eventTimes(a mission.Attempt) []string {
	out := make([]string, len(a.Events))
	for i, ev := range a.Events {
		out[i] = ev.At
	}
	return out
}

func stuckKey(id string, since time.Time) string {
	return "stuck/" + id + "/" + since.UTC().Format(time.RFC3339Nano)
}

func exhaustedKey(id string) string { return "exhausted/" + id }

func missionChannel(r mission.Record) string { return "m/" + r.Mission.Repo + "/" + r.Mission.Slug }

func (in incident) what() string {
	if in.Cause == "stale" {
		return "without a heartbeat"
	}
	return "without progress"
}

func (in incident) cause() string {
	if in.Cause == "stale" {
		return "stale: no heartbeat for " + span(in.For)
	}
	return "quiet: no progress for " + span(in.For)
}

func span(d time.Duration) string {
	s := d.String()
	if d >= time.Second {
		s = d.Round(time.Second).String()
	}
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

func (s *App) watch(h string, n int, now time.Time) error {
	r, e := s.load(h)
	if e != nil || relieved(r, n) {
		return e
	}
	beats := map[string]time.Time{}
	for _, a := range r.State.Attempts {
		if a.Status != "running" || a.Machine != s.Catalog.Machine() {
			continue
		}
		at, ok, e := s.Beats.LastBeat(a.ID)
		if e != nil {
			return e
		}
		if ok {
			beats[a.ID] = at
		}
	}
	if len(stuckRuns(r, beats, now, nil)) == 0 {
		return nil
	}
	b, e := s.Bus()
	if e != nil {
		return e
	}
	author, e := busActor(captainName(r))
	if e != nil {
		return e
	}
	ctx := context.Background()
	mine, e := b.Read(ctx, bus.ReadFilter{Channel: missionChannel(r), Author: author})
	if e != nil {
		return e
	}
	posted := map[string]bool{}
	for _, m := range mine {
		posted[m.IdempotencyKey] = true
	}
	for _, in := range stuckRuns(r, beats, now, posted) {
		if e := s.restartStuck(ctx, b, author, r, in); e != nil {
			return e
		}
	}
	return nil
}

func postOnce(ctx context.Context, b bus.Store, in bus.PostInput) (int64, error) {
	res, e := b.Post(ctx, in)
	var conflict *bus.IdempotencyConflict
	if errors.As(e, &conflict) {
		return conflict.OriginalID, nil
	}
	return res.Message.ID, e
}

func stepEvent(root int64, author, step, event, attempt, key, text string) bus.PostInput {
	return bus.PostInput{Re: root, Author: author, Text: text, IdempotencyKey: key, Reserved: true,
		Labels: map[string]string{"kind": "event", "step": step, "mission.event": event, "attempt": attempt}}
}

func (s *App) restartStuck(ctx context.Context, b bus.Store, author string, r mission.Record, in incident) error {
	a := in.Run
	title := a.Step
	if i, e := stepIndex(r.Mission, a.Step); e == nil {
		title += " " + r.Mission.Steps[i].Title
	}
	root, e := postOnce(ctx, b, bus.PostInput{Channel: missionChannel(r), Author: author, Text: fmt.Sprintf("%s %s", r.Handle, title),
		IdempotencyKey: "thread/" + r.Mission.Repo + "/" + r.Mission.Slug + "/" + a.Step, Labels: map[string]string{"kind": "thread", "step": a.Step}})
	if e != nil {
		return e
	}
	if in.PostStuck {
		text := fmt.Sprintf("%s attempt %s (%s) is stuck: %s.", a.Step, a.ID, a.Agent, in.cause())
		if _, e = postOnce(ctx, b, stepEvent(root, author, a.Step, "stuck", a.ID, stuckKey(a.ID, in.Since), text)); e != nil {
			return e
		}
	}
	if !in.Final {
		note := "restarted after " + span(in.For) + " " + in.what()
		c, e := s.retryStep(r.Handle, a.Step, captainName(r), note, true)
		if e != nil {
			return e
		}
		_, e = postOnce(ctx, b, stepEvent(root, author, a.Step, "retried", c.Attempt.ID, "retried/"+c.Attempt.ID, fmt.Sprintf("%s restarted as attempt %s: %s.", a.Step, c.Attempt.ID, note)))
		return e
	}
	tried := triedRuns(r, a)
	if in.PostExhausted {
		text := fmt.Sprintf("@commander %s is stuck on its last attempt %s: %s after %s. The step fails and the sortie ends.", a.Step, a.ID, in.cause(), tried)
		post := stepEvent(root, author, a.Step, "stuck-exhausted", a.ID, exhaustedKey(a.ID), text)
		actors, e := b.Actors(ctx)
		if e != nil {
			return e
		}
		if post.Mentions, e = bus.ResolveMentions(author, text, actors); e != nil {
			return e
		}
		if _, e = postOnce(ctx, b, post); e != nil {
			return e
		}
	}
	brief := parseBriefing(stuckBriefing(r, in, tried))
	_, e = s.fail(r.Handle, a.Step, a.ID, in.cause(), &brief, true)
	return e
}

func triedRuns(r mission.Record, a mission.Attempt) string {
	var runs []string
	for _, x := range r.State.Attempts {
		if x.Step == a.Step && x.Sortie == a.Sortie {
			runs = append(runs, fmt.Sprintf("%s (%s)", x.ID, x.Agent))
		}
	}
	return fmt.Sprintf("%d of %d attempts: %s", len(runs), r.Mission.AttemptBudget(a.Step), strings.Join(runs, ", "))
}

func stuckBriefing(r mission.Record, in incident, tried string) string {
	a := in.Run
	return fmt.Sprintf(`# %s stuck on its last attempt

## Outcome
Failed by %s's watcher.

## Summary
Attempt %s of %s in sortie %d was %s.

## Changes
The watcher made no changes to the repository.

## Evidence
Last seen at %s; checked %s later.

## Cause
%s

## What was tried
%s

## Next time
Find why the trooper went %s before %s runs again.
`, a.Step, captainName(r), a.ID, a.Step, a.Sortie, in.cause(), in.Since.UTC().Format(time.RFC3339Nano), span(in.For), in.cause(), tried, in.Cause, a.Step)
}

func endLocal(a mission.Attempt) {
	if a.ProcessExited || processLiveness(a) != processLive {
		return
	}
	signal := func(sig syscall.Signal) {
		if syscall.Kill(-a.PID, sig) != nil {
			_ = syscall.Kill(a.PID, sig)
		}
	}
	wait := func(d time.Duration) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if processLiveness(a) != processLive {
				return true
			}
		}
		return false
	}
	signal(syscall.SIGTERM)
	if !wait(2 * time.Second) {
		signal(syscall.SIGKILL)
		wait(time.Second)
	}
}

func (s *App) watchLog(h string, n int, e error) {
	r, le := s.load(h)
	if le != nil {
		return
	}
	p, le := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("sortie-%d", n), "watch.log")))
	if le != nil || os.MkdirAll(filepath.Dir(p), 0o700) != nil {
		return
	}
	if f, le := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); le == nil {
		fmt.Fprintf(f, "%s %v\n", mission.Now(), e)
		f.Close()
	}
}

func (s *App) act(h string, r mission.Record, in incident, now time.Time) error { return nil }
