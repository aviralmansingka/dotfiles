package claims

import (
	"fmt"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

func stepBranch(r mission.Record, step string) string {
	return r.State.Runtime.Branch + "-" + step
}

func ManagedStep(r mission.Record, a mission.Attempt) bool {
	return r.Mission.Kind == "implementation" && r.State.Runtime != nil && r.State.Steps[a.Step].Base != "" && a.Branch == stepBranch(r, a.Step)
}

func (s *Worktree) CutStep(r *mission.Record, a mission.Attempt, step string) (string, error) {
	b := r.State.Runtime
	if r.Mission.Kind != "implementation" || b == nil {
		return a.Branch, nil
	}
	if b.Machine != s.Host.Machine() || a.Cwd != b.Cwd {
		return "", mission.Problem("worktree_mismatch", "step work must use the mission worktree %s on %s", b.Cwd, b.Machine)
	}
	actual, e := s.Checkouts.Branch(a.Cwd)
	if e != nil {
		return "", e
	}
	want := stepBranch(*r, step)
	if r.State.Steps[step].Base == "" {
		if actual != b.Branch && !s.justCut(a.Cwd, actual, want, b.Branch) {
			return "", mission.Problem("worktree_mismatch", "expected mission branch %s before cutting %s; found %s", b.Branch, want, actual)
		}
		base, e := s.Refs.Ref(a.Cwd, b.Branch)
		if e != nil {
			return "", e
		}
		if actual != want {
			if e = s.Branches.Cut(a.Cwd, want, base); e != nil {
				return "", e
			}
		}
		r.State.CutStepBranch(step, base)
	} else if actual != want {
		return "", mission.Problem("worktree_mismatch", "expected step branch %s; found %s", want, actual)
	}
	return want, nil
}

func (s *Worktree) justCut(cwd, actual, want, from string) bool {
	cut, e := s.Refs.Ref(cwd, want)
	base, be := s.Refs.Ref(cwd, from)
	return actual == want && e == nil && be == nil && cut == base
}

func (s *Worktree) Tip(r mission.Record, a mission.Attempt) (string, error) {
	b := r.State.Runtime
	if b.Machine != s.Host.Machine() || a.Cwd != b.Cwd {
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

func (s *Worktree) Squash(r mission.Record, a mission.Attempt, tip, message string) error {
	return s.Branches.SquashStep(a.Cwd, a.Branch, r.State.Runtime.Branch, r.State.Steps[a.Step].Base, tip, r.AttemptDefinition(a).Title, message)
}

func (s *Worktree) Abandon(r mission.Record) error {
	if r.State.Runtime == nil || r.State.Current == "" {
		return nil
	}
	ss := r.State.Steps[r.State.Current]
	a, e := mission.FindAttempt(&r.State, ss.Attempt)
	if e != nil || !ManagedStep(r, *a) || mission.Merged(r.Mission, r.State, a.Step) {
		return nil
	}
	if _, e = s.Tip(r, *a); e != nil {
		return e
	}
	if e = s.Branches.ResetStep(a.Cwd, a.Branch, ss.Base); e != nil {
		return e
	}
	if e = s.Branches.Switch(a.Cwd, r.State.Runtime.Branch); e != nil {
		return e
	}
	return s.Branches.DeleteBranch(a.Cwd, a.Branch)
}

func (s *Worktree) ResetStep(r mission.Record, a mission.Attempt) error {
	if _, e := s.Tip(r, a); e != nil {
		return e
	}
	return s.Branches.ResetStep(a.Cwd, a.Branch, r.State.Steps[a.Step].Base)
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
