package gitworktree

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"mission.local/prototype/internal/domain/mission"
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

func (Catalog) Origin(dir string) string {
	url, e := gitText(dir, "remote", "get-url", "origin")
	if e != nil {
		return ""
	}
	return url
}

func (Catalog) FirstCommit(dir, base, branch string) (subject, body string, e error) {
	out, e := gitText(dir, "log", "--first-parent", "--reverse", "--format=%s%x1f%b%x1e", base+".."+branch, "--")
	if e != nil {
		return "", "", e
	}
	first, _, _ := strings.Cut(out, "\x1e")
	subject, body, _ = strings.Cut(first, "\x1f")
	return subject, body, nil
}

var pullRequestTemplate = regexp.MustCompile(`(?i)^(\.github/|docs/)?pull_request_template\.md$`)

func (Catalog) PullRequestTemplate(dir, branch string) (string, error) {
	files, e := gitText(dir, "ls-tree", "-r", "--full-tree", "--name-only", branch)
	if e != nil {
		return "", e
	}
	for _, path := range strings.Split(files, "\n") {
		if pullRequestTemplate.MatchString(path) {
			return gitText(dir, "show", branch+":"+path)
		}
	}
	return "", nil
}

const pushTimeout = 2 * time.Minute

func (Workspace) Publish(dir, branch string) error {
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "push", "--set-upstream", "origin", "refs/heads/"+branch+":refs/heads/"+branch)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = time.Second
	out, e := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return mission.Problem("push_failed", "git push origin %s did not finish in %s", branch, pushTimeout)
	}
	if e != nil {
		return mission.Problem("push_failed", "git push origin %s: %s", branch, cmp.Or(strings.TrimSpace(string(out)), e.Error()))
	}
	return nil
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

func (Catalog) Machine() string { h, _ := os.Hostname(); return h }

func (Catalog) CommitsSince(cwd, since string) (string, error) {
	out, e := exec.Command("git", "-C", cwd, "log", "--oneline", "-n", "20", "--since="+since).Output()
	return string(out), e
}

func (Catalog) Uncommitted(cwd string) (string, error) {
	out, e := exec.Command("git", "-C", cwd, "status", "--porcelain", "--untracked-files=normal").Output()
	return string(out), e
}

func (Catalog) UserName() (string, error) {
	out, e := exec.Command("git", "config", "--get", "user.name").Output()
	return string(out), e
}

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

func (Workspace) MergeInto(cwd, from string) (bool, error) {
	if _, e := gitText(cwd, "merge-base", "--is-ancestor", from, "HEAD"); e == nil {
		return false, nil
	}
	_, e := gitText(cwd, "merge", "--no-edit", from)
	if e == nil {
		return true, nil
	}
	files, _ := gitText(cwd, "diff", "--name-only", "--diff-filter=U")
	if _, abort := gitText(cwd, "merge", "--abort"); abort != nil && files != "" {
		return false, errors.Join(e, abort)
	}
	if files == "" {
		return false, e
	}
	return false, mission.Problem("merge_conflict", "%s conflicts in %s", from, strings.ReplaceAll(files, "\n", ", "))
}

func (Workspace) SquashStep(cwd, branch, into, base, tip, title, body string, tracked ...string) error {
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
	unlock, e := landing(cwd)
	if e != nil {
		return e
	}
	defer unlock()
	head, e := catalog.Ref(cwd, into)
	if e != nil {
		return e
	}
	if _, e := gitText(cwd, "merge-base", "--is-ancestor", head, tip); e != nil {
		return mission.Problem("mission_tip_changed", "%s moved to %s, which %s does not contain", into, head, branch)
	}
	args := []string{"-C", cwd, "commit-tree", tip + "^{tree}", "-F", "-"}
	for _, parent := range append([]string{head}, mergedIn(cwd, head, tip, append(tracked, "refs/remotes/origin/"+into))...) {
		args = append(args, "-p", parent)
	}
	cmd := exec.Command("git", args...)
	cmd.Stdin = strings.NewReader(title + "\n\n" + body + "\n")
	out, e := cmd.Output()
	if e != nil {
		return mission.Problem("git_error", "commit squash on %s: %v", into, e)
	}
	squash := strings.TrimSpace(string(out))
	holder, e := branchWorktree(cwd, into)
	if e != nil {
		return e
	}
	if holder != "" {
		_, e = gitText(holder, "merge", "--ff-only", squash)
	} else {
		_, e = gitText(cwd, "update-ref", "refs/heads/"+into, squash, head)
	}
	if e == nil {
		return nil
	}
	if now, _ := catalog.Ref(cwd, into); now != head {
		return mission.Problem("mission_tip_changed", "%s moved while %s was merging", into, branch)
	}
	return e
}

func mergedIn(cwd, head, tip string, refs []string) []string {
	var out []string
	for _, ref := range refs {
		shared, e := gitText(cwd, "merge-base", tip, ref)
		if e != nil {
			continue
		}
		if !slices.ContainsFunc(append([]string{head}, out...), func(known string) bool {
			_, e := gitText(cwd, "merge-base", "--is-ancestor", shared, known)
			return e == nil
		}) {
			out = append(out, shared)
		}
	}
	return out
}

func landing(cwd string) (unlock func() error, e error) {
	common, e := gitCommon(cwd)
	if e != nil {
		return nil, e
	}
	f, e := os.OpenFile(filepath.Join(common, "mission-landing.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return nil, errors.Join(e, f.Close())
	}
	return f.Close, nil
}

func (Workspace) RetireStep(cwd, branch, into string) error {
	args := []string{"switch", "--detach"}
	if into != "" {
		args = []string{"switch", "--no-guess", "--", into}
	}
	if _, e := gitText(cwd, args...); e != nil {
		return e
	}
	_, e := gitText(cwd, "branch", "-D", "--", branch)
	return e
}

func (Workspace) StepTree(checkout, dir, branch, base string) (string, error) {
	catalog := Catalog{}
	tip, e := catalog.Ref(checkout, branch)
	if e != nil {
		if _, e = gitText(checkout, "branch", "--no-track", branch, base); e != nil {
			return "", e
		}
		tip = base
	} else if base != "" {
		if _, e := gitText(checkout, "merge-base", "--is-ancestor", tip, base); e != nil {
			return "", mission.Problem("branch_exists", "%s already holds commits from outside this mission; rename or delete it first", branch)
		}
	}
	if head, e := checkoutBranch(dir); e != nil || head != "" {
		return tip, ensureWorktree(checkout, dir, branch)
	}
	dirty, e := gitText(dir, "status", "--porcelain", "--untracked-files=normal")
	if e != nil {
		return "", e
	}
	if dirty != "" {
		return "", mission.Problem("worktree_dirty", "%s has uncommitted changes; commit or stash them before starting %s", dir, branch)
	}
	_, e = gitText(dir, "switch", "--no-guess", "--", branch)
	return tip, e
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
			return mission.Problem("worktree_mismatch", "%s is on branch %s, not %s; move it aside first", cwd, cmp.Or(head, "a detached HEAD"), branch)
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

func (Workspace) Copy(from, dir, commit string) error {
	if head, e := gitText(dir, "rev-parse", "HEAD"); e == nil {
		if head != commit {
			return mission.Problem("worktree_busy", "%s already holds %s, not %s", dir, head, commit)
		}
		return nil
	}
	_, e := gitText(from, "worktree", "add", "--detach", dir, commit)
	return e
}

func (Workspace) DropIfClean(dir string) (bool, error) {
	dirty, e := gitText(dir, "status", "--porcelain", "--untracked-files=normal")
	if e != nil || dirty != "" {
		return false, e
	}
	head, e := gitText(dir, "rev-parse", "HEAD")
	if e != nil {
		return false, e
	}
	moves, _ := gitText(dir, "reflog", "show", "--format=%H", "HEAD")
	if made := strings.Fields(moves); len(made) > 0 && made[len(made)-1] != head {
		return false, nil
	}
	_, e = gitText(dir, "worktree", "remove", dir)
	return e == nil, e
}
