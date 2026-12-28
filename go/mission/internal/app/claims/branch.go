package claims

import (
	"fmt"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/git"
)

func stepBranch(r mission.Record, step string) string {
	return r.State.Runtime.Branch + "-" + step
}

func ManagedStep(r mission.Record, a mission.Attempt) bool {
	return r.Mission.Kind == "implementation" && r.State.Runtime != nil && r.State.Steps[a.Step].Base != "" && a.Branch == stepBranch(r, a.Step)
}

func stepDir(r mission.Record, step string) string {
	return r.State.Runtime.Cwd + strings.TrimPrefix(stepBranch(r, step), mission.MissionBranch(r.Mission.Slug))
}

func (s *Worktree) CutStep(r *mission.Record, a *mission.Attempt) error {
	b := r.State.Runtime
	if r.Mission.Kind != "implementation" || b == nil {
		return nil
	}
	want, base := stepBranch(*r, a.Step), r.State.Steps[a.Step].Base
	if r.Mission.Branching() && a.Execution != "pi" && b.Machine == s.Host.Machine() {
		dir := stepDir(*r, a.Step)
		from := ""
		if base == "" {
			tip, e := s.Refs.Ref(b.Cwd, b.Branch)
			if e != nil {
				return e
			}
			from = tip
		}
		tip, e := s.Worktrees.StepTree(b.Cwd, dir, want, from)
		if e != nil {
			return e
		}
		if base == "" {
			r.State.CutStepBranch(a.Step, tip)
		}
		a.Cwd, a.Branch = dir, want
		return nil
	}
	if b.Machine != s.Host.Machine() || a.Cwd != b.Cwd {
		return mission.Problem("worktree_mismatch", "step work must use the mission worktree %s on %s", b.Cwd, b.Machine)
	}
	actual, e := s.Checkouts.Branch(a.Cwd)
	if e != nil {
		return e
	}
	if base == "" {
		if actual != b.Branch && !justCut(s.Refs, a.Cwd, actual, want, b.Branch) {
			return mission.Problem("worktree_mismatch", "expected mission branch %s before cutting %s; found %s", b.Branch, want, actual)
		}
		base, e := s.Refs.Ref(a.Cwd, b.Branch)
		if e != nil {
			return e
		}
		if actual != want {
			if e = s.Branches.Cut(a.Cwd, want, base); e != nil {
				return e
			}
		}
		r.State.CutStepBranch(a.Step, base)
	} else if actual != want {
		return mission.Problem("worktree_mismatch", "expected step branch %s; found %s", want, actual)
	}
	a.Branch = want
	return nil
}

func justCut(refs git.Refs, cwd, actual, want, from string) bool {
	cut, e := refs.Ref(cwd, want)
	base, be := refs.Ref(cwd, from)
	return actual == want && e == nil && be == nil && cut == base
}

func (s *Worktree) Tip(r mission.Record, a mission.Attempt) (string, error) {
	b := r.State.Runtime
	if b.Machine != s.Host.Machine() || a.Cwd != b.Cwd && a.Cwd != stepDir(r, a.Step) {
		return "", mission.Problem("worktree_mismatch", "step work must use the mission worktree %s on %s", b.Cwd, b.Machine)
	}
	common, e := s.Checkouts.Common(a.Cwd)
	if e != nil || common != b.Common {
		return "", mission.Problem("wrong_repository", "mission worktree %s no longer belongs to its bound repository", a.Cwd)
	}
	if actual, e := s.Checkouts.Branch(a.Cwd); e != nil || actual != a.Branch {
		return "", mission.Problem("worktree_mismatch", "expected step branch %s in %s", a.Branch, a.Cwd)
	}
	return s.Refs.Ref(a.Cwd, a.Branch)
}

func (s *Worktree) Sync(r mission.Record, a mission.Attempt) (bool, error) {
	if !r.Mission.Branching() || !ManagedStep(r, a) {
		return false, nil
	}
	if _, e := s.Tip(r, a); e != nil {
		return false, e
	}
	if e := s.RequireCommitted(r, a.Cwd); e != nil {
		return false, e
	}
	moved, e := s.Branches.MergeInto(a.Cwd, r.State.Runtime.Branch)
	if de, ok := e.(*mission.DomainError); ok && de.Code == "merge_conflict" {
		if mission.Active(a) {
			return false, mission.Problem(de.Code, "%s cannot merge yet: %s. The claim is kept. Merge it in the step's worktree, resolve the conflict, commit, then complete again:\n  git -C %s merge %s", a.Step, de.Message, a.Cwd, r.State.Runtime.Branch)
		}
		return false, mission.Problem(de.Code, "%s cannot merge: %s. Start it again from the current mission branch with:\n  mission retry %s %s --note \"%s\"", a.Step, de.Message, r.Handle, a.Step, de.Message)
	}
	return moved, e
}

func (s *Worktree) Squash(r mission.Record, a mission.Attempt, tip, message string) error {
	base := r.State.Runtime.PullRequestBase()
	return s.Branches.SquashStep(a.Cwd, a.Branch, r.State.Runtime.Branch, r.State.Steps[a.Step].Base, tip, r.AttemptDefinition(a).Title, message, "refs/remotes/origin/"+base, "refs/heads/"+base)
}

func Retire(b Branches, r mission.Record, a mission.Attempt) error {
	if !ManagedStep(r, a) {
		return nil
	}
	into := r.State.Runtime.Branch
	if a.Cwd != r.State.Runtime.Cwd {
		into = ""
	}
	return b.RetireStep(a.Cwd, a.Branch, into)
}

func (s *Worktree) Abandon(r mission.Record) error {
	if r.State.Runtime == nil {
		return nil
	}
	for _, st := range r.Mission.Steps {
		ss := r.State.Steps[st.ID]
		a, e := mission.FindAttempt(&r.State, ss.Attempt)
		if e != nil || !ManagedStep(r, *a) || mission.Merged(r.Mission, r.State, st.ID) {
			continue
		}
		if _, e = s.Refs.Ref(r.State.Runtime.Cwd, a.Branch); e != nil && a.Cwd != r.State.Runtime.Cwd {
			continue
		}
		if _, e = s.Tip(r, *a); e != nil {
			return e
		}
		if e = s.Branches.ResetStep(a.Cwd, a.Branch, ss.Base); e != nil {
			return e
		}
		if e = Retire(s.Branches, r, *a); e != nil {
			return e
		}
	}
	return nil
}

func (s *Worktree) ResetStep(r mission.Record, a mission.Attempt) (string, error) {
	base := r.State.Steps[a.Step].Base
	if _, e := s.Tip(r, a); e != nil {
		return "", e
	}
	if r.Mission.Branching() {
		tip, e := s.Refs.Ref(a.Cwd, r.State.Runtime.Branch)
		if e != nil {
			return "", e
		}
		base = tip
	}
	return base, s.Branches.ResetStep(a.Cwd, a.Branch, base)
}

// RequireCommitted refuses to complete an implementation step while its
// checkout has uncommitted changes: the checks would pass on work that no
// commit holds, and the branch would not carry the step. A cwd that is not a
// git checkout has nothing to commit.
func (s *Worktree) RequireCommitted(r mission.Record, cwd string) error {
	if r.Mission.Kind != "implementation" || cwd == "" {
		return nil
	}
	out, e := s.Changes.Uncommitted(cwd)
	if e != nil {
		if r.State.Runtime != nil {
			return mission.Problem("git_error", "cannot check for uncommitted changes in %s: %v", cwd, e)
		}
		return nil
	}
	if strings.TrimSpace(out) == "" {
		return nil
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) > 10 {
		lines = append(lines[:10], fmt.Sprintf("… and %d more", len(lines)-10))
	}
	return mission.Problem("uncommitted_changes", "%s has uncommitted changes; commit them on the step branch, then complete again:\n%s", cwd, strings.Join(lines, "\n"))
}

func (s *Worktree) CommitsSince(cwd, since string) string {
	if cwd == "" || since == "" {
		return ""
	}
	out, e := s.Changes.CommitsSince(cwd, since)
	if e != nil {
		return ""
	}
	return strings.TrimSpace(out)
}
