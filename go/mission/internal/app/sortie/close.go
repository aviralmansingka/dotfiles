package sortie

import (
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type ClosedView struct {
	Handle    string                `json:"handle"`
	Status    mission.MissionStatus `json:"status"`
	ClosedAt  string                `json:"closed_at,omitempty"`
	CloseNote string                `json:"close_note,omitempty"`
	Already   bool                  `json:"already,omitempty"`
}

func closedView(r mission.Record, already bool) ClosedView {
	return ClosedView{Handle: r.Handle, Status: r.State.Status, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote, Already: already}
}

func (s *Sorties) Close(h, note string, force bool) (ClosedView, error) {
	var out ClosedView
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		already, e := r.Close(note, force)
		if e != nil {
			return e
		}
		out = closedView(*r, already)
		if already {
			return mission.ErrNoWrite
		}
		return nil
	})
	return out, e
}

func (s *Sorties) Cancel(h, note string) (ClosedView, error) {
	if note = ledger.TrimNote(note); note == "" {
		return ClosedView{}, mission.Problem("usage", "cancel needs --note TEXT: the record keeps why the mission stopped")
	}
	return s.end(h, note, (*mission.Record).Cancel)
}

func (s *Sorties) Succeed(h, note string) (ClosedView, error) {
	return s.end(h, note, (*mission.Record).Complete)
}

func (s *Sorties) PassClosed(h string, closed []string) error {
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		changed, e := r.PassClosed(closed)
		if e == nil && !changed {
			return mission.ErrNoWrite
		}
		return e
	})
	return e
}

func (s *Sorties) end(h, note string, end func(*mission.Record, string, func(string) string) error) (ClosedView, error) {
	var out ClosedView
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if r.State.Status.Finished() {
			out = closedView(*r, true)
			return mission.ErrNoWrite
		}
		if e := r.State.Carry(s.Order); e != nil {
			return e
		}
		if e := end(r, note, func(run string) string { return s.Claims.Heartbeat(*r, run) }); e != nil {
			return e
		}
		out = closedView(*r, false)
		return nil
	})
	return out, e
}
