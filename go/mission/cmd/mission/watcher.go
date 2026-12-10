package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type watchPost struct {
	Step, Event, Attempt, Key, Text string
	Commander                       bool
}

type incident struct {
	Action string
	Posts  []watchPost
	Run    mission.Attempt
	Cause  string
	Since  time.Time
	For    time.Duration
	Final  bool
}

const (
	actRestart   = "restart"
	actEscalate  = "escalate"
	actRelaunch  = "relaunch"
	relaunched   = "run-relaunched"
	stopForRetry = "run-stop-for-retry"
)

var (
	restartNote = regexp.MustCompile(`^restarted after (\S+) without (a heartbeat|progress)$`)
	stuckCause  = regexp.MustCompile(`^((?:stale: no heartbeat|quiet: no progress) for \S+) \(last seen (\S+)\)$`)
)

func stuckRuns(r mission.Record, beats map[string]time.Time, now time.Time, posted map[string]bool) []incident {
	var out []incident
	for _, a := range r.State.Attempts {
		beat, local := beats[a.ID]
		if !local || r.State.Status != mission.StatusRunning || a.Status != "running" || a.Sortie != r.State.Sortie || r.State.Active != a.ID {
			continue
		}
		in := incident{Run: a, Final: r.State.Steps[a.Step].Attempts >= r.Mission.AttemptBudget(a.Step)}
		switch progress := lastProgress(a, time.Time{}); {
		case pendingRetry(a):
			m := stuckCause.FindStringSubmatch(endSummary(a, stopForRetry))
			if m == nil {
				continue
			}
			in.Action, in.Cause = actRestart, strings.SplitN(m[1], ":", 2)[0]
			in.Since, _ = time.Parse(time.RFC3339Nano, m[2])
		case beat.IsZero():
			if a.RetryNote == "" || startedProcess(a) || now.Sub(lastLaunch(a)) < liveWindow {
				continue
			}
			in.Action, in.Since = actRelaunch, lastLaunch(a)
		case now.Sub(beat) >= liveWindow:
			in.Cause, in.Since = "stale", beat
		case now.Sub(progress) >= 3*r.Mission.UpdateEvery():
			in.Cause, in.Since = "quiet", progress
		default:
			continue
		}
		if in.Action == "" {
			in.Action = actRestart
			if in.Final {
				in.Action = actEscalate
			}
		}
		in.For = now.Sub(in.Since)
		out = append(out, in)
	}
	for _, a := range r.State.Attempts {
		var posts []watchPost
		for _, p := range outcomePosts(r, a) {
			if !posted[p.Key] {
				posts = append(posts, p)
			}
		}
		if len(posts) > 0 {
			out = append(out, incident{Run: a, Posts: posts})
		}
	}
	return out
}

func outcomePosts(r mission.Record, a mission.Attempt) []watchPost {
	switch a.Status {
	case takenOver:
		next, e := mission.FindAttempt(&r.State, a.TakenOverBy)
		if e != nil {
			return nil
		}
		m := restartNote.FindStringSubmatch(next.RetryNote)
		if m == nil {
			return nil
		}
		cause, since := "quiet: no progress for "+m[1], lastProgress(a, endTime(a))
		if m[2] == "a heartbeat" {
			cause = "stale: no heartbeat for " + m[1]
			since, _ = time.Parse(time.RFC3339Nano, a.HeartbeatAt)
		}
		if saved := stuckCause.FindStringSubmatch(endSummary(a, "run-taken-over")); saved != nil {
			cause = saved[1]
			since, _ = time.Parse(time.RFC3339Nano, saved[2])
		}
		out := []watchPost{stuckPost(a, cause, since)}
		if startedProcess(*next) {
			out = append(out, watchPost{Step: a.Step, Event: "retried", Attempt: next.ID, Key: "retried/" + next.ID, Text: fmt.Sprintf("%s restarted as attempt %s: %s.", a.Step, next.ID, next.RetryNote)})
		}
		return out
	case "failed":
		m := stuckCause.FindStringSubmatch(endSummary(a, "run-failed"))
		if !a.Briefing || m == nil {
			return nil
		}
		cause := m[1]
		since, _ := time.Parse(time.RFC3339Nano, m[2])
		return []watchPost{
			stuckPost(a, cause, since),
			{Step: a.Step, Event: "stuck-exhausted", Attempt: a.ID, Key: exhaustedKey(a.ID), Commander: true,
				Text: fmt.Sprintf("@commander %s is stuck on its last attempt %s: %s. The step failed after %s, and sortie %d ended.", a.Step, a.ID, cause, triedRuns(r, a), a.Sortie)},
		}
	}
	return nil
}

func stuckPost(a mission.Attempt, cause string, since time.Time) watchPost {
	return watchPost{Step: a.Step, Event: "stuck", Attempt: a.ID, Key: stuckKey(a.ID, since), Text: fmt.Sprintf("%s attempt %s (%s) is stuck: %s.", a.Step, a.ID, a.Agent, cause)}
}

func endEvent(a mission.Attempt, typ string) (mission.Event, bool) {
	for i := len(a.Events) - 1; i >= 0; i-- {
		if a.Events[i].Type == typ {
			return a.Events[i], true
		}
	}
	return mission.Event{}, false
}

func startedProcess(a mission.Attempt) bool {
	_, ok := endEvent(a, "process-start")
	return ok
}

func pendingRetry(a mission.Attempt) bool {
	for i := len(a.Events) - 1; i >= 0; i-- {
		switch a.Events[i].Type {
		case "run-resumed":
			return false
		case stopForRetry:
			return true
		}
	}
	return false
}

func endSummary(a mission.Attempt, typ string) string {
	ev, _ := endEvent(a, typ)
	return ev.Summary
}

func endTime(a mission.Attempt) time.Time {
	ev, ok := endEvent(a, "run-"+strings.ReplaceAll(a.Status, "_", "-"))
	if !ok {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, ev.At)
	return t
}

func stamps(a mission.Attempt, types ...string) []time.Time {
	out := []time.Time{}
	if t, e := time.Parse(time.RFC3339Nano, a.Started); e == nil {
		out = append(out, t)
	}
	for _, ev := range a.Events {
		if t, e := time.Parse(time.RFC3339Nano, ev.At); e == nil && (len(types) == 0 || types[0] == ev.Type) {
			out = append(out, t)
		}
	}
	return out
}

func lastProgress(a mission.Attempt, before time.Time) time.Time {
	var last time.Time
	stamps := stamps(a)
	if t, e := time.Parse(time.RFC3339Nano, a.Updated); e == nil {
		stamps = append(stamps, t)
	}
	for _, p := range a.Progress {
		if t, e := time.Parse(time.RFC3339Nano, p.At); e == nil {
			stamps = append(stamps, t)
		}
	}
	for _, t := range stamps {
		if t.After(last) && (before.IsZero() || t.Before(before)) {
			last = t
		}
	}
	return last
}

func lastLaunch(a mission.Attempt) time.Time {
	var last time.Time
	for _, t := range stamps(a, relaunched) {
		if t.After(last) {
			last = t
		}
	}
	return last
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

func (in incident) stopNote() string {
	return in.cause() + " (last seen " + in.Since.UTC().Format(time.RFC3339Nano) + ")"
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
	return errors.Join(s.watchRuns(h, n, now), s.deliverWatch(h))
}

func (s *App) deliverWatch(h string) error {
	r, e := s.load(h)
	if e != nil {
		return e
	}
	return s.deliver(r)
}

func (s *App) watchRuns(h string, n int, now time.Time) error {
	r, e := s.load(h)
	if e != nil {
		return e
	}
	var errs []error
	if !relieved(r, n) {
		beats := map[string]time.Time{}
		for _, a := range r.State.Attempts {
			if a.Status != "running" || a.Machine != s.Catalog.Machine() {
				continue
			}
			if pendingRetry(a) {
				beats[a.ID] = time.Time{}
				continue
			}
			at, e := s.watchBeat(a)
			if e != nil {
				errs = append(errs, e)
				continue
			}
			beats[a.ID] = at
		}
		for _, in := range stuckRuns(r, beats, now, nil) {
			if in.Action != "" {
				errs = append(errs, s.act(h, r, in, now))
			}
		}
	}
	return errors.Join(errs...)
}

func (s *App) watchBeat(a mission.Attempt) (time.Time, error) {
	at, ok, e := s.Beats.LastBeat(a.ID)
	if e == nil && !ok && a.RetryNote != "" {
		if started, confirmed := endEvent(a, "process-start"); confirmed && retryProcessStopped(a) {
			at, _ = time.Parse(time.RFC3339Nano, started.At)
		}
	}
	return at, e
}

func (s *App) act(h string, r mission.Record, in incident, now time.Time) error {
	still := func(cur mission.Record, a mission.Attempt) bool {
		if a.ID != in.Run.ID || a.Machine != s.Catalog.Machine() {
			return false
		}
		var beat time.Time
		if !pendingRetry(a) {
			var e error
			beat, e = s.watchBeat(a)
			if e != nil {
				return false
			}
		}
		for _, x := range stuckRuns(cur, map[string]time.Time{a.ID: beat}, now, nil) {
			if x.Run.ID == a.ID && x.Action == in.Action && x.Since.Equal(in.Since) {
				return true
			}
		}
		return false
	}
	a := in.Run
	switch in.Action {
	case actRestart:
		c, req, anchor, r, e := s.prepareRetryRun(h, a.Step, captainName(r), "restarted after "+span(in.For)+" "+in.what(), in.stopNote(), still)
		if e != nil || c.Attempt.ID == "" {
			return e
		}
		_, e = s.launchRun(r, c, req, anchor, "retry")
		return e
	case actEscalate:
		brief := parseBriefing(stuckBriefing(r, in, triedRuns(r, a)))
		_, e := s.fail(h, a.Step, a.ID, in.stopNote(), &brief, still)
		return e
	case actRelaunch:
		return s.relaunch(h, a.ID, now, still)
	}
	return nil
}

func (s *App) relaunch(h, id string, now time.Time, still func(mission.Record, mission.Attempt) bool) error {
	var c mission.Claim
	var req harnessRun
	var anchor *mission.Seat
	r, e := s.update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if !still(*r, *a) {
			return mission.Problem("not_stuck", "run %s no longer waits for its launch", id)
		}
		if req, anchor, e = s.runSpec(*r, a.Step); e != nil {
			return e
		}
		req.Agent = a.Agent
		if a.Harness != "" {
			req.Harness = a.Harness
		}
		if !retryProcessStopped(*a) {
			return mission.ErrNoWrite
		}
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: relaunched, At: now.UTC().Format(time.RFC3339Nano), Summary: "the captain's watcher requested a replacement launch"})
		c, e = s.emitClaim(*r, *a)
		return e
	})
	if e != nil || c.Attempt.ID == "" {
		return e
	}
	_, e = s.launchRun(r, c, req, anchor, "relaunch")
	return e
}

func (s *App) flushWatch(ctx context.Context, h string, n int, now func() time.Time, wait func(time.Duration)) {
	deadline := now().Add(liveWindow)
	for ctx.Err() == nil && now().Before(deadline) {
		r, e := s.load(h)
		if e == nil {
			e = s.deliverContext(ctx, r)
		}
		if e == nil {
			return
		}
		s.watchLog(h, n, e)
		if d := deadline.Sub(now()); d > 0 {
			wait(min(beatInterval, d))
		}
	}
}

func (s *App) deliver(r mission.Record) error {
	ctx, cancel := context.WithTimeout(context.Background(), beatInterval)
	defer cancel()
	return s.deliverContext(ctx, r)
}

func (s *App) deliverContext(ctx context.Context, r mission.Record) error {
	if len(stuckRuns(r, nil, time.Time{}, nil)) == 0 {
		return nil
	}
	b, e := s.Bus(ctx)
	if e != nil {
		return e
	}
	author, e := busActor(captainName(r))
	if e != nil {
		return e
	}
	mine, e := b.Read(ctx, bus.ReadFilter{Channel: missionChannel(r), Author: author})
	if e != nil {
		return e
	}
	posted := map[string]bool{}
	for _, m := range mine {
		posted[m.IdempotencyKey] = true
	}
	var errs []error
	roots := map[string]int64{}
	for _, in := range stuckRuns(r, nil, time.Time{}, posted) {
		for _, p := range in.Posts {
			if roots[p.Step] == 0 {
				title := p.Step
				if i, e := stepIndex(r.Mission, p.Step); e == nil {
					title += " " + r.Mission.Steps[i].Title
				}
				if roots[p.Step], e = postOnce(ctx, b, bus.PostInput{Channel: missionChannel(r), Author: author, Text: r.Handle + " " + title,
					IdempotencyKey: "thread/" + r.Mission.Repo + "/" + r.Mission.Slug + "/" + p.Step, Labels: map[string]string{"kind": "thread", "step": p.Step}}); e != nil {
					errs = append(errs, e)
					continue
				}
			}
			post := bus.PostInput{Re: roots[p.Step], Author: author, Text: p.Text, IdempotencyKey: p.Key, Reserved: true,
				Labels: map[string]string{"kind": "event", "step": p.Step, "mission.event": p.Event, "attempt": p.Attempt}}
			if p.Commander {
				actors, e := b.Actors(ctx)
				if e != nil {
					errs = append(errs, e)
					continue
				}
				if post.Mentions, e = bus.ResolveMentions(author, p.Text, actors); e != nil {
					errs = append(errs, e)
					continue
				}
			}
			if _, e = postOnce(ctx, b, post); e != nil {
				errs = append(errs, e)
			}
		}
	}
	return errors.Join(errs...)
}

func postOnce(ctx context.Context, b bus.Store, in bus.PostInput) (int64, error) {
	if e := ctx.Err(); e != nil {
		return 0, e
	}
	res, e := b.Post(ctx, in)
	var conflict *bus.IdempotencyConflict
	if errors.As(e, &conflict) {
		return conflict.OriginalID, nil
	}
	return res.Message.ID, e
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
