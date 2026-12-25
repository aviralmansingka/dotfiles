package doctor

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	"mission.local/prototype/internal/app/trackersync"
	"mission.local/prototype/internal/ports/missions"
)

type Queue interface {
	missions.Outbox
	missions.Repos
}

func Trackers(ctx context.Context, w io.Writer, q Queue, now time.Time) []Check {
	d := &probe{w: w}
	repos, err := q.MissionRepos(ctx)
	if err != nil {
		d.report("trackers", err, "")
		return d.checks
	}
	lags, err := trackersync.Behind(ctx, q, q, now)
	if err != nil {
		d.report("trackers", err, "")
		return d.checks
	}
	var targets []string
	for _, r := range repos {
		if r.Tracker != "github" && r.Tracker != "linear" {
			continue
		}
		if t := trackersync.Target(r); !slices.Contains(targets, t) {
			targets = append(targets, t)
		}
	}
	for _, t := range targets {
		writes, handles, cause, next := 0, 0, "", time.Time{}
		for _, l := range lags {
			if l.Target != t {
				continue
			}
			writes += l.Writes
			handles++
			if cause == "" {
				cause = l.Error
			}
			if next.IsZero() || l.Next.Before(next) {
				next = l.Next
			}
		}
		if writes == 0 {
			d.report("trackers", nil, "%s has every write", t)
			continue
		}
		err := fmt.Errorf("%s is behind by %s on %d missions", t, trackersync.Writes(writes), handles)
		if handles == 1 {
			err = fmt.Errorf("%s is behind by %s on 1 mission", t, trackersync.Writes(writes))
		}
		if next.After(now) {
			err = fmt.Errorf("%w; next try %s", err, next.UTC().Format("15:04 UTC"))
		}
		if cause != "" {
			err = fmt.Errorf("%w: %s", err, cause)
		}
		d.report("trackers", err, "")
	}
	return d.checks
}
