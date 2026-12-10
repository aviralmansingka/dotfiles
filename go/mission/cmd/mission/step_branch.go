package main

import (
	"fmt"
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
	if b.Machine != s.Catalog.Machine() || a.Cwd != b.Cwd {
		return mission.Problem("worktree_mismatch", "step work must use the mission worktree %s on %s", b.Cwd, b.Machine)
	}
	actual, e := s.Catalog.Branch(a.Cwd)
	if e != nil {
		return e
	}
	ss := r.State.Steps[step]
	want := stepBranch(*r, step)
	if ss.Base == "" {
		if actual != b.Branch {
			return mission.Problem("worktree_mismatch", "expected mission branch %s before cutting %s; found %s", b.Branch, want, actual)
		}
		base, e := s.Catalog.Ref(a.Cwd, b.Branch)
		if e != nil {
			return e
		}
		if e = s.Worktrees.Cut(a.Cwd, want, base); e != nil {
			return e
		}
		ss.Base = base
		r.State.Steps[step] = ss
	} else if actual != want {
		return mission.Problem("worktree_mismatch", "expected step branch %s; found %s", want, actual)
	}
	a.Branch = want
	return nil
}

func (s *App) stepTip(r mission.Record, a mission.Attempt) (string, error) {
	b := r.State.Runtime
	if b.Machine != s.Catalog.Machine() || a.Cwd != b.Cwd {
		return "", mission.Problem("worktree_mismatch", "step work must use the mission worktree %s on %s", b.Cwd, b.Machine)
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
	return s.Worktrees.SquashStep(a.Cwd, a.Branch, r.State.Runtime.Branch, r.State.Steps[a.Step].Base, tip, attemptDefinition(r, a).Title, strings.TrimSpace(message))
}

func (s *App) abandonStep(r mission.Record) error {
	if r.State.Runtime == nil || r.State.Current == "" {
		return nil
	}
	ss := r.State.Steps[r.State.Current]
	a, e := mission.FindAttempt(&r.State, ss.Attempt)
	if e != nil || !managedStep(r, *a) || mission.Merged(r.Mission, r.State, a.Step) {
		return nil
	}
	if _, e = s.stepTip(r, *a); e != nil {
		return e
	}
	if e = s.Worktrees.ResetStep(a.Cwd, a.Branch, ss.Base); e != nil {
		return e
	}
	if e = s.Worktrees.Switch(a.Cwd, r.State.Runtime.Branch); e != nil {
		return e
	}
	return s.Worktrees.DeleteBranch(a.Cwd, a.Branch)
}
