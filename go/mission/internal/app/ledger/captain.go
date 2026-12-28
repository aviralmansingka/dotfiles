package ledger

import (
	"fmt"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

const captainPrefix = "captain-"

var LiveWindow = 2 * time.Minute

func CaptainName(r mission.Record) string { return captainPrefix + r.Mission.Slug }

func OwnCaptain(r mission.Record, actor, verb string) error {
	if own := CaptainName(r); actor != own {
		return mission.Problem("forbidden", "only %s may %s %s; you act as %s", own, verb, r.Handle, actor)
	}
	return nil
}

func CaptainBeat(r mission.Record) string {
	return fmt.Sprintf("captain/%s/%d", r.Handle, r.State.Sortie)
}

func Relieved(r mission.Record, n int) bool {
	switch r.State.Status {
	case mission.StatusStopped, mission.StatusFailed, mission.StatusCanceled:
		return true
	}
	return r.State.Sortie != n
}

func Span(d time.Duration) string {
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

const haltLookEvery = time.Second

func Halted(l *Ledger, h string, done <-chan struct{}) <-chan mission.Record {
	out := make(chan mission.Record, 1)
	go func() {
		tick := time.NewTicker(haltLookEvery)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				if r, e := l.Load(h); e == nil && (r.State.Status == mission.StatusStopped || r.State.Status == mission.StatusCanceled) {
					out <- r
					return
				}
			}
		}
	}()
	return out
}
