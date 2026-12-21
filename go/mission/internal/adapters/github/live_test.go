package github

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/missions/missionstest"
)

func TestGitHubToken(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n[ \"$*\" = 'auth token' ] && echo cli-token\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	if got, err := token(t.Context()); err != nil || got != "cli-token" {
		t.Fatalf("expected gh auth token fallback: %v", err)
	}
	t.Setenv("GITHUB_TOKEN", "env-token")
	if got, err := token(t.Context()); err != nil || got != "env-token" {
		t.Fatalf("expected GITHUB_TOKEN to take precedence: %v", err)
	}
}

func TestGitHubLive(t *testing.T) {
	if os.Getenv("MISSION_GITHUB_LIVE") != "1" {
		t.Skip("set MISSION_GITHUB_LIVE=1 to publish, project and close a scratch mission")
	}
	repo := os.Getenv("MISSION_GITHUB_SCRATCH_REPO")
	if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`).MatchString(repo) || filepath.Clean(repo) != repo {
		t.Fatal("set MISSION_GITHUB_SCRATCH_REPO=owner/repo")
	}
	missionstest.RunLive(t, &Specs{Repo: repo, Owner: os.Getenv("MISSION_GITHUB_OWNER")}, strings.ToLower(rand.Text()))
}
