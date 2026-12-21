package main

import (
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestMissionModelsParsesPerHarnessLists(t *testing.T) {
	got := missionModels(" claude = claude-opus-5-5, claude-sonnet-5-5 ; codex=gpt-5-codex;;bad")
	want := map[string][]string{"claude": {"claude-opus-5-5", "claude-sonnet-5-5"}, "codex": {"gpt-5-codex"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestRepoAtMatchesABindingOrTheCheckoutName(t *testing.T) {
	dir := t.TempDir()
	bound := filepath.Join(dir, "src", "dotfiles")
	repos := []mission.Repo{{Slug: "dotfiles", Bindings: map[string]string{"homelab": bound}}, {Slug: "mohzi", Bindings: map[string]string{"homelab": "/elsewhere/mohzi"}}}
	if got := repoAt(repos, bound); got != "dotfiles" {
		t.Fatalf("a bound checkout is %q", got)
	}
	if got := repoAt(repos, filepath.Join(dir, "other", "mohzi")); got != "mohzi" {
		t.Fatalf("an unbound checkout named mohzi is %q", got)
	}
	if got := repoAt(repos, filepath.Join(dir, "scratch")); got != "" {
		t.Fatalf("an unknown checkout is %q", got)
	}
	if got := repoAt(repos, ""); got != "" {
		t.Fatalf("no checkout is %q", got)
	}
}

func TestMainCheckoutIsTheSameFromAWorktree(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	main := filepath.Join(t.TempDir(), "dotfiles")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", main)
	run("-C", main, "commit", "-q", "--allow-empty", "-m", "seed")
	wt := filepath.Join(filepath.Dir(main), "wt-feature")
	run("-C", main, "worktree", "add", "-q", wt)
	want := resolved(main)
	for _, cwd := range []string{main, wt} {
		if got := resolved(mainCheckout(cwd)); got != want {
			t.Fatalf("%s: main checkout %q, want %q", cwd, got, want)
		}
	}
}
