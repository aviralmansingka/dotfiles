package watch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/git"
)

type Watcher struct {
	Ledger *ledger.Ledger
	Beats  bus.Heartbeats
	Host   git.Host
	Bus    func() (bus.Store, error)
}

type incident struct {
	Run   mission.Attempt
	Cause string
	Since time.Time
	For   time.Duration
}

func stuckRuns(r mission.Record, beats map[string]time.Time, now time.Time) []incident {
	var out []incident
	if r.State.Status != mission.StatusRunning {
		return nil
	}
	for _, a := range r.State.Attempts {
		beat, local := beats[a.ID]
		if !local || beat.IsZero() || a.Status != mission.AttemptRunning || a.Sortie != r.State.Sortie {
			continue
		}
		in := incident{Run: a}
		switch progress := lastProgress(a); {
		case now.Sub(beat) >= ledger.LiveWindow:
			in.Cause, in.Since = "stale: no heartbeat", beat
		case now.Sub(progress) >= 3*r.Mission.UpdateEvery():
			in.Cause, in.Since = "quiet: no progress", progress
		default:
			continue
		}
		in.For = now.Sub(in.Since)
		out = append(out, in)
	}
	return out
}

func lastProgress(a mission.Attempt) time.Time {
	stamps := []string{a.Started, a.Updated}
	for _, ev := range a.Events {
		stamps = append(stamps, ev.At)
	}
	for _, p := range a.Progress {
		stamps = append(stamps, p.At)
	}
	var last time.Time
	for _, s := range stamps {
		if t, e := time.Parse(time.RFC3339Nano, s); e == nil && t.After(last) {
			last = t
		}
	}
	return last
}

func (s *Watcher) Watch(h string, n int, now time.Time) error {
	r, e := s.Ledger.Load(h)
	if e != nil || ledger.Relieved(r, n) {
		return e
	}
	beats := map[string]time.Time{}
	for _, a := range r.State.Attempts {
		if a.Status == mission.AttemptRunning && a.Machine == s.Host.Machine() {
			if beats[a.ID], _, e = s.Beats.LastBeat(a.ID); e != nil {
				return e
			}
		}
	}
	incidents := stuckRuns(r, beats, now)
	if len(incidents) == 0 {
		return nil
	}
	b, e := s.Bus()
	if e != nil {
		return e
	}
	author, e := ledger.Actor(ledger.CaptainName(r))
	if e != nil {
		return e
	}
	ctx := context.Background()
	var errs []error
	roots := map[string]int64{}
	for _, in := range incidents {
		a := in.Run
		if roots[a.Step] == 0 {
			if roots[a.Step], e = s.Ledger.StepThread(&r, b, author, a.Step); e != nil {
				errs = append(errs, e)
				continue
			}
		}
		_, e := ledger.PostOnce(ctx, b, bus.PostInput{Re: roots[a.Step], Author: author, Reserved: true, Unfollowed: ledger.Held(r, a.Step),
			Text:           fmt.Sprintf("%s attempt %s (%s) is stuck: %s for %s. Recovery is manual; inspect it with: mission open %s %s", a.Step, a.ID, a.Agent, in.Cause, ledger.Span(in.For), r.Handle, a.Step),
			IdempotencyKey: "stuck/" + a.ID + "/" + in.Since.UTC().Format(time.RFC3339Nano),
			Labels:         map[string]string{"kind": "event", "step": a.Step, "mission.event": "stuck", "attempt": a.ID}})
		errs = append(errs, e)
	}
	return errors.Join(errs...)
}
