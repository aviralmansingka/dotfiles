package gitworktree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	b, e := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if e != nil {
		t.Fatalf("git %s: %s %v", strings.Join(args, " "), b, e)
	}
	return strings.TrimSpace(string(b))
}

func commit(t *testing.T, dir, message string) {
	t.Helper()
	git(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", message)
}

func tempDir(t *testing.T) string {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	return dir
}

func repo(t *testing.T) string {
	t.Helper()
	dir := tempDir(t)
	git(t, dir, "init", "-b", "main")
	commit(t, dir, "fixture")
	return dir
}

func wantCode(t *testing.T, e error, code string) {
	t.Helper()
	d, ok := e.(*mission.DomainError)
	if !ok || d.Code != code {
		t.Fatalf("want error %s, got %v", code, e)
	}
}

func TestCatalogClassifiesMissionCheckouts(t *testing.T) {
	c, root := Catalog{}, repo(t)
	branch := "mission/classify"
	git(t, root, "branch", branch, "main")
	cwd := filepath.Join(tempDir(t), "mission-classify")
	git(t, root, "worktree", "add", cwd, branch)

	if state, e := c.State(cwd, branch); e != nil || state != mission.CheckoutSame {
		t.Fatalf("state on the branch = %q %v, want same", state, e)
	}
	git(t, cwd, "checkout", "--detach")
	if state, e := c.State(cwd, branch); e != nil || state != mission.CheckoutDetached {
		t.Fatalf("state detached at the tip = %q %v, want detached", state, e)
	}
	if e := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("local edit\n"), 0o600); e != nil {
		t.Fatal(e)
	}
	if state, e := c.State(cwd, branch); e != nil || state != mission.CheckoutDirty {
		t.Fatalf("state detached with work = %q %v, want dirty", state, e)
	}
	git(t, cwd, "checkout", "-b", "side-work")
	if state, e := c.State(cwd, branch); e != nil || state != mission.CheckoutOther {
		t.Fatalf("state on another branch = %q %v, want other", state, e)
	}
	if state, e := c.State(tempDir(t), branch); e != nil || state != mission.CheckoutNone {
		t.Fatalf("state outside a checkout = %q %v, want none", state, e)
	}
}

func TestCatalogReportsRepositoryAndCheckoutShape(t *testing.T) {
	c, root := Catalog{}, repo(t)
	cwd := filepath.Join(tempDir(t), "linked")
	git(t, root, "worktree", "add", "-b", "linked", cwd)

	common, e := c.Common(root)
	if e != nil {
		t.Fatal(e)
	}
	if got, e := c.Common(cwd); e != nil || got != common {
		t.Fatalf("worktree common = %q %v, want %q", got, e, common)
	}
	if top, gitDir, e := c.Checkout(root); e != nil || top != root || gitDir != common {
		t.Fatalf("primary checkout = %q %q %v", top, gitDir, e)
	}
	top, gitDir, e := c.Checkout(cwd)
	if e != nil || top != cwd || gitDir == common {
		t.Fatalf("linked checkout = %q %q %v", top, gitDir, e)
	}
	sub := filepath.Join(cwd, "nested")
	if e := os.MkdirAll(sub, 0o700); e != nil {
		t.Fatal(e)
	}
	if got, _, e := c.Checkout(sub); e != nil || got != cwd {
		t.Fatalf("subdirectory root = %q %v, want %q", got, e, cwd)
	}
	if _, e := c.Common(tempDir(t)); e == nil {
		t.Fatal("a plain directory was accepted as a checkout")
	} else {
		wantCode(t, e, "invalid_repository")
	}
}

func TestCatalogAnswersRefsNamesBranchesAndOwners(t *testing.T) {
	c, root := Catalog{}, repo(t)
	branch := "mission/probe"

	if e := c.ValidBranch(root, branch); e != nil {
		t.Fatalf("valid branch refused: %v", e)
	}
	if e := c.ValidBranch(root, "not a branch"); e == nil {
		t.Fatal("an invalid branch name was accepted")
	}
	if _, e := c.Ref(root, branch); e == nil {
		t.Fatal("a missing branch answered a commit")
	}
	w := Workspace{}
	if e := w.CreateBranch(root, branch, "main"); e != nil {
		t.Fatal(e)
	}
	if got, e := c.Ref(root, branch); e != nil || got != git(t, root, "rev-parse", "main") {
		t.Fatalf("ref = %q %v, want main's commit", got, e)
	}
	if got, _ := c.Owner(root, branch); got != "" {
		t.Fatalf("unmarked branch reports owner %q", got)
	}
	owner := "vault:/dotfiles/probe"
	if e := w.MarkOwner(root, branch, owner); e != nil {
		t.Fatal(e)
	}
	if got, e := c.Owner(root, branch); e != nil || got != owner {
		t.Fatalf("owner = %q %v, want %q", got, e, owner)
	}
	if got, e := c.Holder(root, branch); e != nil || got != "" {
		t.Fatalf("free branch holder = %q %v", got, e)
	}
	cwd := filepath.Join(tempDir(t), "held")
	git(t, root, "worktree", "add", cwd, branch)
	if got, e := c.Holder(root, branch); e != nil || got != cwd {
		t.Fatalf("holder = %q %v, want %q", got, e, cwd)
	}
}

func TestWorkspaceEnsureKeepsAdoptsAndRevives(t *testing.T) {
	c, w := repo(t), Workspace{}
	branch := "mission/ensure"
	cwd := filepath.Join(tempDir(t), "mission-ensure")
	if e := w.CreateBranch(c, branch, "main"); e != nil {
		t.Fatal(e)
	}
	if e := w.Ensure(c, cwd, branch); e != nil {
		t.Fatal(e)
	}
	if head := git(t, cwd, "rev-parse", "--abbrev-ref", "HEAD"); head != branch {
		t.Fatalf("checkout HEAD = %q, want %q", head, branch)
	}
	if e := w.Ensure(c, cwd, branch); e != nil {
		t.Fatalf("second ensure failed: %v", e)
	}
	git(t, cwd, "checkout", "--detach")
	if e := w.Ensure(c, cwd, branch); e != nil {
		t.Fatal(e)
	}
	if head := git(t, cwd, "rev-parse", "--abbrev-ref", "HEAD"); head != branch {
		t.Fatalf("adopted HEAD = %q, want %q", head, branch)
	}
	git(t, cwd, "checkout", "--detach")
	if e := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("local edit\n"), 0o600); e != nil {
		t.Fatal(e)
	}
	wantCode(t, w.Ensure(c, cwd, branch), "worktree_dirty")
	if got, e := os.ReadFile(filepath.Join(cwd, "README.md")); e != nil || string(got) != "local edit\n" {
		t.Fatalf("dirty file was touched: %q %v", got, e)
	}
	if e := os.Remove(filepath.Join(cwd, "README.md")); e != nil {
		t.Fatal(e)
	}
	git(t, cwd, "checkout", branch)
	if e := os.RemoveAll(cwd); e != nil {
		t.Fatal(e)
	}
	if e := w.Ensure(c, cwd, branch); e != nil {
		t.Fatalf("revive failed: %v", e)
	}
	if list := git(t, c, "worktree", "list"); strings.Contains(list, "prunable") {
		t.Fatalf("revive left a prunable registration: %s", list)
	}
	if e := os.RemoveAll(cwd); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(cwd, 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(cwd, "notes.txt"), []byte("keep me"), 0o600); e != nil {
		t.Fatal(e)
	}
	wantCode(t, w.Ensure(c, cwd, branch), "worktree_invalid")
	if got, e := os.ReadFile(filepath.Join(cwd, "notes.txt")); e != nil || string(got) != "keep me" {
		t.Fatalf("foreign path was touched: %q %v", got, e)
	}
	if e := os.RemoveAll(cwd); e != nil {
		t.Fatal(e)
	}
	git(t, c, "worktree", "remove", "--force", cwd)
	other := filepath.Join(tempDir(t), "elsewhere")
	git(t, c, "worktree", "add", other, branch)
	wantCode(t, w.Ensure(c, cwd, branch), "worktree_in_use")
}

func TestRemoveStepOnlyRemovesTheExpectedLinkedWorktree(t *testing.T) {
	root, step := repo(t), filepath.Join(tempDir(t), "step")
	git(t, root, "worktree", "add", "-b", "step", step)
	w := Workspace{}
	wantCode(t, w.RemoveStep(root, step, "main"), "worktree_mismatch")
	wantCode(t, w.RemoveStep(step, step, "step"), "worktree_mismatch")
	if e := w.RemoveStep(root, step, "step"); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(step); !os.IsNotExist(e) || git(t, root, "branch", "--list", "step") != "" {
		t.Fatalf("step worktree or branch remains: %v", e)
	}
}

func TestMergeStepRebuildsAndRechecksAfterLostCAS(t *testing.T) {
	root, step := repo(t), filepath.Join(tempDir(t), "step")
	git(t, root, "config", "user.name", "Test")
	git(t, root, "config", "user.email", "test@example.invalid")
	git(t, root, "config", "commit.gpgsign", "false")
	base := git(t, root, "rev-parse", "HEAD")
	git(t, root, "worktree", "add", "-b", "step", step)
	add := func(dir, name string) {
		if e := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); e != nil {
			t.Fatal(e)
		}
		git(t, dir, "add", name)
		commit(t, dir, name)
	}
	add(step, "ours")
	tip := git(t, step, "rev-parse", "HEAD")
	var checked []string
	check := func(dir string) error {
		if git(t, dir, "branch", "--show-current") != "" || git(t, dir, "show", "-s", "--format=%P") != git(t, root, "rev-parse", "main") {
			t.Fatal("expected a detached squash on the current tip")
		}
		checked = append(checked, git(t, dir, "rev-parse", "HEAD"))
		if len(checked) == 1 {
			add(root, "theirs")
		} else if files := git(t, dir, "ls-files"); files != "ours\ntheirs" {
			t.Fatalf("retried merge has %q", files)
		}
		return nil
	}
	if e := (Workspace{}).MergeStep(step, "step", "main", base, tip, "title", "body", check); e != nil {
		t.Fatal(e)
	}
	if len(checked) != 2 || git(t, root, "rev-parse", "main") != checked[1] {
		t.Fatalf("expected to publish the second checked commit: %v", checked)
	}
	if list := git(t, root, "worktree", "list"); strings.Count(list, "\n") != 1 {
		t.Fatalf("temporary worktree leaked: %s", list)
	}
}

func TestCatalogReportsTheHost(t *testing.T) {
	host, e := os.Hostname()
	if e != nil {
		t.Fatal(e)
	}
	if got := (Catalog{}).Machine(); got != host {
		t.Fatalf("machine = %q, want %q", got, host)
	}
}
