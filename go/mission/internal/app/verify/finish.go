package verify

import (
	"bytes"
	"cmp"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

const mergeTries = 5

func (s *Verifier) Finish(h, id string, failed bool, note string) (mission.Record, error) {
	for try := 1; ; try++ {
		r, e := s.finish(h, id, failed, note)
		if de, ok := e.(*mission.DomainError); !ok || de.Code != "mission_tip_changed" || !r.Mission.Branching() || try == mergeTries {
			return r, e
		}
	}
}

func (s *Verifier) finish(h, id string, failed bool, note string) (mission.Record, error) {
	if !failed {
		r, e := s.Ledger.Load(h)
		if e != nil {
			return r, e
		}
		if e = r.RequireOpen(); e != nil {
			return r, e
		}
		if e = r.RequireResumed(); e != nil {
			return r, e
		}
		if r.State.Pending != "" && r.State.Checkpoints[r.State.Pending].Attempt != id && len(r.State.Held()) == 0 {
			return r, mission.Problem("review_pending", "review %s is waiting. Decide with:\n  %s", r.State.Pending, mission.AcceptCommand(r.Handle, r.State.Pending, ""))
		}
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return r, e
		}
		if a.Status == mission.AttemptSucceeded {
			return r, nil
		}
		if a, e = r.State.HeldRun(id); e != nil {
			return r, e
		}
		if e = r.RequireResumed(); e != nil {
			return r, e
		}
		moved, e := s.Worktree.Sync(r, *a)
		if e != nil {
			return r, e
		}
		if moved || !a.Briefing && !s.Verified(r, *a) {
			if r, e = s.preparing().Verify(h, id); e != nil {
				return r, e
			}
			a, _ = mission.FindAttempt(&r.State, id)
		}
		if len(a.Verifications) == 0 {
			return r, mission.Problem("checks_failed", "no checks ran; the claim is kept")
		}
		v := a.Verifications[len(a.Verifications)-1]
		if !mission.AllPassed(v, r.AttemptDefinition(*a)) {
			if len(v.Results) > 0 && v.Results[0].Verdict == mission.VerdictFailed {
				return r, mission.Problem("missing_artifact", "required result check failed; the claim is kept: %s", mission.VerificationSummary(v))
			}
			return r, mission.Problem("checks_failed", "required checks did not pass; the claim is kept: %s", mission.VerificationSummary(v))
		}
	}
	var retire func() error
	r, e := s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := r.RequireResumed(); e != nil {
			return e
		}
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if a.Status == mission.AttemptSucceeded && !failed {
			return mission.ErrNoWrite
		}
		if a, e = r.State.HeldRun(id); e != nil {
			return e
		}
		if retire == nil {
			if e := r.RequireResumed(); e != nil {
				return e
			}
		}
		_ = s.Reports.SnapshotTranscript(r, a)
		if !failed {
			if retire == nil && claims.ManagedStep(*r, *a) {
				if _, e := s.Worktree.Tip(*r, *a); e != nil {
					return e
				}
				if e := s.Worktree.RequireCommitted(*r, a.Cwd); e != nil {
					return e
				}
			}
			if retire == nil && !s.Verified(*r, *a) {
				return mission.Problem("evidence_changed", "checked input changed; run checks again before completing")
			}
			if r.DefinitionHash != a.SpecHash {
				return mission.Problem("brief_changed", "brief changed during this run; completion refused")
			}
			p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
			if e != nil {
				return e
			}
			b, e := os.ReadFile(p)
			if e != nil || len(bytes.TrimSpace(b)) == 0 {
				return mission.Problem("missing_artifact", "write the nonempty artifact before completing: %s", a.Artifact)
			}
			if len(b) > 16<<20 {
				return mission.Problem("too_large", "artifact exceeds 16 MiB")
			}
			a.ArtifactWritten(mission.Digest(b))
			if retire == nil && !slices.ContainsFunc(r.Mission.Checkpoints, func(cp mission.Checkpoint) bool { return cp.After == a.Step }) {
				merged, e := s.Merge(*r, *a)
				if e != nil {
					return e
				}
				retire = merged
			}
		} else if a.Briefing {
			snap := s.Subject(*r, *a, r.AttemptDefinition(*a))
			if a.ArtifactHash == "" || snap.ArtifactHash != a.ArtifactHash {
				return mission.Problem("evidence_changed", "failure briefing changed during checks; submit it again")
			}
		}
		if failed {
			return r.FailRun(a, note, s.Claims.Heartbeat(*r, a.ID))
		}
		r.Lands = s.Shipper != nil && s.Shipper.Lands(*r)
		return r.CompleteRun(a, note, s.Claims.Heartbeat(*r, a.ID))
	})
	if e == nil && retire != nil {
		if e = retire(); e != nil {
			return r, e
		}
	}
	if e == nil && s.Shipper != nil {
		r = s.Shipper.Shipped(r)
	}
	return r, e
}

func (s *Verifier) Fail(h, stepID, run, note string, brief *ledger.Briefing) (mission.Record, error) {
	if brief != nil {
		note = cmp.Or(ledger.TrimNote(note), brief.Sections["cause"])
	}
	if note = ledger.TrimNote(note); note == "" {
		return mission.Record{}, mission.Problem("usage", "fail needs --brief FILE with a Cause section")
	}
	var id string
	prep := s.preparing()
	r, e := prep.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		if e := r.RequireResumed(); e != nil {
			return e
		}
		a, e := r.ClaimedRun(stepID, run)
		if e != nil {
			return e
		}
		if e := r.RequireResumed(); e != nil {
			return e
		}
		id = a.ID
		if brief == nil {
			return mission.ErrNoWrite
		}
		if e := s.writeBriefing(*r, *a, brief.Text); e != nil {
			return e
		}
		a.RecordBriefing()
		return nil
	})
	if e != nil {
		return r, e
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if brief != nil {
		if r, e = prep.Verify(h, id); e != nil {
			return r, e
		}
	}
	if r, e = s.Finish(h, id, true, note); e != nil || r.State.Status != mission.StatusRetrying {
		return r, e
	}
	if e = s.Sorties.NextSortie(h); e != nil {
		return r, e
	}
	return s.Ledger.Load(h)
}

func (s Verifier) preparing() *Verifier {
	s.Ledger = s.Ledger.Preparing()
	w := *s.Worktree
	w.Ledger = s.Ledger
	s.Worktree = &w
	return &s
}
