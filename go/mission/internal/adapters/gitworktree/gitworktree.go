package gitworktree

import (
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
	dirty, e := gitText(cwd, "status", "--porcelain")
	if e != nil {
		return e
	}
	if dirty != "" {
		return mission.Problem("worktree_dirty", "%s has uncommitted changes; commit or stash them before cutting %s", cwd, branch)
	}
	_, e = gitText(cwd, "switch", "-c", branch, base)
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
