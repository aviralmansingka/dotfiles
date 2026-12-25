package gitworktree

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestStepsLandingTogetherLeaveTheMissionWorktreeClean(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.invalid")
	root := t.TempDir()
	main := filepath.Join(root, "main")
	git := func(args ...string) string {
		t.Helper()
		out, e := gitText(root, args...)
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	git("init", "-q", "-b", "mission", main)
	git("-C", main, "commit", "-q", "--allow-empty", "-m", "start")
	base := git("-C", main, "rev-parse", "HEAD")
	const steps = 6
	done := make(chan error)
	for i := range steps {
		dir, branch, file := filepath.Join(root, fmt.Sprint(i)), fmt.Sprintf("step-%d", i), fmt.Sprintf("%d.txt", i)
		git("-C", main, "worktree", "add", "-q", "-b", branch, dir)
		if e := os.WriteFile(filepath.Join(dir, file), []byte(file), 0o644); e != nil {
			t.Fatal(e)
		}
		git("-C", dir, "add", file)
		git("-C", dir, "commit", "-q", "-m", branch)
		go func() {
			for {
				if _, e := (Workspace{}).MergeInto(dir, "mission"); e != nil {
					done <- e
					return
				}
				tip, e := Catalog{}.Ref(dir, branch)
				if e == nil {
					e = Workspace{}.SquashStep(dir, branch, "mission", base, tip, branch, "")
				}
				if de, ok := e.(*mission.DomainError); !ok || de.Code != "mission_tip_changed" {
					done <- e
					return
				}
			}
		}()
	}
	for range steps {
		if e := <-done; e != nil {
			t.Error(e)
		}
	}
	if dirty := git("-C", main, "status", "--porcelain"); dirty != "" {
		t.Errorf("the mission worktree does not match its branch:\n%s", dirty)
	}
	if n := git("-C", main, "rev-list", "--count", "mission"); n != fmt.Sprint(steps+1) {
		t.Errorf("%s commits, want one for each of %d steps", n, steps)
	}
}
