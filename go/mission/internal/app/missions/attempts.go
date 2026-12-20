package missions

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"mission.local/prototype/internal/domain/mission"
)

func (s *App) Hook(h, id string, ev mission.Event) (mission.Record, error) {
	if e := mission.CheckHook(ev); e != nil {
		return mission.Record{}, e
	}
	if ev.ID == "" {
		ev.ID = mission.UID("event-")
	}
	ev.At = ""
	ev.Fingerprint = ""
	b, _ := json.Marshal(ev)
	finger := mission.Digest(b)
	return s.Update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if a.TakenOverBy != "" {
			_, e = r.State.HeldRun(id)
			return e
		}
		recorded, e := r.State.RecordHook(a, ev, finger)
		if e != nil || !recorded || !ev.Settles() {
			return e
		}
		return s.snapshotTranscript(r, a)
	})
}
func (s *App) snapshotTranscript(r *mission.Record, a *mission.Attempt) error {
	if a.SessionFile == "" {
		return nil
	}
	f, e := os.Open(a.SessionFile)
	if e != nil {
		return mission.Problem("transcript_unavailable", "cannot preserve session transcript: %v", e)
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, (16<<20)+1))
	if e != nil {
		return e
	}
	if len(b) > 16<<20 {
		return mission.Problem("transcript_too_large", "transcript exceeds prototype's 16 MiB preservation limit")
	}
	rel := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "session.jsonl"))
	p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, rel)
	if e != nil {
		return e
	}
	if e = s.Files.Write(p, b); e != nil {
		return e
	}
	a.TranscriptSaved(rel)
	return nil
}
func (s *App) Finish(h, id string, failed bool, note string) (mission.Record, error) {
	if !failed {
		r, e := s.Load(h)
		if e != nil {
			return r, e
		}
		if e = r.RequireOpen(); e != nil {
			return r, e
		}
		if r.State.Pending != "" && r.State.Checkpoints[r.State.Pending].Attempt != id {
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
		if !a.Briefing && !s.verified(r, *a) {
			if r, e = s.preparingResult().verify(h, id); e != nil {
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
	return s.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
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
		_ = s.snapshotTranscript(r, a)
		if !failed {
			if managedStep(*r, *a) {
				if _, e := s.stepTip(*r, *a); e != nil {
					return e
				}
				if e := s.requireCommitted(*r, a.Cwd); e != nil {
					return e
				}
			}
			if !s.verified(*r, *a) {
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
			if !slices.ContainsFunc(r.Mission.Checkpoints, func(cp mission.Checkpoint) bool { return cp.After == a.Step }) {
				if e := s.mergeStep(*r, *a); e != nil {
					return e
				}
			}
		} else if a.Briefing {
			snap := s.subject(*r, *a, r.AttemptDefinition(*a))
			if a.ArtifactHash == "" || snap.ArtifactHash != a.ArtifactHash {
				return mission.Problem("evidence_changed", "failure briefing changed during checks; submit it again")
			}
		}
		if failed {
			return r.FailRun(a, note, s.heartbeat(*r, a.ID))
		}
		return r.CompleteRun(a, note, s.heartbeat(*r, a.ID))
	})
}

func (s *App) Fail(h, stepID, run, note string, brief *Briefing) (mission.Record, error) {
	if brief != nil {
		note = cmp.Or(trimNote(note), brief.sections["cause"])
	}
	if note = trimNote(note); note == "" {
		return mission.Record{}, mission.Problem("usage", "fail needs --brief FILE with a Cause section")
	}
	var id string
	prep := s.preparingResult()
	r, e := prep.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		a, e := r.ClaimedRun(stepID, run)
		if e != nil {
			return e
		}
		id = a.ID
		if brief == nil {
			return mission.ErrNoWrite
		}
		if e := s.writeBriefing(*r, *a, brief.text); e != nil {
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
		if r, e = prep.verify(h, id); e != nil {
			return r, e
		}
	}
	if r, e = s.Finish(h, id, true, note); e != nil || r.State.Status != mission.StatusRetrying {
		return r, e
	}
	if _, e = s.nextSortie(h); e != nil {
		return r, e
	}
	return s.Load(h)
}
