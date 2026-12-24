package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/domain/mission"
)

func setTracker(t *testing.T, s *app, checkout string, flags ...string) error {
	t.Helper()
	_, err := cli(t, s, append([]string{"repo", "add", "dotfiles", "--checkout", checkout}, flags...)...)
	return err
}

func fakeGitHub(t *testing.T) *githubfake.Server {
	t.Helper()
	gh := githubfake.New(t, "example/demo")
	t.Setenv("MISSION_GITHUB_API_URL", gh.URL)
	t.Setenv("GITHUB_TOKEN", "test-token")
	for _, k := range []string{"MISSION_GITHUB_APP_ID", "MISSION_GITHUB_INSTALLATION_ID", "MISSION_GITHUB_APP_PRIVATE_KEY"} {
		t.Setenv(k, "")
	}
	return gh
}

func TestTrackerSoloFlow(t *testing.T) {
	for _, flags := range [][]string{{"none"}, {"github", "--github-repo", "example/demo"}, {"linear", "--linear-team", linearfake.TeamKey, "--linear-state", "ready=Todo", "--linear-state", "succeeded=Done"}} {
		t.Run(flags[0], func(t *testing.T) {
			gh := fakeGitHub(t)
			lin := linearfake.New(t)
			t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
			t.Setenv("LINEAR_API_KEY", "lin_api_test")
			s, checkout, brief := soloFixture(t)
			must(t, setTracker(t, s, checkout, append([]string{"--tracker"}, flags...)...))
			must(t, setTracker(t, s, checkout))
			s, err := openApp(t, s.Store.Root())
			must(t, err)
			h := "dotfiles/tracker-test"
			_, err = cli(t, s, "define", h, "--file", brief)
			must(t, err)
			result := testBrief(t, successBrief)
			complete := func(step string) error {
				_, err := cli(t, s, "complete", h, step, "--brief", result, "--actor", "owner")
				return err
			}
			must(t, complete("S01"))
			wantCode(t, complete("S02"), "checks_failed")
			must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
			must(t, complete("S02"))
			_, err = cli(t, s, "accept", h, "C01", "--note", "Ship it")
			must(t, err)
			st := load(t, s, h).State
			if st.Status != "succeeded" || len(st.Outbox) != 0 {
				t.Fatalf("status %s queue %+v", st.Status, st.Outbox)
			}
			switch flags[0] {
			case "none":
				if st.Ticket != nil || gh.Count() != 0 || lin.Count() != 0 {
					t.Fatal("an untracked mission reached a tracker")
				}
				return
			case "github":
				top := issueFor(t, gh, *st.Ticket, "")
				if top.State != "closed" || top.StateReason != "completed" || gh.Count() != 4 {
					t.Fatalf("mission issue %+v with %d issues", top, gh.Count())
				}
				for _, key := range []string{"S01", "S02", "C01"} {
					if it := issueFor(t, gh, *st.Ticket, key); it.State != "closed" {
						t.Fatalf("%s is %s", key, it.State)
					}
				}
				if notes := strings.Join(gh.Notes(*st.Ticket, "S01"), "\n"); !strings.Contains(notes, "<summary>Briefing</summary>") || !strings.Contains(notes, "Summarize the patch.") {
					t.Fatalf("the attempt note lacks the briefing from the blob store: %q", notes)
				}
			case "linear":
				top, ok := lin.Issue(st.Ticket.ID)
				if !ok || top.State != "st-done" || lin.Count() != 4 {
					t.Fatalf("parent %+v with %d issues", top, lin.Count())
				}
			}
			rows, err := cli(t, s, "steps", h, "--state", "passed")
			must(t, err)
			for _, human := range []bool{true, false} {
				var out bytes.Buffer
				emitTo(&out, rows, nil, human)
				if !strings.Contains(out.String(), st.Ticket.URL) {
					t.Errorf("missing ticket link: %s", out.String())
				}
			}
		})
	}
}

func TestTrackerBackfill(t *testing.T) {
	gh := fakeGitHub(t)
	s, checkout, _ := soloFixture(t)
	h := "dotfiles/solo"
	_, err := cli(t, s, "complete", h, "S01", "--brief", testBrief(t, successBrief), "--actor", "owner")
	must(t, err)
	must(t, setTracker(t, s, checkout, "--tracker", "github", "--github-repo", "example/demo"))
	_, err = cli(t, s, "steps", h)
	must(t, err)
	if gh.Count() != 0 {
		t.Fatal("registration or read reached GitHub")
	}
	for range 2 {
		s, err = openApp(t, s.Store.Root())
		must(t, err)
		r, err := s.ledger().Update(h, func(r *mission.Record) error { r.State.Question += "?"; return nil })
		must(t, err)
		if r.State.Ticket == nil || len(r.State.Outbox) != 0 || gh.Count() != 4 {
			t.Fatalf("ticket %+v, outbox %+v, %d issues", r.State.Ticket, r.State.Outbox, gh.Count())
		}
		if s01 := issueFor(t, gh, *r.State.Ticket, "S01"); s01.State != "closed" || len(gh.Notes(*r.State.Ticket, "S01")) != 1 {
			t.Fatalf("the passed step was not backfilled: %+v", s01)
		}
	}
}

func TestTrackerSwitchRefused(t *testing.T) {
	fakeGitHub(t)
	s, checkout, brief := soloFixture(t)
	must(t, setTracker(t, s, checkout, "--tracker", "github", "--github-repo", "example/demo"))
	for _, h := range []string{"dotfiles/one", "dotfiles/two"} {
		_, err := cli(t, s, "define", h, "--file", brief)
		must(t, err)
	}
	for _, flags := range [][]string{{"--tracker", "none"}, {"--tracker", "linear", "--linear-team", "OPS"}, {"--tracker", "github", "--github-repo", "other/demo"}} {
		err := setTracker(t, s, checkout, flags...)
		wantCode(t, err, "tracker_in_use")
		if !strings.Contains(err.Error(), "dotfiles/one") || !strings.Contains(err.Error(), "dotfiles/two") || strings.Contains(err.Error(), "dotfiles/solo") {
			t.Fatalf("wrong missions: %v", err)
		}
	}
	must(t, setTracker(t, s, checkout, "--tracker", "github", "--github-repo", "example/demo"))
}

func TestTrackerOptions(t *testing.T) {
	s, checkout, _ := soloFixture(t)
	for _, flags := range [][]string{{"--tracker", "other"}, {"--tracker", "github"}, {"--tracker", "github", "--github-repo", "a/.."}, {"--tracker", "linear"}, {"--tracker", "linear", "--linear-team", "OPS", "--linear-state", "typo=Done"}, {"--tracker", "none", "--linear-team", "OPS"}, {"--tracker", "vault"}, {"--tracker", "none", "--read-only", "yes"}, {"--tracker", "github", "--github-repo", "a/b", "--read-only", "maybe"}} {
		wantCode(t, setTracker(t, s, checkout, flags...), "usage")
	}
	_, err := parseArgs([]string{"claim", "--tracker", "github"})
	wantCode(t, err, "usage")
}

func TestANewRepoChoosesItsTracker(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("MISSION_GITHUB_OWNER", "aviralmansingka")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	checkout := t.TempDir()
	_, e = cli(t, s, "repo", "add", "dotfiles", "--checkout", checkout)
	wantCode(t, e, "usage")
	_, e = cli(t, s, "repo", "add", "work", "--checkout", checkout, "--remote", "git@github.com:acme/api.git")
	wantCode(t, e, "usage")
	v, e := cli(t, s, "repo", "add", "dotfiles", "--checkout", checkout, "--remote", "git@github.com:aviralmansingka/dotfiles.git")
	must(t, e)
	if r := v.(mission.Repo); r.Tracker != "github" || r.GitHubRepo != "aviralmansingka/dotfiles" {
		t.Fatalf("inferred %+v", r)
	}
	v, e = cli(t, s, "repo", "add", "dotfiles", "--checkout", t.TempDir())
	must(t, e)
	if r := v.(mission.Repo); r.Tracker != "github" || len(r.Bindings) != 1 {
		t.Fatalf("a second checkout changed the tracker: %+v", r)
	}
}

func TestDefineRefusesARepoWhoseTrackerWasNeverChosen(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.Store.Registry.PutMissionRepo(t.Context(), mission.Repo{Slug: "legacy", Bindings: map[string]string{"lab": t.TempDir()}})
	must(t, e)
	_, e = s.ledger().Create(mission.Mission{Repo: "legacy", Slug: "new-work", Title: "New", Goal: "Refuse", Kind: "research", Steps: []mission.Step{{Title: "One"}}})
	wantCode(t, e, "tracker_unset")
}

func TestEvidenceIsFetchedByHash(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	s, h, c, _ := pendingFixture(t)
	r := load(t, s, h)
	a := r.State.Attempts[0]
	if a.ArtifactHash == "" || a.ID != c.Attempt.ID {
		t.Fatalf("no artifact hash on %+v", a)
	}
	v, e := cli(t, s, "evidence", a.ArtifactHash)
	must(t, e)
	b, e := os.ReadFile(v.(evidenceFile).Path)
	must(t, e)
	if mission.Digest(b) != a.ArtifactHash {
		t.Fatalf("fetched %q", b)
	}
	_, e = cli(t, s, "evidence", "sha256:"+strings.Repeat("0", 64))
	wantCode(t, e, "not_found")
	_, e = cli(t, s, "evidence", "nope")
	wantCode(t, e, "usage")
}
