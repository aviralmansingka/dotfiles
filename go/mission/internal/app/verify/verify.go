package verify

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
)

type Sorties interface {
	NextSortie(h string) error
}

type Shipper interface {
	Lands(mission.Record) bool
	Shipped(mission.Record) mission.Record
}

type Verifier struct {
	Ledger    *ledger.Ledger
	Claims    *claims.Claims
	Reports   *claims.Reports
	Worktree  *claims.Worktree
	Checks    mission.Checker
	Checkouts git.Checkouts
	Refs      git.Refs
	Files     artifacts.Files
	Repos     missions.Registry
	Identity  git.Identity
	Sorties   Sorties
	Shipper   Shipper
}

func (s *Verifier) Verify(h, id string) (mission.Record, error) {
	var current mission.Record
	var attempt mission.Attempt
	var st mission.Step
	var before mission.Snapshot
	var run mission.Verification
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := r.State.HeldRun(id)
		if e != nil {
			return e
		}
		if r.DefinitionHash != a.SpecHash {
			return mission.Problem("brief_changed", "mission changed since this attempt started")
		}
		st = r.AttemptDefinition(*a)
		if e := checkoutPresent(r.Handle, *a, st); e != nil {
			return e
		}
		before = s.Subject(*r, *a, st)
		run = mission.NewVerification(checkRunner(), st, before.Hash)
		a.BeginVerification(run)
		attempt = *a
		current = *r
		return nil
	})
	if e != nil {
		return current, e
	}
	logs := run.Execute(s.Checks, attempt.Cwd, before)
	after := s.Subject(current, attempt, st)
	return s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := r.State.HeldRun(id)
		if e != nil {
			return e
		}
		if a.Verifying != run.ID {
			return mission.Problem("stale_attempt", "a newer check run replaced this one")
		}
		return s.recordVerification(r, a, st, &run, before, after, logs)
	})
}

func (s *Verifier) recordVerification(r *mission.Record, a *mission.Attempt, st mission.Step, run *mission.Verification, before, after mission.Snapshot, logs [][]byte) error {
	if after.Hash != before.Hash || after.ArtifactHash != before.ArtifactHash {
		run.InputChanged()
	} else if a.Briefing && before.ArtifactErr == nil {
		text := ledger.ParseBriefing(string(before.Artifact)).Text + checkBriefing(*run, logs)
		if e := s.writeBriefing(*r, *a, text); e != nil {
			return e
		}
		before.ArtifactHash = mission.Digest([]byte(text))
		a.ArtifactWritten(before.ArtifactHash)
	}
	for i := range run.Results {
		res := &run.Results[i]
		rel := filepath.ToSlash(filepath.Join("artifacts", fmt.Sprintf("%03d", a.Sequence), "checks", run.ID, checkLogName(res.Check)))
		p, e := s.Files.Path(r.Mission.Repo, r.Mission.Slug, rel)
		if e != nil {
			return e
		}
		b := []byte(fmt.Sprintf("check: %s\nversion: %s\nverdict: %s\nsubject: %s\nrunner: %s\nsummary: %s\n\n", res.Check, res.Version, res.Verdict, run.SubjectHash, run.Runner, res.Summary))
		b = append(b, logs[i]...)
		if e = s.Files.Write(p, b); e != nil {
			return e
		}
		evidence := []mission.Evidence{{Path: rel, Hash: mission.Digest(b)}}
		if before.ArtifactErr == nil {
			evidence = append(evidence, mission.Evidence{Path: a.Artifact, Hash: before.ArtifactHash})
		}
		res.Attest(evidence...)
	}
	a.EndVerification(run)
	return nil
}

func checkRunner() string {
	host, _ := os.Hostname()
	return "mission/checks@" + host
}

const maxCheckLogName = 200

func checkLogName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	safe := b.String()
	if len(safe) > maxCheckLogName {
		safe = safe[:maxCheckLogName]
	}
	if safe != name {
		return safe + "-" + strings.TrimPrefix(mission.Digest([]byte(name)), "sha256:")[:8] + ".log"
	}
	return safe + ".log"
}

func checkoutPresent(h string, a mission.Attempt, st mission.Step) error {
	for _, name := range mission.StepChecks(st) {
		inner, _ := mission.Advisory(name)
		if _, _, pure := mission.PureCheck(inner, mission.Snapshot{}); pure {
			continue
		}
		if _, e := os.Stat(a.Cwd); e != nil {
			return mission.Problem("missing_checkout", "checks run in %s, which does not exist on this host; run them in a checkout with:\n  mission complete %s %s --cwd DIR", a.Cwd, h, a.Step)
		}
		return nil
	}
	return nil
}

func (s *Verifier) CheckRun(h, id string) (any, error) {
	r, e := s.Verify(h, id)
	if e != nil {
		return nil, e
	}
	attempt, _ := mission.FindAttempt(&r.State, id)
	last := attempt.Verifications[len(attempt.Verifications)-1]
	passed := mission.AllPassed(last, r.AttemptDefinition(*attempt))
	v := map[string]any{"handle": h, "attempt": id, "passed": passed, "verification": last}
	if !passed {
		return v, mission.Problem("checks_failed", "required checks did not pass: %s", mission.VerificationSummary(last))
	}
	return v, nil
}

func (s *Verifier) Refresh(h, checkpoint string) (bool, error) {
	r, e := s.Ledger.Load(h)
	if e != nil {
		return false, e
	}
	id, e := ledger.ReviewTarget(r, checkpoint)
	if e != nil {
		return false, nil
	}
	a, e := mission.FindAttempt(&r.State, r.State.Checkpoints[id].Attempt)
	if e != nil || !s.Verified(r, *a) {
		return false, nil
	}
	moved, e := s.Worktree.Sync(r, *a)
	if e != nil || !moved {
		return moved, e
	}
	_, e = s.reopen(h, id, "the mission branch moved since the checks ran")
	return true, e
}

func (s *Verifier) reopen(h, id, note string) (mission.Record, error) {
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
	_, e := s.Ledger.Update(h, func(r *mission.Record) error {
		t, e := ledger.ReviewTarget(*r, id)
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
		before = s.Subject(*r, *a, st)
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
	after := s.Subject(current, attempt, st)
	var failed error
	rec, e := s.Ledger.Update(h, func(r *mission.Record) error {
		a, e := mission.FindAttempt(&r.State, attempt.ID)
		if e != nil {
			return e
		}
		if a.Verifying != run.ID {
			return mission.Problem("stale_attempt", "verification no longer owns this attempt")
		}
		if e = s.recordVerification(r, a, st, &run, before, after, logs); e != nil {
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
