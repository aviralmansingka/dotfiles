package main

import (
	"fmt"
	"path/filepath"

	"mission.local/prototype/internal/domain/mission"
)

func (s *App) retryStep(h, step, actor, note string, stuck func(mission.Record, mission.Attempt) bool) (mission.Claim, error) {
	c, req, anchor, r, e := s.prepareRetry(h, step, actor, note, stuck)
	if e != nil {
		return c, e
	}
	return s.launchRun(r, c, req, anchor, "retry")
}

func (s *App) prepareRetry(h, step, actor, note string, stuck func(mission.Record, mission.Attempt) bool) (mission.Claim, harnessRun, *mission.Seat, mission.Record, error) {
	return s.prepareRetryRun(h, step, actor, note, "", stuck)
}

func (s *App) prepareRetryRun(h, step, actor, note, stopNote string, stuck func(mission.Record, mission.Attempt) bool) (mission.Claim, harnessRun, *mission.Seat, mission.Record, error) {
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
		held := listedAttempt(*r)
		if stuck != nil && (held == nil || held.Step != step || !stuck(*r, *held)) {
			return mission.Problem("not_stuck", "%s no longer holds the stuck run the watcher saw", step)
		}
		if held != nil && stuck == nil {
			v, e := s.claimOf(*held)
			if e != nil {
				return e
			}
			switch {
			case held.Step != step:
				return mission.Problem("busy", "%s", holderLine(h, *held, v))
			case v.State == claimLive:
				return mission.Problem("claim_held", "%s", holderLine(h, *held, v))
			case v.State != claimStale:
				return mission.Problem("claim_unknown", "%s", holderLine(h, *held, v))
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
		if old.Machine != s.Catalog.Machine() {
			return mission.Problem("wrong_machine", "attempt %s is on %s; retry it there", old.ID, old.Machine)
		}
		if req, anchor, e = s.runSpec(*r, step); e != nil {
			return e
		}
		hs, e := harnessNamed(req.Harness)
		if e != nil {
			return e
		}
		if r.Mission.Kind == "implementation" && !managedStep(*r, *old) {
			return mission.Problem("step_base_missing", "%s has no recorded step branch and base to reset", step)
		}
		if managedStep(*r, *old) {
			if _, e = s.stepTip(*r, *old); e != nil {
				return e
			}
		}
		if old.Transcript == "" && sessionWritten(*old) {
			if e = s.snapshotTranscript(r, old); e != nil {
				return e
			}
		}
		if stuck != nil && !retryProcessStopped(*held) {
			if pendingRetry(*held) {
				return mission.Problem("claim_held", "waiting for run %s's owning wrapper to end its process", held.ID)
			}
			held.Events = append(held.Events, mission.Event{ID: mission.UID("event-"), Type: stopForRetry, At: mission.Now(), Summary: stopNote})
			return nil
		}
		if managedStep(*r, *old) {
			if e = s.Worktrees.ResetStep(old.Cwd, old.Branch, ss.Base); e != nil {
				return e
			}
		}
		r.State = next
		if r.State.Active == old.ID {
			summary := "Retried by " + actor + ": " + note
			if stuck != nil {
				summary = stopNote
				if pendingRetry(*old) {
					summary = endSummary(*old, stopForRetry)
				}
			}
			s.endRun(r, old, takenOver, summary)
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
	return c, req, anchor, r, e
}

func (s *App) runSpec(r mission.Record, step string) (harnessRun, *mission.Seat, error) {
	req := labeledRun(r, step)
	if i, e := stepIndex(r.Mission, step); e == nil && r.Mission.Steps[i].Agent != "any" {
		req.Agent = r.Mission.Steps[i].Agent
	}
	if n := len(r.State.Sorties); n > 0 {
		so := r.State.Sorties[n-1]
		if so.Seat != nil && so.Machine != s.Catalog.Machine() {
			return req, nil, mission.Problem("wrong_machine", "the captain's tab is on %s; retry it there", so.Machine)
		}
		return req, so.Seat, nil
	}
	return req, seatFromEnv(), nil
}

func (s *App) launchRun(r mission.Record, c mission.Claim, req harnessRun, anchor *mission.Seat, log string) (mission.Claim, error) {
	if anchor != nil && anchor.Mux == "rex" {
		return s.launchFloat(c, req, anchor, true)
	}
	args := []string{"run", r.Handle, c.Attempt.Step, "--harness", req.Harness, "--here", "--headless"}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	env := []string{"MISSION_VAULT=" + s.Repo.VaultPath(), "MISSION_RUN=" + c.Attempt.ID, "MISSION_ACTOR=" + c.Attempt.Agent}
	return c, s.detach(r, filepath.Join("artifacts", fmt.Sprintf("%03d", c.Attempt.Sequence), log+".log"), env, args...)
}
