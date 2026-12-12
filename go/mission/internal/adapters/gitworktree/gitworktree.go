package gitworktree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
)

type Catalog struct{}

type Workspace struct{}

func gitText(cwd string, args ...string) (string, error) {
	b, e := exec.Command("git", append([]string{"-C", cwd}, args...)...).CombinedOutput()
	if e != nil {
		return "", mission.Problem("git_error", "%s: %s", strings.Join(args, " "), strings.TrimSpace(string(b)))
	}
	return strings.TrimSpace(string(b)), nil
}

func gitCommon(p string) (string, error) {
	o, e := exec.Command("git", "-C", p, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if e != nil {
		return "", mission.Problem("invalid_repository", "%s is not a git checkout", p)
	}
	return filepath.EvalSymlinks(strings.TrimSpace(string(o)))
}

func (Catalog) Common(cwd string) (string, error) { return gitCommon(cwd) }

func (Catalog) Branch(cwd string) (string, error) {
	return gitText(cwd, "branch", "--show-current")
}

func (Catalog) Ref(checkout, name string) (string, error) {
	return gitText(checkout, "rev-parse", "--verify", "refs/heads/"+name)
}

func (Catalog) ValidBranch(checkout, name string) error {
	_, e := gitText(checkout, "check-ref-format", "--branch", name)
	return e
}

func (Catalog) Checkout(cwd string) (string, string, error) {
	root, e := gitText(cwd, "rev-parse", "--show-toplevel")
	if e != nil {
		return "", "", e
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		return "", "", e
	}
	gd, e := gitText(cwd, "rev-parse", "--absolute-git-dir")
	if e != nil {
		return "", "", e
	}
	gd, e = filepath.EvalSymlinks(gd)
	if e != nil {
		return "", "", e
	}
	return root, gd, nil
}

func (Catalog) Owner(checkout, branch string) (string, error) {
	return gitText(checkout, "config", "--get", "branch."+branch+".missionOwner")
}

func (Catalog) State(cwd, branch string) (mission.CheckoutState, error) {
	return checkoutState(cwd, branch), nil
}

func (Catalog) Holder(checkout, branch string) (string, error) {
	return branchWorktree(checkout, branch)
}

func (Catalog) Machine() string { return platform.Machine() }

func (Workspace) CreateBranch(checkout, branch, base string) error {
	_, e := gitText(checkout, "branch", branch, base)
	return e
}

func (Workspace) MarkOwner(checkout, branch, owner string) error {
	_, e := gitText(checkout, "config", "branch."+branch+".missionOwner", owner)
	return e
}

func (Workspace) Ensure(checkout, cwd, branch string) error {
	return ensureWorktree(checkout, cwd, branch)
}

func (Workspace) Cut(cwd, branch, base string) error {
	dirty, e := gitText(cwd, "status", "--porcelain", "--untracked-files=normal")
	if e != nil {
		return e
	}
	if dirty != "" {
		return mission.Problem("worktree_dirty", "%s has uncommitted changes; commit or stash them before cutting %s", cwd, branch)
	}
	_, e = gitText(cwd, "switch", "-c", branch, base)
	return e
}

func (Workspace) AddStep(checkout, cwd, branch, base string) error {
	_, e := gitText(checkout, "worktree", "add", "-b", branch, "--", cwd, base)
	return e
}

func (Workspace) ResetStep(cwd, branch, base string) error {
	if actual, e := checkoutBranch(cwd); e != nil || actual != branch || branch == "" || base == "" {
		return mission.Problem("worktree_mismatch", "refuse to reset %s: expected step branch %s at the worktree root", cwd, branch)
	}
	if _, e := gitText(cwd, "reset", "--hard", base, "--"); e != nil {
		return e
	}
	_, e := gitText(cwd, "clean", "-fd", "--")
	return e
}

func (w Workspace) RemoveStep(checkout, cwd, branch string) error {
	if actual, e := checkoutBranch(cwd); e != nil || actual != branch || branch == "" {
		return mission.Problem("worktree_mismatch", "refuse to remove %s: expected step branch %s at the worktree root", cwd, branch)
	}
	if current, e := (Catalog{}).Branch(checkout); e != nil || current == branch {
		return mission.Problem("worktree_mismatch", "refuse to remove %s from its own checkout", branch)
	}
	if _, e := gitText(checkout, "worktree", "remove", "--", cwd); e != nil {
		return e
	}
	return w.DeleteBranch(checkout, branch)
}

func (Workspace) MergeStep(cwd, branch, into, base, tip, title, body string, check func(string) error) error {
	if actual, e := checkoutBranch(cwd); e != nil || actual != branch || branch == "" || branch == into {
		return mission.Problem("worktree_mismatch", "expected step branch %s at the worktree root %s", branch, cwd)
	}
	catalog := Catalog{}
	if head, e := catalog.Ref(cwd, branch); e != nil || head != tip {
		return mission.Problem("evidence_changed", "%s no longer points to the checked commit %s", branch, tip)
	}
	if _, e := gitText(cwd, "merge-base", "--is-ancestor", base, tip); e != nil {
		return mission.Problem("step_base_changed", "%s does not descend from its recorded base %s", branch, base)
	}
	for range 2 {
		head, e := catalog.Ref(cwd, into)
		if e != nil {
			return e
		}
		if _, e := gitText(cwd, "merge-base", "--is-ancestor", base, head); e != nil {
			return mission.Problem("mission_tip_changed", "%s does not descend from the recorded step base %s", into, base)
		}
		merged, e := squashCommit(cwd, head, tip, title, body)
		if e != nil {
			return e
		}
		if e = checkMerge(cwd, merged, check); e != nil {
			return e
		}
		if current, e := catalog.Ref(cwd, branch); e != nil || current != tip {
			return mission.Problem("evidence_changed", "%s no longer points to the checked commit %s", branch, tip)
		}
		if _, e = gitText(cwd, "update-ref", "refs/heads/"+into, merged, head); e == nil {
			return nil
		}
		if current, err := catalog.Ref(cwd, into); err != nil || current == head {
			return e
		}
	}
	return mission.Problem("mission_tip_changed", "%s changed twice during merge", into)
}

func squashCommit(cwd, head, tip, title, body string) (string, error) {
	out, e := exec.Command("git", "-C", cwd, "merge-tree", "--write-tree", "--name-only", "-z", head, tip).Output()
	tree, paths, _ := strings.Cut(string(out), "\x00")
	if e != nil {
		if exit, ok := errors.AsType[*exec.ExitError](e); ok && exit.ExitCode() == 1 {
			paths, _, _ = strings.Cut(paths, "\x00\x00")
			return "", mission.Problem("merge_conflict", "merge conflicts in %s", strings.ReplaceAll(paths, "\x00", ", "))
		}
		return "", gitFailure("merge-tree", e)
	}
	cmd := exec.Command("git", "-C", cwd, "commit-tree", tree, "-p", head)
	cmd.Stdin = strings.NewReader(title + "\n\n" + body + "\n")
	out, e = cmd.Output()
	if e != nil {
		return "", gitFailure("commit-tree", e)
	}
	return strings.TrimSpace(string(out)), nil
}

func gitFailure(operation string, e error) error {
	if exit, ok := errors.AsType[*exec.ExitError](e); ok {
		return mission.Problem("git_error", "%s: %s", operation, strings.TrimSpace(string(exit.Stderr)))
	}
	return mission.Problem("git_error", "%s: %v", operation, e)
}

func checkMerge(cwd, merged string, check func(string) error) (err error) {
	dir, e := os.MkdirTemp("", "mission-merge-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	defer func() {
		if _, cleanup := gitText(cwd, "worktree", "remove", "--force", dir); cleanup != nil && err == nil {
			err = cleanup
		}
	}()
	if _, e = gitText(cwd, "worktree", "add", "--detach", dir, merged); e != nil {
		return e
	}
	return check(dir)
}

func (Workspace) DeleteBranch(cwd, branch string) error {
	_, e := gitText(cwd, "branch", "-D", "--", branch)
	return e
}

func checkoutBranch(cwd string) (string, error) {
	top, e := gitText(cwd, "rev-parse", "--show-toplevel")
	if e != nil {
		return "", e
	}
	real, e := filepath.EvalSymlinks(cwd)
	if e != nil {
		return "", e
	}
	t, e := filepath.EvalSymlinks(top)
	if e != nil {
		return "", e
	}
	if t != real {
		return "", mission.Problem("worktree_invalid", "%s is not the root of its own checkout", cwd)
	}
	return gitText(cwd, "branch", "--show-current")
}

func branchWorktree(checkout, branch string) (string, error) {
	out, e := gitText(checkout, "worktree", "list", "--porcelain")
	if e != nil {
		return "", e
	}
	dir := ""
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			dir = p
			continue
		}
		if dir != "" && line == "branch refs/heads/"+branch {
			return dir, nil
		}
	}
	return "", nil
}

func checkoutState(cwd, branch string) mission.CheckoutState {
	head, e := checkoutBranch(cwd)
	if e != nil {
		return mission.CheckoutNone
	}
	if head != "" {
		if head == branch {
			return mission.CheckoutSame
		}
		return mission.CheckoutOther
	}
	tip, e := gitText(cwd, "rev-parse", "--verify", "refs/heads/"+branch)
	if e != nil {
		return mission.CheckoutOther
	}
	at, e := gitText(cwd, "rev-parse", "HEAD")
	if e != nil || at != tip {
		return mission.CheckoutOther
	}
	dirty, e := gitText(cwd, "status", "--porcelain")
	if e != nil {
		return mission.CheckoutOther
	}
	if dirty != "" {
		return mission.CheckoutDirty
	}
	return mission.CheckoutDetached
}

func ensureWorktree(checkout, cwd, branch string) error {
	if _, e := os.Stat(cwd); e == nil {
		switch checkoutState(cwd, branch) {
		case mission.CheckoutSame:
			return nil
		case mission.CheckoutDetached:
			_, e := gitText(cwd, "checkout", branch)
			return e
		case mission.CheckoutDirty:
			return mission.Problem("worktree_dirty", "%s has a detached HEAD with uncommitted changes; commit or stash them before adopting %s", cwd, branch)
		case mission.CheckoutOther:
			head, _ := checkoutBranch(cwd)
			return mission.Problem("worktree_mismatch", "%s is on branch %s, not %s; move it aside first", cwd, platform.Fallback(head, "a detached HEAD"), branch)
		}
		entries, e := os.ReadDir(cwd)
		if e != nil {
			return e
		}
		if len(entries) > 0 {
			return mission.Problem("worktree_invalid", "%s exists and is not the mission checkout; move it aside first", cwd)
		}
		if e = os.RemoveAll(cwd); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if _, e := gitText(checkout, "worktree", "prune"); e != nil {
		return e
	}
	if e := os.MkdirAll(filepath.Dir(cwd), 0700); e != nil {
		return e
	}
	if _, e := gitText(checkout, "worktree", "add", cwd, branch); e != nil {
		msg := e.Error()
		if strings.Contains(msg, "already checked out") || strings.Contains(msg, "already used by worktree") {
			return mission.Problem("worktree_in_use", "branch %s is checked out in another worktree; inspect that checkout instead of adding a second one", branch)
		}
		return e
	}
	return nil
}
