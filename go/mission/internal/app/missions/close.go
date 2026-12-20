package missions

import (
	"mission.local/prototype/internal/domain/mission"
)

const ClosedStatus = mission.StatusCanceled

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

func (s *App) Close(h, note string, force bool) (ClosedView, error) {
	var out ClosedView
	_, e := s.Update(h, func(r *mission.Record) error {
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
