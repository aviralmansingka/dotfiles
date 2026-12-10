package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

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
		if !local || beat.IsZero() || a.Status != "running" || a.Sortie != r.State.Sortie {
			continue
		}
		in := incident{Run: a}
		switch progress := lastProgress(a); {
		case now.Sub(beat) >= liveWindow:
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
		if a.Status == "running" && a.Machine == s.Catalog.Machine() {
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
	author, e := busActor(captainName(r))
	if e != nil {
		return e
	}
	ctx := context.Background()
	channel := "m/" + r.Mission.Repo + "/" + r.Mission.Slug
	var errs []error
	roots := map[string]int64{}
	for _, in := range incidents {
		a := in.Run
		if roots[a.Step] == 0 {
			title := a.Step
			if i, e := stepIndex(r.Mission, a.Step); e == nil {
				title += " " + r.Mission.Steps[i].Title
			}
			if roots[a.Step], e = postOnce(ctx, b, bus.PostInput{Channel: channel, Author: author, Text: r.Handle + " " + title,
				IdempotencyKey: "thread/" + r.Mission.Repo + "/" + r.Mission.Slug + "/" + a.Step, Labels: map[string]string{"kind": "thread", "step": a.Step}}); e != nil {
				errs = append(errs, e)
				continue
			}
		}
		_, e := postOnce(ctx, b, bus.PostInput{Re: roots[a.Step], Author: author, Reserved: true,
			Text:           fmt.Sprintf("%s attempt %s (%s) is stuck: %s for %s. Recovery is manual; inspect it with: mission open %s %s", a.Step, a.ID, a.Agent, in.Cause, span(in.For), r.Handle, a.Step),
			IdempotencyKey: "stuck/" + a.ID + "/" + in.Since.UTC().Format(time.RFC3339Nano),
			Labels:         map[string]string{"kind": "event", "step": a.Step, "mission.event": "stuck", "attempt": a.ID}})
		errs = append(errs, e)
	}
	return errors.Join(errs...)
}

func postOnce(ctx context.Context, b bus.Store, in bus.PostInput) (int64, error) {
	res, e := b.Post(ctx, in)
	var conflict *bus.IdempotencyConflict
	if errors.As(e, &conflict) {
		return conflict.OriginalID, nil
	}
	return res.Message.ID, e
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
