package missions

import (
	"fmt"
	"os"
	"slices"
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
	if !ok || cs.Status != mission.CheckpointPending {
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
		line := mission.AcceptCommand(r.Handle, pr.ID, "")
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

func (s *App) DefaultActor() string {
	if out, e := s.Identity.UserName(); e == nil {
		if v := strings.TrimSpace(out); v != "" {
			return v
		}
	}
	return strings.TrimSpace(os.Getenv("USER"))
}

type decisionRequest struct {
	Handle   string
	ID       string
	Decision mission.Ruling
	Note     string
	Actor    string
	Revision int
}

type decisionOutcome struct {
	Record  mission.Record
	Already bool
}

func requirementMessage(h, id string, missing []string) string {
	return fmt.Sprintf("decision needs %s; --actor defaults to git user.name. Run:\n  %s",
		strings.Join(missing, " and "), mission.AcceptCommand(h, id, ""))
}

func reviewTarget(r mission.Record, given string) (string, error) {
	ids := r.State.PendingReviews()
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
			b.WriteString("  " + mission.AcceptCommand(r.Handle, id, "") + "\n")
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
	out, e := s.decide(decisionRequest{Handle: h, ID: id, Decision: mission.RulingAccept, Note: note, Actor: actor})
	if e != nil {
		return nil, e
	}
	return DecisionView{RecordView: View(out.Record), AlreadyDecided: out.Already}, nil
}

func (s *App) decide(req decisionRequest) (decisionOutcome, error) {
	var out decisionOutcome
	if req.Decision != mission.RulingAccept && req.Decision != mission.RulingRevise {
		return out, mission.Problem("invalid_decision", "decision must be accept or revise")
	}
	rec, e := s.Update(req.Handle, func(r *mission.Record) error {
		id, e := reviewTarget(*r, req.ID)
		if e != nil {
			id = req.ID
			if id == "" {
				id = r.State.Pending
			}
			actor := strings.TrimSpace(req.Actor)
			if actor == "" {
				actor = s.DefaultActor()
			}
			if id != "" && r.State.Decided(id, req.Decision, actor, strings.TrimSpace(req.Note)) {
				out = decisionOutcome{Already: true}
				return mission.ErrNoWrite
			}
			return e
		}
		if e := r.RequireOpen(); e != nil {
			return e
		}
		note, actor := strings.TrimSpace(req.Note), strings.TrimSpace(req.Actor)
		if actor == "" {
			actor = s.DefaultActor()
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
			return mission.Problem(code, "%s", requirementMessage(req.Handle, id, missing))
		}
		cs := r.State.Checkpoints[id]
		if cs.Status != mission.CheckpointPending {
			if r.State.Decided(id, req.Decision, actor, note) {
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
		p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, cs.Evidence)
		if e != nil {
			return e
		}
		b, e := BoundedFile(p, 16<<20)
		if e != nil || mission.Digest(b) != cs.Hash {
			return mission.Problem("evidence_changed", "the reviewed evidence changed; run checks again before:\n  mission accept %s %s --note \"Reviewed the new evidence\"", r.Handle, id)
		}
		if req.Decision == mission.RulingAccept {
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
		return r.Decide(id, req.Decision, actor, note)
	})
	if e != nil {
		return out, e
	}
	out.Record = rec
	return out, nil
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
	var run mission.Verification
	_, e := s.Update(h, func(r *mission.Record) error {
		t, e := reviewTarget(*r, id)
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
		st = r.AttemptDefinition(*a)
		before = s.subject(*r, *a, st)
		if before.ArtifactErr != nil {
			return mission.Problem("review_evidence_missing", "read the reviewed evidence %s: %v", cs.Evidence, before.ArtifactErr)
		}
		run = mission.NewVerification(checkRunner(), st, before.Hash)
		a.BeginVerification(run)
		a.Note("Review " + target + " reopened: " + note)
		attempt = *a
		current = *r
		return nil
	})
	if e != nil {
		return current, e
	}
	logs := run.Execute(s.Checks, attempt.Cwd, before)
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
			hash := before.ArtifactHash
			if a.Briefing {
				hash = a.ArtifactHash
			}
			r.State.RefreshEvidence(target, hash)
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
