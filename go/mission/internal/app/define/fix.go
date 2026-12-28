package define

import (
	"slices"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type Fixes struct{ *Definer }

type FixView struct {
	Handle string `json:"handle"`
	Step   string `json:"step"`
	Title  string `json:"title"`
	Next   string `json:"next_command"`
}

func (s Fixes) Fix(h, text, actor string) (FixView, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return FixView{}, e
	}
	if e = ledger.OwnCaptain(r, actor, "fix"); e != nil {
		return FixView{}, e
	}
	if _, e = mission.Transition(r, mission.Move{Event: "fix"}, actor); e != nil {
		return FixView{}, e
	}
	next, step := r.Mission, r.FixStep(text)
	next.Steps = append(slices.Clone(r.Mission.Steps), step)
	if _, e = s.EditMission(h, next, r.State.Revision, false); e != nil {
		return FixView{}, e
	}
	return FixView{Handle: h, Step: step.ID, Title: step.Title, Next: "mission run " + h + " " + step.ID}, nil
}
