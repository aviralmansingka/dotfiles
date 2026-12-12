package github

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/tracker"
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
		t.Skip("set MISSION_GITHUB_LIVE=1 to create and close a scratch issue")
	}
	repo := os.Getenv("MISSION_GITHUB_SCRATCH_REPO")
	if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`).MatchString(repo) || filepath.Clean(repo) != repo {
		t.Fatal("set MISSION_GITHUB_SCRATCH_REPO=owner/repo")
	}
	client := &Tracker{Repo: repo}
	id := strings.ToLower(rand.Text())
	r := tracker.Record{Handle: "scratch/live-" + id, Title: "Mission live test " + id, State: "ready"}
	ticket, err := client.Sync(r, tracker.Event{ID: id + "-define", Kind: "define"})
	if err != nil || ticket == nil || ticket.ID == "" {
		t.Fatalf("define: ticket=%+v err=%v", ticket, err)
	}
	number := ticket.ID
	r.Ticket, r.State = ticket, "succeeded"
	closed, err := client.Sync(r, tracker.Event{ID: id + "-succeeded", Kind: "succeeded"})
	if err != nil || closed == nil || closed.ID != number {
		t.Fatalf("close %s#%s: ticket=%+v err=%v", repo, number, closed, err)
	}

	key, err := token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://api.github.com/repos/"+repo+"/issues/"+number, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	var issue struct{ State string }
	if err := json.NewDecoder(resp.Body).Decode(&issue); err != nil || issue.State != "closed" {
		t.Fatalf("expected %s#%s closed: state=%q err=%v", repo, number, issue.State, err)
	}
}
