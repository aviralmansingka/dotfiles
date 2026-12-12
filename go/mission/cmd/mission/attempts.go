package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func (s *App) hook(h, id string, ev mission.Event) (mission.Record, error) {
	allowed := map[string]bool{"session-start": true, "agent-end": true, "agent-settled": true, "tool-start": true, "tool-end": true, "session-end": true, "process-start": true, "process-exit": true, "note": true, "question": true}
	if !allowed[ev.Type] {
		return mission.Record{}, mission.Problem("invalid_event", "unsupported lifecycle event %s", ev.Type)
	}
	if len(ev.Summary) > 4000 {
		return mission.Record{}, mission.Problem("too_large", "event summary exceeds 4000 characters")
	}
	if ev.ID == "" {
		ev.ID = mission.UID("event-")
	}
	ev.At = ""
	ev.Fingerprint = ""
	b, _ := json.Marshal(ev)
	finger := mission.Digest(b)
	return s.update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if a.TakenOverBy != "" {
			_, e = runFor(r, id)
			return e
		}
		for _, old := range a.Events {
			if old.ID == ev.ID {
				if old.Fingerprint != finger {
					return mission.Problem("event_conflict", "event id reused with different content")
				}
				return nil
			}
		}
		if len(a.Events) >= 4096 {
			return mission.Problem("event_limit", "attempt event limit reached")
		}
		if ev.Type == "process-start" || ev.Type == "process-exit" {
			return mission.Problem("reserved_event", "process events are reserved for the run wrapper")
		}
		if ev.SessionID != "" {
			if a.SessionID != "" && a.SessionID != ev.SessionID {
				return mission.Problem("session_mismatch", "event session does not match claimed session")
			}
			a.SessionID = ev.SessionID
		}
		if a.Execution == "pi" && ev.Type == "session-start" {
			if managedStep(*r, *a) && a.Seat != nil {
				if a.Seat.Session != ev.Workspace || ev.Pane == "" {
					return mission.Problem("workspace_mismatch", "restore the Pi owner in the step workspace")
				}
				a.Seat.Block = ev.Pane
			} else {
				if r.State.Runtime == nil || r.State.Runtime.Workspace != ev.Workspace || ev.Pane == "" {
					return mission.Problem("workspace_mismatch", "restore the Pi owner in the repository workspace")
				}
				r.State.Runtime.Pane = ev.Pane
			}
		}
		if ev.SessionFile != "" {
			a.SessionFile = ev.SessionFile
		}
		ev.At = mission.Now()
		ev.Fingerprint = finger
		a.Events = append(a.Events, ev)
		a.Updated = ev.At
		if ev.Type == "question" && r.State.Holds(*a) {
			r.State.Status = "waiting"
		}
		if ev.Type == "agent-end" || ev.Type == "agent-settled" || ev.Type == "session-end" {
			if e = s.snapshotTranscript(r, a); e != nil {
				return e
			}
			if ev.Type == "session-end" && a.Execution == "pi" && r.State.Holds(*a) {
				r.State.Status = "waiting"
			}
		}
		return nil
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
	p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, rel)
	if e != nil {
		return e
	}
	if e = platform.AtomicWrite(p, b); e != nil {
		return e
	}
	a.Transcript = rel
	return nil
}
func (s *App) finish(h, id string, failed bool, note string) (mission.Record, error) {
	if !failed {
		r, e := s.load(h)
		if e != nil {
			return r, e
		}
		if e = requireOpen(r); e != nil {
			return r, e
		}
		a, e := mission.FindAttempt(&r.State, id)
		if r.State.Pending != "" && r.State.Checkpoints[r.State.Pending].Attempt != id && (e != nil || !r.State.Holds(*a)) {
			return r, mission.Problem("review_pending", "review %s is waiting. Decide with:\n  %s", r.State.Pending, decisionLine(r.Handle, r.State.Pending, "accept", ""))
		}
		if e != nil {
			return r, e
		}
		if a.Status == "succeeded" {
			return r, nil
		}
		if a, e = runFor(&r, id); e != nil {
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
		if !mission.AllPassed(v, attemptDefinition(r, *a)) {
			if len(v.Results) > 0 && v.Results[0].Verdict == "failed" {
				return r, mission.Problem("missing_artifact", "required result check failed; the claim is kept: %s", mission.VerificationSummary(v))
			}
			return r, mission.Problem("checks_failed", "required checks did not pass; the claim is kept: %s", mission.VerificationSummary(v))
		}
	}
	var refusal error
	rec, err := s.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		a, e := mission.FindAttempt(&r.State, id)
		if e != nil {
			return e
		}
		if a.Status == "succeeded" && !failed {
			return mission.ErrNoWrite
		}
		if a, e = runFor(r, id); e != nil {
			return e
		}
		_ = s.snapshotTranscript(r, a)
		if !failed {
			if managedStep(*r, *a) {
				if _, e := s.stepTip(*r, *a); e != nil {
					return e
				}
				if e := requireCommitted(*r, a.Cwd); e != nil {
					return e
				}
			}
			if !s.verified(*r, *a) {
				return mission.Problem("evidence_changed", "checked input changed; run checks again before completing")
			}
			if r.DefinitionHash != a.SpecHash {
				return mission.Problem("brief_changed", "brief changed during this run; completion refused")
			}
			p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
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
			a.ArtifactHash = mission.Digest(b)
			ss := r.State.Steps[a.Step]
			ss.Status, ss.MergeError = "passed", ""
			r.State.Steps[a.Step] = ss
			if !slices.ContainsFunc(r.Mission.Checkpoints, func(cp mission.Checkpoint) bool { return cp.After == a.Step }) {
				if e := s.mergeStep(*r, *a); e != nil {
					if mergeRefused(r, a, e) {
						refusal = e
						return nil
					}
					return e
				}
			}
		} else if a.Briefing {
			snap := s.subject(*r, *a, attemptDefinition(*r, *a))
			if a.ArtifactHash == "" || snap.ArtifactHash != a.ArtifactHash {
				return mission.Problem("evidence_changed", "failure briefing changed during checks; submit it again")
			}
		}
		status := "succeeded"
		if failed {
			status = "failed"
		}
		s.endRun(r, a, status, note)
		if failed {
			return failRun(r, a, note)
		}
		ss := r.State.Steps[a.Step]
		ss.Status, ss.Attempt, ss.Evidence = mission.StepMerged, a.ID, a.Artifact
		for _, cp := range r.Mission.Checkpoints {
			if cp.After == a.Step {
				ss.Status = "passed"
				r.State.Checkpoints[cp.ID] = mission.CheckState{Status: "pending", Attempt: a.ID, Evidence: a.Artifact, Hash: a.ArtifactHash}
			}
		}
		r.State.Steps[a.Step] = ss
		return advance(r)
	})
	if err != nil {
		return rec, err
	}
	return rec, refusal
}

func advance(r *mission.Record) error {
	s := &r.State
	s.Pending = ""
	if ids := pendingReviewIDs(*r); len(ids) > 0 {
		s.Pending = ids[0]
	}
	if s.Active != "" {
		return nil
	}
	if s.Question != "" || s.Pending != "" {
		s.Status = mission.StatusWaiting
		for _, cp := range r.Mission.Checkpoints {
			if cp.ID == s.Pending {
				s.Current = cp.After
			}
		}
		return nil
	}
	next, err := mission.NextStep(r.Mission, *s)
	if err == nil {
		s.Current = next.ID
		return nil
	}
	if de, ok := err.(*mission.DomainError); !ok || de.Code != "complete" {
		return err
	}
	s.Status, s.ClosedAt, s.Current = mission.StatusSucceeded, mission.Now(), ""
	if n := len(s.Sorties); n > 0 && s.Sorties[n-1].Outcome == "" {
		s.Sorties[n-1].Outcome, s.Sorties[n-1].Ended = mission.StatusSucceeded, s.ClosedAt
	}
	return nil
}

func failRun(r *mission.Record, a *mission.Attempt, note string) error {
	ss := r.State.Steps[a.Step]
	ss.Status, ss.Attempt = "running", a.ID
	r.State.Steps[a.Step] = ss
	running := *r
	running.State.Status = mission.StatusRunning
	captain := captainPrefix + r.Mission.Slug
	st, e := mission.Transition(running, mission.Move{Event: "fail", Step: a.Step, Note: note, At: mission.Now()}, captain)
	if e != nil {
		return e
	}
	if st.Status == mission.StatusRetrying && st.Sortie == 0 {
		st.Status = mission.StatusFailed
	}
	if st.Status == mission.StatusFailed {
		st.ClosedAt = mission.Now()
	}
	r.State = st
	return nil
}

func (s *App) fail(h, stepID, run, note string, brief *briefing) (mission.Record, error) {
	if brief != nil {
		note = platform.Fallback(trimNote(note), brief.sections["cause"])
	}
	if note = trimNote(note); note == "" {
		return mission.Record{}, mission.Problem("usage", "fail needs --brief FILE with a Cause section")
	}
	var id string
	prep := s.preparingResult()
	r, e := prep.update(h, func(r *mission.Record) error {
		if e := requireOpen(*r); e != nil {
			return e
		}
		a, e := heldRun(r, stepID, run)
		if e != nil {
			return e
		}
		id = a.ID
		if brief == nil {
			return mission.ErrNoWrite
		}
		a.ArtifactHash = ""
		if e := s.writeBriefing(*r, a, brief.text); e != nil {
			return e
		}
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "briefing-recorded", At: mission.Now(), Summary: a.Artifact})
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
	if r, e = s.finish(h, id, true, note); e != nil || r.State.Status != mission.StatusRetrying {
		return r, e
	}
	if _, e = s.nextSortie(h); e != nil {
		return r, e
	}
	return s.load(h)
}
