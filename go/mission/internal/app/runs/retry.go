package runs

import (
	"fmt"
	"path/filepath"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/harness"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

func (s *Runs) Retry(h, step, actor, note string) (mission.Claim, error) {
	note = ledger.TrimNote(note)
	var c mission.Claim
	var req harness.Run
	var anchor *mission.Seat
	r, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := r.RequireResumed(); e != nil {
			return e
		}
		if e := r.State.Carry(s.Order); e != nil {
			return e
		}
		i, e := r.Mission.StepIndex(step)
		if e != nil {
			return e
		}
		st := r.Mission.Steps[i]
		if mission.Merged(r.Mission, r.State, step) {
			return mission.Problem("step_merged", "%s is merged and cannot be retried", step)
		}
		if a := r.State.Claim(step); a != nil {
			v, e := s.Claims.ClaimOf(*a)
			if e != nil {
				s.Ledger.Log(*r, a.ID, e)
			}
			switch {
			case v.State == claims.ClaimLive:
				return mission.Problem("claim_held", "%s", claims.HolderLine(h, *a, v))
			case v.State != claims.ClaimStale:
				return mission.Problem("claim_unknown", "%s", claims.HolderLine(h, *a, v))
			}
		}
		if e := r.HasAttemptsLeft(step); e != nil {
			return e
		}
		if e := claims.Claimable(*r); e != nil {
			return e
		}
		if e := claims.BriefCurrent(*r); e != nil {
			return e
		}
		old, e := r.RetryTarget(step)
		if e != nil {
			return e
		}
		next, e := mission.Transition(*r, mission.Move{Event: "retry", Step: step}, actor)
		if e != nil {
			return e
		}
		req = labeledRun(*r, step)
		req.Agent = r.NextTrooper()
		if st.Agent != "any" {
			req.Agent = st.Agent
		}
		hs, e := harness.Named(req.Harness)
		if e != nil {
			return e
		}
		if old.Machine != s.Host.Machine() {
			return mission.Problem("wrong_machine", "attempt %s is on %s; retry it there", old.ID, old.Machine)
		}
		if n := len(r.State.Sorties); n > 0 {
			so := r.State.Sorties[n-1]
			if so.Seat != nil && so.Machine != s.Host.Machine() {
				return mission.Problem("wrong_machine", "the captain's tab is on %s; retry it there", so.Machine)
			}
			anchor = so.Seat
		} else {
			anchor = harness.SeatFromEnv()
		}
		if old.Transcript == "" && harness.SessionWritten(*old) {
			if e = s.Reports.SnapshotTranscript(r, old); e != nil {
				return e
			}
		}
		if r.Mission.Kind == "implementation" && !claims.ManagedStep(*r, *old) {
			return mission.Problem("step_base_missing", "%s has no recorded step branch and base to reset", step)
		}
		base := ""
		if claims.ManagedStep(*r, *old) {
			if base, e = s.Worktree.ResetStep(*r, *old); e != nil {
				return e
			}
		}
		r.State = next
		r.State.CutStepBranch(step, base)
		if r.State.Holds(*old) {
			r.State.EndRun(old, mission.AttemptTakenOver, "Retried by "+actor+": "+note, s.Claims.Heartbeat(*r, old.ID))
		}
		a, e := s.Claims.StartAttempt(r, st, mission.Attempt{Agent: req.Agent, Harness: req.Harness, Cwd: old.Cwd, RetryNote: note})
		if e != nil {
			return e
		}
		if old.Status == mission.AttemptTakenOver {
			r.State.HandOver(old.ID, a.ID)
		}
		configureRun(*r, a, hs, true)
		c, e = s.Claims.EmitClaim(*r, *a)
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
	env := append(ledger.StateEnv(s.Files.Root()), "MISSION_RUN="+c.Attempt.ID, "MISSION_ACTOR="+c.Attempt.Agent)
	e = s.Seats.Detach(r, filepath.Join("artifacts", fmt.Sprintf("%03d", c.Attempt.Sequence), "retry.log"), env, args...)
	if e != nil {
		_, _ = s.Claims.Release(h, "", c.Attempt.ID, "retry launch failed: "+e.Error())
	}
	return c, e
}
