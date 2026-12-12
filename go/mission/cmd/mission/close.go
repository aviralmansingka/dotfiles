package main

import (
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

const closedStatus = mission.StatusCanceled

type closedView struct {
	Handle    string `json:"handle"`
	Status    string `json:"status"`
	ClosedAt  string `json:"closed_at,omitempty"`
	CloseNote string `json:"close_note,omitempty"`
	Already   bool   `json:"already,omitempty"`
}

func requireOpen(r mission.Record) error {
	if r.State.Status != closedStatus && r.State.Status != mission.StatusSucceeded {
		return nil
	}
	return mission.Problem("closed", "mission %s is closed; start a new mission with:\n  mission define %s/NAME --file BRIEF", r.Handle, r.Mission.Repo)
}

func unfinishedSteps(r mission.Record) []string {
	out := []string{}
	for _, step := range r.Mission.Steps {
		if !mission.Merged(r.Mission, r.State, step.ID) {
			out = append(out, step.ID)
		}
	}
	return out
}

func (s *App) close(h, note string, force bool) (closedView, error) {
	var out closedView
	_, e := s.update(h, func(r *mission.Record) error {
		if r.State.Status == closedStatus {
			out = closedView{Handle: r.Handle, Status: closedStatus, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote, Already: true}
			return mission.ErrNoWrite
		}
		open := unfinishedSteps(*r)
		if !force && (r.State.Active != "" || len(open) > 0) {
			return mission.Problem("unfinished", "%s still has open work: %s. The general can cancel it with:\n  mission cancel %s --note %q", r.Handle, openWork(r.State.Active, open), h, platform.Fallback(strings.TrimSpace(note), "worktree retired by /cleanup"))
		}
		r.State.Status = closedStatus
		r.State.ClosedAt = mission.Now()
		r.State.CloseNote = note
		out = closedView{Handle: r.Handle, Status: closedStatus, ClosedAt: r.State.ClosedAt, CloseNote: r.State.CloseNote}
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
		parts = append(parts, "steps not merged: "+strings.Join(steps, ", "))
	}
	return strings.Join(parts, "; ")
}
