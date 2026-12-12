package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

func stepBranch(r mission.Record, step string) string {
	return r.State.Runtime.Branch + "-" + step
}

func managedStep(r mission.Record, a mission.Attempt) bool {
	return r.Mission.Kind == "implementation" && r.State.Runtime != nil && r.State.Steps[a.Step].Base != "" && a.Branch == stepBranch(r, a.Step)
}

func (s *App) prepareStepBranch(r *mission.Record, a *mission.Attempt, step string) error {
	b := r.State.Runtime
	if r.Mission.Kind != "implementation" || b == nil {
		return nil
	}
	ss := r.State.Steps[step]
	branch := stepBranch(*r, step)
	cwd := b.Cwd + "-" + step
	if suffix := strings.TrimPrefix(b.Branch, mission.MissionBranch(r.Mission.Slug)); strings.HasPrefix(suffix, "-sortie-") {
		cwd = b.Cwd + suffix + "-" + step
	}
	if ss.Base != "" {
		if old, err := mission.FindAttempt(&r.State, ss.Attempt); err == nil {
			cwd = old.Cwd
		}
	}
	if b.Machine != s.Catalog.Machine() || a.Cwd != b.Cwd && a.Cwd != cwd {
		return mission.Problem("worktree_mismatch", "expected a worktree for %s on %s", branch, b.Machine)
	}
	if ss.Base == "" {
		base, err := s.Catalog.Ref(b.Cwd, b.Branch)
		if err != nil {
			return err
		}
		if err = s.Worktrees.AddStep(b.Cwd, cwd, branch, base); err != nil {
			return err
		}
		ss.Base = base
		r.State.Steps[step] = ss
	} else if err := s.Worktrees.Ensure(b.Cwd, cwd, branch); err != nil {
		return err
	}
	a.Cwd, a.Branch = cwd, branch
	_, err := s.stepTip(*r, *a)
	return err
}

func (s *App) stepTip(r mission.Record, a mission.Attempt) (string, error) {
	b := r.State.Runtime
	if b.Machine != s.Catalog.Machine() {
		return "", mission.Problem("worktree_mismatch", "step work must use the worktree on %s", b.Machine)
	}
	common, e := s.Catalog.Common(a.Cwd)
	if e != nil || common != b.Common {
		return "", mission.Problem("wrong_repository", "mission worktree %s no longer belongs to its bound repository", a.Cwd)
	}
	if actual, e := s.Catalog.Branch(a.Cwd); e != nil || actual != a.Branch {
		return "", mission.Problem("worktree_mismatch", "expected step branch %s in %s", a.Branch, a.Cwd)
	}
	return s.Catalog.Ref(a.Cwd, a.Branch)
}

func (s *App) mergedChecks(r mission.Record, step, cwd string) error {
	seen := map[string]bool{}
	for _, st := range r.Mission.Steps {
		if st.ID != step && !mission.Merged(r.Mission, r.State, st.ID) {
			continue
		}
		a, err := mission.FindAttempt(&r.State, r.State.Steps[st.ID].Attempt)
		if err != nil {
			return err
		}
		candidate := *a
		candidate.Cwd, candidate.Branch = cwd, ""
		st = attemptDefinition(r, *a)
		var run mission.Verification
		for _, check := range mission.StepChecks(st) {
			name, _ := mission.Advisory(check)
			if _, _, pure := mission.PureCheck(name, mission.Snapshot{}); !pure {
				if seen[check] {
					continue
				}
				seen[check] = true
			}
			run.Results = append(run.Results, mission.CheckResult{Check: check, Verdict: "not_run"})
		}
		s.executeChecks(st, cwd, s.subject(r, candidate, st), &run)
		for _, result := range run.Results {
			if _, advisory := mission.Advisory(result.Check); !advisory && mission.Blocks(result.Verdict) {
				return mission.Problem("merged_checks_failed", "%s merged check %s: %s", st.ID, result.Check, result.Summary)
			}
		}
	}
	return nil
}

func (s *App) mergeStep(r mission.Record, a mission.Attempt) error {
	if !managedStep(r, a) {
		return nil
	}
	tip, e := s.stepTip(r, a)
	if e != nil {
		return e
	}
	if e = requireCommitted(r, a.Cwd); e != nil {
		return e
	}
	path, e := s.Repo.Path(r.Mission.Repo, r.Mission.Slug, a.Artifact)
	if e != nil {
		return e
	}
	data, e := platform.BoundedFile(path, artifactLimit)
	if e != nil {
		return e
	}
	if mission.Digest(data) != a.ArtifactHash || !s.verified(r, a) {
		return mission.Problem("evidence_changed", "checked evidence or step commit changed before merging %s", a.Step)
	}
	brief := parseBriefing(string(data))
	message := fmt.Sprintf("%s\n\nChecks\n%s\n\nEvidence\n%s", brief.sections["summary"], brief.sections["checks"], brief.sections["evidence"])
	if extra := brief.sections["additional evidence"]; extra != "" {
		message += "\n" + extra
	}
	return s.Worktrees.MergeStep(a.Cwd, a.Branch, r.State.Runtime.Branch, r.State.Steps[a.Step].Base, tip, attemptDefinition(r, a).Title, strings.TrimSpace(message), func(cwd string) error {
		root, err := filepath.EvalSymlinks(cwd)
		if err != nil {
			return err
		}
		return s.mergedChecks(r, a.Step, root)
	})
}

func mergeRefused(r *mission.Record, a *mission.Attempt, err error) bool {
	p, ok := err.(*mission.DomainError)
	if !ok || p.Code != "merge_conflict" && p.Code != "merged_checks_failed" {
		return false
	}
	ss := r.State.Steps[a.Step]
	ss.Status, ss.MergeError = "needs_changes", p.Message
	r.State.Steps[a.Step] = ss
	a.Events = append(a.Events, mission.Event{ID: mission.UID("event-"), Type: "merge-refused", At: mission.Now(), Summary: p.Message})
	return true
}

func (s *App) abandonStep(r mission.Record) error {
	for id, ss := range r.State.Steps {
		if ss.Base == "" || mission.Merged(r.Mission, r.State, id) {
			continue
		}
		a, e := mission.FindAttempt(&r.State, ss.Attempt)
		if e != nil || !managedStep(r, *a) {
			continue
		}
		if _, e = s.stepTip(r, *a); e != nil {
			return e
		}
		if e = s.Worktrees.ResetStep(a.Cwd, a.Branch, ss.Base); e != nil {
			return e
		}
		if e = s.Worktrees.RemoveStep(r.State.Runtime.Cwd, a.Cwd, a.Branch); e != nil {
			return e
		}
	}
	return nil
}
