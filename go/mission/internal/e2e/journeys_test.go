package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ui/frametest"
)

const journeys = "../../tapes/journeys"

type journey struct {
	tape    string
	cwd     string
	tracker string
}

func TestMissionJourneys(t *testing.T) {
	if os.Getenv("MISSION_E2E") != "1" {
		t.Skip("set MISSION_E2E=1 (scripts/verify-missions ui) to drive the real binary through tmux")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed; the journeys need it")
	}
	bin := filepath.Join(t.TempDir(), "mission")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/mission").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	seed, err := filepath.Abs(filepath.Join(journeys, "seed.sh"))
	if err != nil {
		t.Fatal(err)
	}
	outRoot := os.Getenv("HOLO_DRIVE_OUT")
	if outRoot == "" {
		outRoot = t.TempDir()
	}
	for _, j := range []journey{
		{tape: "triage", cwd: "src/dotfiles-wt"},
		{tape: "triage-other-repo", cwd: "src/mohzi"},
		{tape: "triage-no-repo", cwd: "."},
		{tape: "inspect", cwd: "src/dotfiles"},
		{tape: "set-model", cwd: "src/dotfiles", tracker: "github"},
		{tape: "lifecycle", cwd: "src/dotfiles", tracker: "github"},
		{tape: "edit-thread", cwd: "src/dotfiles", tracker: "github"},
		{tape: "tracker-edit", cwd: "src/dotfiles", tracker: "github"},
		{tape: "spec-conflict", cwd: "src/dotfiles", tracker: "github"},
		{tape: "phone", cwd: "src/dotfiles"},
	} {
		t.Run(j.tape, func(t *testing.T) {
			t.Parallel()
			root := journeyRoot(t)
			gh := githubfake.New(t, "aviralmansingka/dotfiles")
			control := httptest.NewServer(trackerControl(t, gh))
			t.Cleanup(control.Close)
			env := []string{
				"PATH=" + filepath.Join(root, "fakebin") + string(os.PathListSeparator) + os.Getenv("PATH"),
				"JOURNEY_ROOT=" + root, "JOURNEY_SEED=" + seed, "JOURNEY_TRACKER=" + j.tracker,
				"JOURNEY_GITHUB_REPO=" + gh.Repo, "JOURNEY_CONTROL=" + control.URL,
				"MISSION_GITHUB_API_URL=" + gh.URL, "GITHUB_TOKEN=journey-token", "MISSION_GITHUB_OWNER=aviralmansingka",
				"MISSION_TRACKER_ACTORS=aviralmansingka=general", "MISSION_TRACKER_OWNER_ACTOR=general",
				"MISSION_GITHUB_APP_ID=", "MISSION_GITHUB_INSTALLATION_ID=", "MISSION_GITHUB_APP_PRIVATE_KEY=",
				"MISSION_MODELS=claude=claude-haiku-5-5,claude-sonnet-5-5;codex=gpt-5-codex",
			}
			dir := filepath.Join(outRoot, "journeys", j.tape)
			script, err := filepath.Abs(filepath.Join(journeys, j.tape+".drive"))
			if err != nil {
				t.Fatal(err)
			}
			out, err := driveIn(t, bin, script, dir, filepath.Join(root, j.cwd), env)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			captures, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
			if len(captures) == 0 {
				t.Fatalf("%s captured nothing", j.tape)
			}
			for _, c := range captures {
				screen, err := os.ReadFile(c)
				if err != nil {
					t.Fatal(err)
				}
				for _, b := range frametest.BorderBreaks(string(screen)) {
					t.Errorf("%s: %s", filepath.Base(c), b)
				}
			}
		})
	}
}

func journeyRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=j", "GIT_AUTHOR_EMAIL=j@example.com", "GIT_COMMITTER_NAME=j", "GIT_COMMITTER_EMAIL=j@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, repo := range []string{"dotfiles", "mohzi"} {
		dir := filepath.Join(root, "src", repo)
		git("init", "-q", "-b", "main", dir)
		git("-C", dir, "commit", "-q", "--allow-empty", "-m", "seed")
	}
	git("-C", filepath.Join(root, "src", "dotfiles"), "worktree", "add", "-q", "-b", "feature", filepath.Join(root, "src", "dotfiles-wt"))
	bin := filepath.Join(root, "fakebin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"claude", "codex", "pi"} {
		script := fmt.Sprintf("#!/bin/sh\nexec >>%q\necho %s \"$@\"\nfor a; do case $a in @*) cat \"${a#@}\" ;; esac; done\n", filepath.Join(root, "harness.log"), h)
		if err := os.WriteFile(filepath.Join(bin, h), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func trackerControl(t *testing.T, gh *githubfake.Server) http.Handler {
	find := func(key string) (mission.Ticket, githubfake.Issue, bool) {
		for _, it := range gh.Issues() {
			if it.Parent != 0 || it.Title != "Tracker edits flow back to the bus" {
				continue
			}
			for _, n := range it.Subs {
				if sub, ok := gh.Issue(n); ok && strings.HasPrefix(sub.Title, key+" · ") {
					return mission.Ticket{Tracker: "github", ID: strconv.Itoa(it.Number)}, sub, true
				}
			}
		}
		return mission.Ticket{}, githubfake.Issue{}, false
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/labels", func(w http.ResponseWriter, r *http.Request) {
		_, sub, ok := find(r.URL.Query().Get("key"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintln(w, strings.Join(sub.Labels, "\n"))
	})
	mux.HandleFunc("/body", func(w http.ResponseWriter, r *http.Request) {
		_, sub, ok := find(r.URL.Query().Get("key"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintln(w, sub.Body)
	})
	mux.HandleFunc("/replace", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		ticket, sub, ok := find(q.Get("key"))
		if !ok || !strings.Contains(sub.Body, q.Get("old")) {
			http.Error(w, "no such text in "+q.Get("key")+":\n"+sub.Body, http.StatusNotFound)
			return
		}
		if err := gh.Edit(ticket, q.Get("key"), "", strings.Replace(sub.Body, q.Get("old"), q.Get("new"), 1)); err != nil {
			t.Error(err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	mux.HandleFunc("/refuse", func(http.ResponseWriter, *http.Request) { gh.FailNext("POST issues", 1) })
	return mux
}
