package missions

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

type PendingReview struct {
	ID       string `json:"id"`
	Question string `json:"question"`
	Evidence string `json:"evidence"`
}

type RecordView struct {
	mission.Record
	Revision      int            `json:"revision"`
	PendingReview *PendingReview `json:"pending_review"`
	NextCommand   *string        `json:"next_command"`
	PendingAsks   int            `json:"pending_asks"`
}

type DecisionView struct {
	RecordView
	AlreadyDecided bool `json:"already_decided,omitempty"`
}

func reviewOf(r mission.Record) *PendingReview {
	if r.State.Pending == "" {
		return nil
	}
	cs, ok := r.State.Checkpoints[r.State.Pending]
	if !ok || cs.Status != "pending" {
		return nil
	}
	pr := &PendingReview{ID: r.State.Pending, Evidence: cs.Evidence}
	for _, c := range r.Mission.Checkpoints {
		if c.ID == r.State.Pending {
			pr.Question = c.Question
			break
		}
	}
	return pr
}

func nextCommand(r mission.Record) *string {
	if pr := reviewOf(r); pr != nil {
		line := decisionLine(r.Handle, pr.ID, "accept", "")
		return &line
	}
	return nil
}

func View(r mission.Record) RecordView {
	return RecordView{Record: r, Revision: r.State.Revision, PendingReview: reviewOf(r), NextCommand: nextCommand(r)}
}

func (s *App) ListViews() ([]RecordView, error) {
	recs, e := s.list()
	if e != nil {
		return nil, e
	}
	out := make([]RecordView, 0, len(recs))
	for _, r := range recs {
		v := View(r)
		v.PendingAsks = s.AskCount(r)
		out = append(out, v)
	}
	return out, nil
}

func decisionLine(h, id, decision, note string) string {
	if decision == "" {
		decision = "accept"
	}
	if id == "" {
		id = "<review-id>"
	}
	if strings.TrimSpace(note) == "" {
		note = "Reviewed the evidence"
	}
	return fmt.Sprintf("mission accept %s %s --note %q", h, id, note)
}

func DefaultActor() string {
	if out, e := exec.Command("git", "config", "--get", "user.name").Output(); e == nil {
		if v := strings.TrimSpace(string(out)); v != "" {
			return v
		}
	}
	return strings.TrimSpace(os.Getenv("USER"))
}

type decisionRequest struct {
	Handle   string
	ID       string
	Decision string
	Note     string
	Actor    string
	Revision int
}

type decisionOutcome struct {
	Record  mission.Record
	Already bool
}

func requirementMessage(h, id, decision string, missing []string) string {
	return fmt.Sprintf("decision needs %s; --actor defaults to git user.name. Run:\n  %s",
		strings.Join(missing, " and "), decisionLine(h, id, decision, ""))
}

func PendingReviews(r mission.Record) []string {
	ids := []string{}
	for id, cs := range r.State.Checkpoints {
		if cs.Status == "pending" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func reviewTarget(r mission.Record, given string, decision string) (string, error) {
	ids := PendingReviews(r)
	pending := r.State.Pending
	if given != "" {
		for _, id := range ids {
			if id == given {
				return given, nil
			}
		}
		return "", mission.Problem("review_not_pending", "%s is not pending; inspect the mission with:\n  mission steps %s", given, r.Handle)
	}
	switch {
	case len(ids) == 1:
		return ids[0], nil
	case len(ids) > 1:
		var b strings.Builder
		b.WriteString("several reviews are pending; name one. Decide with:\n")
		for _, id := range ids {
			b.WriteString("  " + decisionLine(r.Handle, id, decision, "") + "\n")
		}
		return "", mission.Problem("review_ambiguous", "%s", strings.TrimRight(b.String(), "\n"))
	}
	pr := ""
	if pending != "" {
		pr = " " + pending
	}
	return "", mission.Problem("review_not_pending", "no review is pending%s; inspect the mission with:\n  mission steps %s", pr, r.Handle)
}

func (s *App) Accept(h, id, note, actor string) (any, error) {
	out, e := s.decide(decisionRequest{Handle: h, ID: id, Decision: "accept", Note: note, Actor: actor})
	if e != nil {
		return nil, e
	}
	return DecisionView{RecordView: View(out.Record), AlreadyDecided: out.Already}, nil
}

func (s *App) decide(req decisionRequest) (decisionOutcome, error) {
	var out decisionOutcome
	if req.Decision != "accept" && req.Decision != "revise" {
		return out, mission.Problem("invalid_decision", "decision must be accept or revise")
	}
	rec, e := s.Update(req.Handle, func(r *mission.Record) error {
		id, e := reviewTarget(*r, req.ID, req.Decision)
		if e != nil {
			id = req.ID
			if id == "" {
				id = r.State.Pending
			}
			actor := strings.TrimSpace(req.Actor)
			if actor == "" {
				actor = DefaultActor()
			}
			if id != "" && decidedAlready(*r, id, req.Decision, actor, strings.TrimSpace(req.Note)) {
				out = decisionOutcome{Already: true}
				return mission.ErrNoWrite
			}
			return e
		}
		if e := requireOpen(*r); e != nil {
			return e
		}
		note, actor := strings.TrimSpace(req.Note), strings.TrimSpace(req.Actor)
		if actor == "" {
			actor = DefaultActor()
		}
		var missing []string
		if note == "" {
			missing = append(missing, "--note TEXT")
		}
		if actor == "" {
			missing = append(missing, "--actor NAME")
		}
		if len(missing) > 0 {
			code := "actor_required"
			if note == "" {
				code = "note_required"
			}
			return mission.Problem(code, "%s", requirementMessage(req.Handle, id, req.Decision, missing))
		}
		cs := r.State.Checkpoints[id]
		if cs.Status != "pending" {
			if decidedAlready(*r, id, req.Decision, actor, note) {
				out = decisionOutcome{Already: true}
				return mission.ErrNoWrite
			}
			return mission.Problem("review_not_pending", "review %s is no longer pending; inspect the mission with:\n  mission steps %s", id, r.Handle)
		}
		if req.Revision > 0 && r.State.Revision != req.Revision {
			return mission.Problem("revision_conflict", "expected revision %d, current %d", req.Revision, r.State.Revision)
		}
		if r.DefinitionHash != r.State.SpecHash {
			return mission.Problem("brief_changed", "the mission brief changed after the review opened; inspect it with:\n  mission steps %s", r.Handle)
		}
		p, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, cs.Evidence)
		if e != nil {
			return e
		}
		b, e := BoundedFile(p, 16<<20)
		if e != nil || mission.Digest(b) != cs.Hash {
			return mission.Problem("evidence_changed", "the reviewed evidence changed; run checks again before:\n  mission accept %s %s --note \"Reviewed the new evidence\"", r.Handle, id)
		}
		if req.Decision == "accept" {
			a, e := mission.FindAttempt(&r.State, cs.Attempt)
			if e != nil || len(a.Verifications) == 0 {
				return mission.Problem("evidence_changed", "checkpoint %s has no checked attempt; acceptance requires checked evidence", id)
			}
			if a.SpecHash != r.State.SpecHash {
				return mission.Problem("brief_changed", "the mission brief changed since the checkpoint's checks ran")
			}
			last := a.Verifications[len(a.Verifications)-1]
			if cs.Evidence != a.Artifact || !s.verified(*r, *a) || !slices.Contains(last.Results[0].Evidence, mission.Evidence{Path: cs.Evidence, Hash: cs.Hash}) {
				return mission.Problem("evidence_changed", "checked input or verification evidence changed since this result; run checks again before:\n  mission accept %s %s --note \"Reviewed the new evidence\"", r.Handle, id)
			}
			if e := s.mergeStep(*r, *a); e != nil {
				return e
			}
		}
		cs.Actor = actor
		cs.Note = note
		cs.Status = "accepted"
		r.State.Pending = ""
		r.State.Status = mission.StatusRunning
		if req.Decision == "revise" {
			cs.Status = "changes_requested"
			invalidate := false
			for _, step := range r.Mission.Steps {
				if step.ID == r.State.Current {
					invalidate = true
				}
				if invalidate {
					ss := r.State.Steps[step.ID]
					ss.Status = "pending"
					ss.Evidence = ""
					r.State.Steps[step.ID] = ss
					for _, c := range r.Mission.Checkpoints {
						if c.After == step.ID && c.ID != id {
							other := r.State.Checkpoints[c.ID]
							other.Status = "invalidated"
							r.State.Checkpoints[c.ID] = other
						}
					}
				}
			}
		}
		r.State.Decisions = append(r.State.Decisions, mission.Decision{Checkpoint: id, Decision: req.Decision, Attempt: cs.Attempt, EvidenceHash: cs.Hash, Actor: actor, Note: note, At: mission.Now()})
		r.State.Checkpoints[id] = cs
		if req.Decision == "accept" {
			if ids := PendingReviews(*r); len(ids) > 0 {
				r.State.Pending, r.State.Status = ids[0], mission.StatusWaiting
			} else if r.State.Question != "" {
				r.State.Status = mission.StatusWaiting
			} else if next, e := mission.NextStep(r.Mission, r.State); e == nil {
				r.State.Current = next.ID
			} else {
				if de, ok := e.(*mission.DomainError); ok && de.Code == "complete" {
					r.State.Status, r.State.ClosedAt, r.State.Current = mission.StatusSucceeded, mission.Now(), ""
					if n := len(r.State.Sorties); n > 0 {
						r.State.Sorties[n-1].Outcome, r.State.Sorties[n-1].Ended = mission.StatusSucceeded, r.State.ClosedAt
					}
				} else {
					return e
				}
			}
		}
		return nil
	})
	if e != nil {
		return out, e
	}
	out.Record = rec
	return out, nil
}

func decidedAlready(r mission.Record, id, decision, actor, note string) bool {
	for _, d := range r.State.Decisions {
		if d.Checkpoint == id && d.Decision == decision && d.Actor == actor && d.Note == note {
			return true
		}
	}
	return false
}

func (s *App) reopen(h, id, note string) (mission.Record, error) {
	var current mission.Record
	var attempt mission.Attempt
	var st mission.Step
	var before mission.Snapshot
	var target string
	note = strings.TrimSpace(note)
	if note == "" {
		return current, mission.Problem("note_required", "refreshing checkpoint %s on %s requires a note", platformFallbackID(id), h)
	}
	host, _ := os.Hostname()
	run := mission.Verification{ID: mission.UID("verify-"), Started: mission.Now(), Runner: "mission/checks@" + host}
	_, e := s.Update(h, func(r *mission.Record) error {
		t, e := reviewTarget(*r, id, "accept")
		if e != nil {
			return e
		}
		target = t
		cs := r.State.Checkpoints[t]
		a, e := mission.FindAttempt(&r.State, cs.Attempt)
		if e != nil {
			return e
		}
		if a.Verifying != "" {
			return mission.Problem("verification_busy", "check run %s owns this attempt; retry after it ends", a.Verifying)
		}
		st = attemptDefinition(*r, *a)
		before = s.subject(*r, *a, st)
		if before.ArtifactErr != nil {
			return mission.Problem("review_evidence_missing", "read the reviewed evidence %s: %v", cs.Evidence, before.ArtifactErr)
		}
		run.SubjectHash = before.Hash
		run.DefinitionHash = mission.DefinitionHash(st)
		for _, name := range mission.StepChecks(st) {
			run.Results = append(run.Results, mission.CheckResult{Check: name, Version: "1", Verdict: "not_run", At: run.Started, Summary: "Check has not run"})
		}
		a.Verifying = run.ID
		a.Verifications = append(a.Verifications, run)
		a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "note", At: mission.Now(),
			Summary: "Review " + target + " reopened: " + note})
		attempt = *a
		current = *r
		return nil
	})
	if e != nil {
		return current, e
	}
	logs := s.executeChecks(st, attempt.Cwd, before, &run)
	var failed error
	rec, e := s.Update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, attempt.ID)
		if e != nil {
			return e
		}
		if a.Verifying != run.ID {
			return mission.Problem("stale_attempt", "verification no longer owns this attempt")
		}
		if e = s.recordVerification(r, a, st, &run, before, logs); e != nil {
			return e
		}
		if mission.AllPassed(run, st) {
			cs := r.State.Checkpoints[target]
			cs.Hash = before.ArtifactHash
			if a.Briefing {
				cs.Hash = a.ArtifactHash
			}
			r.State.Checkpoints[target] = cs
		} else {
			failed = mission.Problem("checks_failed", "reopened review failed checks: %s", mission.VerificationSummary(run))
		}
		return nil
	})
	if e != nil {
		return current, e
	}
	return rec, failed
}

func platformFallbackID(id string) string {
	if id == "" {
		return "<review-id>"
	}
	return id
}

func revisionFlag(v string) (int, error) {
	if strings.TrimSpace(v) == "" {
		return 0, nil
	}
	n, e := strconv.Atoi(v)
	if e != nil || n < 1 {
		return 0, mission.Problem("usage", "--revision must be a positive integer")
	}
	return n, nil
}
