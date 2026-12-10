package main

import (
	"fmt"
	"path/filepath"

	"mission.local/prototype/internal/domain/mission"
)

func (s *App) retryStep(h, step, actor, note string, stuck bool) (mission.Claim, error) {
	var c mission.Claim
	var req harnessRun
	var anchor *mission.Seat
	r, e := s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		i, e := stepIndex(r.Mission, step)
		if e != nil {
			return e
		}
		st, ss := r.Mission.Steps[i], r.State.Steps[step]
		if mission.Merged(r.Mission, r.State, step) {
			return mission.Problem("step_merged", "%s is merged and cannot be retried", step)
		}
		if a := listedAttempt(*r); a != nil {
			local := stuck && a.Step == step && a.Machine == s.Catalog.Machine()
			if local {
				endLocal(*a)
			}
			v, e := s.claimOf(*a)
			if e != nil {
				return e
			}
			switch {
			case a.Step != step:
				return mission.Problem("busy", "%s", holderLine(h, *a, v))
			case local && processLiveness(*a) != processLive:
			case v.State == claimLive:
				return mission.Problem("claim_held", "%s", holderLine(h, *a, v))
			case v.State != claimStale:
				return mission.Problem("claim_unknown", "%s", holderLine(h, *a, v))
			}
		}
		if ss.Attempts >= r.Mission.AttemptBudget(step) {
			return mission.Problem("attempts_spent", "%s has no attempts left this sortie", step)
		}
		if e := claimable(*r); e != nil {
			return e
		}
		if e := s.briefCurrent(*r); e != nil {
			return e
		}
		old, e := mission.FindAttempt(&r.State, ss.Attempt)
		if e != nil || old.Sortie != r.State.Sortie || old.Status != "failed" && old.Status != "succeeded" && r.State.Active != old.ID {
			return mission.Problem("not_retryable", "%s needs a stale claim, failed attempt, or unmerged completed attempt to retry", step)
		}
		next, e := mission.Transition(*r, mission.Move{Event: "retry", Step: step}, actor)
		if e != nil {
			return e
		}
		req = labeledRun(*r, step)
		if st.Agent != "any" {
			req.Agent = st.Agent
		}
		hs, e := harnessNamed(req.Harness)
		if e != nil {
			return e
		}
		if old.Machine != s.Catalog.Machine() {
			return mission.Problem("wrong_machine", "attempt %s is on %s; retry it there", old.ID, old.Machine)
		}
		if n := len(r.State.Sorties); n > 0 {
			so := r.State.Sorties[n-1]
			if so.Seat != nil && so.Machine != s.Catalog.Machine() {
				return mission.Problem("wrong_machine", "the captain's tab is on %s; retry it there", so.Machine)
			}
			anchor = so.Seat
		} else {
			anchor = seatFromEnv()
		}
		if old.Transcript == "" && sessionWritten(*old) {
			if e = s.snapshotTranscript(r, old); e != nil {
				return e
			}
		}
		if r.Mission.Kind == "implementation" && !managedStep(*r, *old) {
			return mission.Problem("step_base_missing", "%s has no recorded step branch and base to reset", step)
		}
		if managedStep(*r, *old) {
			if _, e = s.stepTip(*r, *old); e != nil {
				return e
			}
			if e = s.Worktrees.ResetStep(old.Cwd, old.Branch, ss.Base); e != nil {
				return e
			}
		}
		r.State = next
		if r.State.Active == old.ID {
			s.endRun(r, old, takenOver, "Retried by "+actor+": "+note)
		}
		a, e := s.startAttempt(r, st, mission.Attempt{Agent: req.Agent, Harness: req.Harness, Cwd: old.Cwd, RetryNote: note})
		if e != nil {
			return e
		}
		if old.Status == takenOver {
			first, _ := mission.FindAttempt(&r.State, old.ID)
			first.TakenOverBy = a.ID
		}
		configureRun(*r, a, hs, true)
		c, e = s.emitClaim(*r, *a)
		return e
	})
	if e != nil {
		return c, e
	}
	if anchor != nil && anchor.Mux == "rex" {
		return s.launchFloat(c, req, anchor)
	}
	args := []string{"run", h, step, "--harness", req.Harness, "--here", "--headless"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	env := []string{"MISSION_VAULT=" + s.Repo.VaultPath(), "MISSION_RUN=" + c.Attempt.ID, "MISSION_ACTOR=" + c.Attempt.Agent}
	e = s.detach(r, filepath.Join("artifacts", fmt.Sprintf("%03d", c.Attempt.Sequence), "retry.log"), env, args...)
	if e != nil {
		_, _ = s.release(h, "", c.Attempt.ID, "retry launch failed: "+e.Error())
	}
	return c, e
}

func (s *App) prepareRetry(h, step, actor, note string, stuck func(mission.Record, mission.Attempt) bool) (mission.Claim, harnessRun, *mission.Seat, mission.Record, error) {
	return mission.Claim{}, harnessRun{}, nil, mission.Record{}, mission.Problem("not_implemented", "prepareRetry")
}
