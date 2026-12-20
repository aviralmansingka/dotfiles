package missions

import (
	"cmp"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

const ClosedStatus = mission.StatusCanceled

type ClosedView struct {
	Handle    string `json:"handle"`
	Status    string `json:"status"`
	ClosedAt  string `json:"closed_at,omitempty"`
	CloseNote string `json:"close_note,omitempty"`
	Already   bool   `json:"already,omitempty"`
}

func requireOpen(r mission.Record) error {
	if r.State.Status != ClosedStatus && r.State.Status != mission.StatusSucceeded {
		return nil
	}
	return mission.Problem("closed", "mission %s is closed; start a new mission with:\n  mission define %s/NAME --file BRIEF", r.Handle, r.Mission.Repo)
}

func unfinishedSteps(r mission.Record) []string {
	out := []string{}
	for _, step := range r.Mission.Steps {
		if r.State.Steps[step.ID].Status != "passed" {
			out = append(out, step.ID)
		}
	}
	return out
}

func (s *App) Close(h, note string, force bool) (ClosedView, error) {
	var out ClosedView
	_, e := s.Update(h, func(r *mission.Record) error {
		if r.State.Status == ClosedStatus {
			out = ClosedView{Handle: r.Handle, Status: ClosedStatus, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote, Already: true}
			return mission.ErrNoWrite
		}
		open := unfinishedSteps(*r)
		if !force && (r.State.Active != "" || len(open) > 0) {
			return mission.Problem("unfinished", "%s still has open work: %s. The general can cancel it with:\n  mission cancel %s --note %q", r.Handle, openWork(r.State.Active, open), h, cmp.Or(strings.TrimSpace(note), "worktree retired by /cleanup"))
		}
		r.State.Status = ClosedStatus
		r.State.ClosedAt = mission.Now()
		r.State.CloseNote = note
		out = ClosedView{Handle: r.Handle, Status: ClosedStatus, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote}
		return nil
	})
	return out, e
}

func openWork(active string, steps []string) string {
	parts := []string{}
	if active != "" {
		parts = append(parts, "active attempt "+active)
	}
	if len(steps) > 0 {
		parts = append(parts, "steps not passed: "+strings.Join(steps, ", "))
	}
	return strings.Join(parts, "; ")
}
