package sortie

import (
	"context"
	"errors"
	"fmt"
	"time"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const settled = 10 * time.Minute

type Lookout struct {
	Recovery
	Beats       bus.Heartbeats
	Bus         func() (bus.Store, error)
	since, last time.Time
}

func (s *Lookout) Look(now, booted time.Time) ([]CaptainView, error) {
	if s.last.IsZero() || now.Sub(s.last) >= ledger.LiveWindow {
		s.since = now
	}
	s.last = now
	records, e := s.Ledger.List()
	if e != nil {
		s.last = time.Time{}
		return nil, e
	}
	var out []CaptainView
	var errs []error
	for _, r := range records {
		so, ok := s.commanded(r)
		if !ok {
			continue
		}
		beat, ok, e := s.Beats.LastBeat(ledger.CaptainBeat(r))
		if e != nil {
			s.last = time.Time{}
			errs = append(errs, e)
			continue
		}
		if !ok || now.Sub(beat) < ledger.LiveWindow || now.Sub(s.since) < ledger.LiveWindow {
			continue
		}
		if revived, e := time.Parse(time.RFC3339Nano, so.Revived); e == nil && beat.Before(revived.Add(settled)) {
			errs = append(errs, s.report(r, so.Revived, "it went silent again"))
			continue
		}
		v, e := s.revive(r, so, now, booted)
		if e != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Handle, e))
		}
		if v.Action != "" {
			out = append(out, v)
		}
	}
	return out, errors.Join(errs...)
}

func (s *Lookout) revive(r mission.Record, so mission.Sortie, now, booted time.Time) (CaptainView, error) {
	at, marked := now.UTC().Format(time.RFC3339Nano), false
	_, e := s.Ledger.Update(r.Handle, func(r *mission.Record) error {
		if marked = r.State.ReviveCaptain(so.Number, so.Revived, at); !marked {
			return mission.ErrNoWrite
		}
		return nil
	})
	if e != nil || !marked {
		return CaptainView{}, e
	}
	lost := cutOff(r, s.Host.Machine(), booted)
	s.clearSeats(r, lost)
	home, e := s.Seats.Home(r, so.Seat)
	hung := false
	var v CaptainView
	if e == nil {
		_, hung = s.Seats.Find(home, "block", so.Seat.Block)
		v, e = s.restart(r.Handle, lost)
	}
	if e != nil && v.Seat == nil {
		return CaptainView{}, errors.Join(e, s.report(r, at, fmt.Sprint(e)))
	}
	if hung {
		e = errors.Join(e, s.Seats.ClosePane(home, so.Seat.Block))
	}
	return v, e
}

func (s *Lookout) report(r mission.Record, revived, cause string) error {
	b, e := s.Bus()
	if e != nil {
		return e
	}
	captain := ledger.CaptainName(r)
	author, e := ledger.Actor(captain)
	if e != nil {
		return e
	}
	commander, e := ledger.Actor("commander")
	if e != nil {
		return e
	}
	general, e := ledger.Actor("")
	if e != nil {
		return e
	}
	ctx, channel := context.Background(), "m/"+r.Handle
	if e = b.CreateChannel(ctx, channel, false, general); e != nil {
		return e
	}
	id, e := ledger.PostOnce(ctx, b, bus.PostInput{Channel: channel, Author: author, Reserved: true, Mentions: []string{commander, general},
		Text:           fmt.Sprintf("@%s %s is lost and could not be revived: %s. No step moves until it is back. Bring it back with: mission open --actor %s", commander, captain, cause, captain),
		IdempotencyKey: "captain-lost/" + r.Handle + "/" + revived,
		Labels:         map[string]string{"kind": "event", "mission.event": "captain-lost", "mission.reason": bus.ReasonFailure}})
	if e != nil {
		return e
	}
	return ledger.Report(ctx, s.Ledger, b, r, ledger.ReportedPost{ID: id, Author: author, Event: bus.ReportCaptainLost,
		Detail: fmt.Sprintf("%s could not be revived: %s. Bring it back with `mission open --actor %s`.", captain, cause, captain)})
}
