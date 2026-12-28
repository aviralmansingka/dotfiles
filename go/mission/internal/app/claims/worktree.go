package claims

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/artifacts"
	"mission.local/prototype/internal/ports/git"
	"mission.local/prototype/internal/ports/missions"
)

type Worktrees interface {
	CreateBranch(checkout, branch, base string) error
	MarkOwner(checkout, branch, owner string) error
	Ensure(checkout, cwd, branch string) error
	StepTree(checkout, dir, branch, base string) (tip string, err error)
}

type Branches interface {
	Cut(cwd, branch, base string) error
	ResetStep(cwd, branch, base string) error
	MergeInto(cwd, from string) (bool, error)
	SquashStep(cwd, branch, into, base, tip, title, body string, tracked ...string) error
	RetireStep(cwd, branch, into string) error
}

type Changes interface {
	CommitsSince(cwd, since string) (string, error)
	Uncommitted(cwd string) (string, error)
}

type Worktree struct {
	Ledger    *ledger.Ledger
	Repos     missions.Registry
	Checkouts git.Checkouts
	Refs      git.Refs
	Worktrees Worktrees
	Branches  Branches
	Changes   Changes
	Files     artifacts.Files
	Host      git.Host
}

func (s *Worktree) checkBinding(r mission.Record, cwd, branch string) (string, error) {
	repo, e := s.Repos.Repo(r.Mission.Repo)
	if e != nil {
		return "", e
	}
	common, e := s.Checkouts.Common(repo.Bindings[s.Host.Machine()])
	if e != nil {
		return "", e
	}
	actual, e := s.Checkouts.Common(cwd)
	if e != nil {
		return "", e
	}
	if common != actual {
		return "", mission.Problem("wrong_repository", "mission worktree must belong to the registered repository")
	}
	root, gitDir, e := s.Checkouts.Checkout(cwd)
	if e != nil {
		return "", e
	}
	if root != cwd || gitDir == common || branch == "" || branch == "main" || branch == "master" {
		return "", mission.Problem("isolated_worktree_required", "attach from the root of a non-main linked worktree")
	}
	all, e := s.Ledger.List()
	if e != nil {
		return "", e
	}
	for _, other := range all {
		if other.Handle == r.Handle {
			continue
		}
		if b := other.State.Runtime; b != nil && b.Machine == s.Host.Machine() && b.Cwd == cwd {
			return "", mission.Problem("worktree_busy", "worktree belongs to mission %s", other.Handle)
		}
		for _, a := range other.State.Attempts {
			if mission.Active(a) && a.Cwd == cwd {
				return "", mission.Problem("worktree_busy", "worktree has active attempt %s", a.ID)
			}
		}
	}
	return common, nil
}

func (s *Worktree) Workspace(h, cwd, base, root string) (mission.Record, error) {
	return s.Ledger.Update(h, func(r *mission.Record) error {
		if e := r.RequireOpen(); e != nil {
			return e
		}
		repo, e := s.Repos.Repo(r.Mission.Repo)
		if e != nil {
			return e
		}
		checkout := repo.Bindings[s.Host.Machine()]
		if checkout == "" {
			return mission.Problem("no_checkout", "register this machine's repository checkout")
		}
		if b := r.State.Runtime; b != nil {
			if b.Machine != s.Host.Machine() {
				return mission.Problem("wrong_machine", "worktree is bound on %s", b.Machine)
			}
			branch := b.Branch
			if a, e := mission.FindAttempt(&r.State, r.State.Steps[r.State.Current].Attempt); e == nil && a.Cwd == b.Cwd && ManagedStep(*r, *a) && !mission.Merged(r.Mission, r.State, a.Step) {
				branch = a.Branch
			}
			if e = s.Worktrees.Ensure(checkout, b.Cwd, branch); e != nil {
				return e
			}
			if cwd != "" {
				p, e := filepath.EvalSymlinks(cwd)
				if e != nil {
					return e
				}
				if p != b.Cwd {
					return mission.Problem("worktree_mismatch", "mission is bound to %s", b.Cwd)
				}
			}
			actual, e := s.Checkouts.Branch(b.Cwd)
			if e != nil {
				return e
			}
			if actual != branch {
				return mission.Problem("worktree_mismatch", "mission branch changed")
			}
			_, e = s.checkBinding(*r, b.Cwd, branch)
			return e
		}
		branch, baseCommit := "", ""
		if cwd == "" {
			base = cmp.Or(base, "main")
			if e = s.Refs.ValidBranch(checkout, base); e != nil {
				return e
			}
			baseCommit, e = s.Refs.Ref(checkout, base)
			if e != nil {
				return e
			}
			branch = mission.MissionBranch(r.Mission.Slug)
			if e = s.Refs.ValidBranch(checkout, branch); e != nil {
				return mission.Problem("invalid_branch", "%s is not a valid git branch name for mission slug %s", branch, r.Mission.Slug)
			}
			if root == "" {
				home, _ := os.UserHomeDir()
				root = filepath.Join(home, ".local", "share", "rex", "worktrees", r.Mission.Repo)
				legacy := filepath.Join(home, ".herdr", "worktrees", r.Mission.Repo)
				if _, e := os.Stat(legacy); e == nil {
					root = legacy
				}
			}
			root, e = filepath.Abs(root)
			if e != nil {
				return e
			}
			cwd = filepath.Join(root, "mission-"+r.Mission.Slug)
			owner := s.Files.Root() + ":" + h
			claim := false
			if _, exists := s.Refs.Ref(checkout, branch); exists == nil {
				mark, _ := s.Refs.Owner(checkout, branch)
				if mark != owner {
					state, e := s.Checkouts.State(cwd, branch)
					if e != nil {
						return e
					}
					switch state {
					case mission.CheckoutSame, mission.CheckoutDetached:
						claim = true
					case mission.CheckoutDirty:
						return mission.Problem("worktree_dirty", "%s has a detached HEAD with uncommitted changes; commit or stash them before adopting %s", cwd, branch)
					case mission.CheckoutOther:
						head, _ := s.Checkouts.Branch(cwd)
						return mission.Problem("worktree_mismatch", "%s is on branch %s, not %s; move it aside first", cwd, cmp.Or(head, "a detached HEAD"), branch)
					default:
						if mark != "" {
							return mission.Problem("unowned_branch", "branch %s belongs to %s", branch, mark)
						}
						other, e := s.Refs.Holder(checkout, branch)
						if e != nil {
							return e
						}
						if other != "" {
							cwd = other
						}
						claim = true
					}
				}
				baseCommit, e = s.Refs.Ref(checkout, branch)
				if e != nil {
					return e
				}
			} else {
				if e = s.Worktrees.CreateBranch(checkout, branch, base); e != nil {
					return e
				}
				if e = s.Worktrees.MarkOwner(checkout, branch, owner); e != nil {
					return e
				}
			}
			if e = s.Worktrees.Ensure(checkout, cwd, branch); e != nil {
				return e
			}
			if claim {
				if e = s.Worktrees.MarkOwner(checkout, branch, owner); e != nil {
					return e
				}
			}
		}
		cwd, e = filepath.Abs(cwd)
		if e != nil {
			return e
		}
		cwd, e = filepath.EvalSymlinks(cwd)
		if e != nil {
			return e
		}
		actual, e := s.Checkouts.Branch(cwd)
		if e != nil {
			return e
		}
		if branch != "" && actual != branch {
			return mission.Problem("worktree_mismatch", "existing path is on another branch")
		}
		branch = actual
		common, e := s.checkBinding(*r, cwd, branch)
		if e != nil {
			return e
		}
		r.State.Bind(mission.RuntimeBinding{Machine: s.Host.Machine(), Common: common, Cwd: cwd, Branch: branch, Base: base, BaseCommit: baseCommit})
		return nil
	})
}

func (s *Worktree) Bind(r *mission.Record, p mission.PiAttachment, cwd, branch string) error {
	common, e := s.checkBinding(*r, cwd, branch)
	if e != nil {
		return e
	}
	if r.State.Runtime == nil {
		r.State.Bind(mission.RuntimeBinding{Machine: s.Host.Machine(), Common: common, Cwd: cwd, Branch: branch})
	}
	b := r.State.Runtime
	step := r.State.Listed()
	atStep := step != nil && ManagedStep(*r, *step) && branch == step.Branch
	if b.Machine != s.Host.Machine() || b.Common != common || b.Cwd != cwd || b.Branch != branch && !atStep {
		return mission.Problem("worktree_mismatch", "mission runtime binding differs from this worktree")
	}
	if b.SessionID != "" && b.SessionID != p.SessionID {
		return mission.Problem("session_owned", "worktree already belongs to session %s; resume that session", b.SessionID)
	}
	if b.SessionFile != "" && b.SessionFile != p.SessionFile {
		return mission.Problem("session_owned", "mission already records a different session file")
	}
	b.Attach(p)
	return nil
}

func (s *Worktree) Home(r mission.Record) (string, error) {
	repo, e := s.Repos.Repo(r.Mission.Repo)
	var problem *mission.DomainError
	if errors.As(e, &problem) && problem.Code == "repo_not_registered" {
		e = nil
	}
	return mission.Home(r.Mission, repo), e
}

func (s *Worktree) CheckoutDir(repo mission.Repo, cwd string) (string, error) {
	if cwd == "" {
		cwd = repo.Bindings[s.Host.Machine()]
	}
	if cwd == "" {
		return "", mission.Problem("no_checkout", "register a checkout binding on this machine")
	}
	cwd, e := filepath.Abs(cwd)
	if e != nil {
		return "", e
	}
	return filepath.EvalSymlinks(cwd)
}

func (s *Worktree) PrepareCompletion(h, step string) error {
	r, e := s.Ledger.Load(h)
	if e != nil || r.Mission.Kind != "implementation" || r.State.Claim(step) != nil || r.State.Runtime != nil {
		return e
	}
	if _, e := r.Mission.StepIndex(step); e != nil {
		return e
	}
	if r.State.Passed(step) {
		return nil
	}
	if e := Claimable(r); e != nil {
		return e
	}
	if e := r.MissingBefore(step); e != nil {
		return e
	}
	if e := BriefCurrent(r); e != nil {
		return e
	}
	repo, e := s.Repos.Repo(r.Mission.Repo)
	if e != nil {
		return e
	}
	if _, e := s.Checkouts.Common(repo.Bindings[s.Host.Machine()]); e == nil {
		_, e = s.Workspace(h, "", "", "")
		return e
	}
	return nil
}

func (s *Worktree) CutSortieBranch(h string, b *mission.RuntimeBinding, branch string) error {
	if e := s.Branches.Cut(b.Cwd, branch, cmp.Or(b.BaseCommit, b.Base)); e != nil {
		return e
	}
	return s.Worktrees.MarkOwner(b.Cwd, branch, s.Files.Root()+":"+h)
}
