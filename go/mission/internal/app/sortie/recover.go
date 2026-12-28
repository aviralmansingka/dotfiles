package sortie

import (
	"errors"
	"fmt"
	"time"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

type Recovery struct{ *Sorties }

func (s Recovery) Recover(booted time.Time) ([]CaptainView, error) {
	records, e := s.Ledger.List()
	if e != nil {
		return nil, e
	}
	var out []CaptainView
	var errs []error
	for _, r := range records {
		orphaned, e := s.orphaned(r)
		if e == nil && !orphaned {
			continue
		}
		var v CaptainView
		if e == nil {
			lost := cutOff(r, s.Host.Machine(), booted)
			s.clearSeats(r, lost)
			v, e = s.restart(r.Handle, lost)
		}
		if e != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Handle, e))
			continue
		}
		out = append(out, v)
	}
	return out, errors.Join(errs...)
}

func (s Recovery) commanded(r mission.Record) (mission.Sortie, bool) {
	n := r.State.Sortie
	if r.State.Status != mission.StatusRunning && r.State.Status != mission.StatusWaiting && r.State.Status != mission.StatusParked || n < 1 || n > len(r.State.Sorties) {
		return mission.Sortie{}, false
	}
	so := r.State.Sorties[n-1]
	return so, so.Machine == s.Host.Machine() && so.Session != "" && so.Seat != nil && so.Seat.Mux == "rex"
}

func (s Recovery) orphaned(r mission.Record) (bool, error) {
	so, ok := s.commanded(r)
	if !ok {
		return false, nil
	}
	home, e := s.Seats.Home(r, so.Seat)
	if e != nil {
		return false, e
	}
	_, alive := s.Seats.Find(home, "block", so.Seat.Block)
	return !alive, nil
}

func (s Recovery) clearSeats(r mission.Record, lost []mission.Attempt) {
	home, e := s.Seats.Opened(r)
	if e != nil || home == "" {
		return
	}
	for _, a := range lost {
		if a.Seat != nil && a.Seat.Mux == "rex" {
			s.Seats.Find(home, "block", a.Seat.Block)
		}
	}
}

func cutOff(r mission.Record, machine string, booted time.Time) []mission.Attempt {
	var out []mission.Attempt
	for _, a := range r.State.Attempts {
		if a.Status != mission.AttemptRunning || a.Sortie != r.State.Sortie || a.Machine != machine || a.ProcessExited || a.PID <= 0 {
			continue
		}
		started, e := time.Parse(time.RFC3339Nano, a.Started)
		if e == nil && started.Before(booted) || !claims.ProcessLive(a) {
			out = append(out, a)
		}
	}
	return out
}
