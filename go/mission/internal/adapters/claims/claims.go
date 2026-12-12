package claims

import (
	"errors"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const (
	Live       = "live"
	Stale      = "stale"
	Unknown    = "unknown"
	Released   = "released"
	LiveWindow = 2 * time.Minute
)

type View struct {
	State       string `json:"state"`
	HeartbeatAt string `json:"heartbeat_at,omitempty"`
	Since       string `json:"since,omitempty"`
}

func Of(a mission.Attempt, beat time.Time, machine string, now time.Time) View {
	if !mission.Active(a) {
		return View{State: Released, HeartbeatAt: a.HeartbeatAt}
	}
	v := View{State: Unknown}
	if !beat.IsZero() {
		v.HeartbeatAt = beat.UTC().Format(time.RFC3339Nano)
		age := now.Sub(beat)
		if age < LiveWindow {
			v.State = Live
			return v
		}
		v.State, v.Since = Stale, age.Round(time.Second).String()
	}
	if ProcessLive(a, machine) {
		v.State, v.Since = Live, ""
	}
	return v
}

func ProcessLive(a mission.Attempt, machine string) bool {
	if a.PID <= 0 || a.Machine != machine || a.Machine != platform.Machine() {
		return false
	}
	e := syscall.Kill(a.PID, 0)
	return e == nil || errors.Is(e, syscall.EPERM)
}

func LastProgress(a mission.Attempt) time.Time {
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
