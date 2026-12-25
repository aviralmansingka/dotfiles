package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/ghpulls"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const fakeGH = `#!/bin/sh
echo "$*" >> "$FAKE_GH/calls"
if [ -e "$FAKE_GH/down" ]; then echo 'gh: HTTP 502' >&2; exit 1; fi
case "$*" in
*"--method POST"*)
	n=$(ls "$FAKE_GH" | grep -c '^opened-')
	cat > "$FAKE_GH/opened-$n.json"
	pull='{"html_url":"https://github.com/acme/widgets/pull/7","number":7,"state":"open","head":{"sha":"x"}}'
	echo "[$pull]" > "$FAKE_GH/pulls.json"
	if [ -e "$FAKE_GH/raced" ]; then echo '{"errors":[{"message":"A pull request already exists"}]}'; echo 'gh: HTTP 422' >&2; exit 1; fi
	echo "$pull" ;;
*) cat "$FAKE_GH/pulls.json" 2>/dev/null || echo '[]' ;;
esac
`

const pullURL = "https://github.com/acme/widgets/pull/7"

type fakeHub struct{ dir, origin string }

func pullFixture(t *testing.T, steps int, gated bool) (*app, string, fakeHub) {
	t.Helper()
	_, s, h := stepFixture(t, steps, gated, "cmd:true")
	hub := fakeHub{dir: t.TempDir(), origin: filepath.Join(t.TempDir(), "acme", "widgets.git")}
	bin := t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_GH", hub.dir)
	must(t, os.MkdirAll(hub.origin, 0o755))
	gitFixture(t, hub.origin, "init", "--bare", "-b", "main")
	cwd := load(t, s, h).State.Runtime.Cwd
	gitFixture(t, cwd, "remote", "add", "origin", hub.origin)
	return s, h, hub
}

func (f fakeHub) touch(t *testing.T, name, text string) {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(f.dir, name), []byte(text), 0o600))
}

func (f fakeHub) opened(t *testing.T) []map[string]string {
	t.Helper()
	files, e := filepath.Glob(filepath.Join(f.dir, "opened-*.json"))
	must(t, e)
	var out []map[string]string
	for _, file := range files {
		var draft map[string]string
		must(t, json.Unmarshal([]byte(fileText(t, file)), &draft))
		out = append(out, draft)
	}
	return out
}

func finishStep(t *testing.T, s *app, h, step string) any {
	t.Helper()
	a := stepClaim(t, s, h, step)
	stepCommit(t, a.Cwd, step+".txt", step+"\n")
	return stepCLI(t, s, stepActor, "complete", h, step, "--brief", testBrief(t, successBrief))
}

func missionEvents(t *testing.T, s *app, h, event string) []bus.Message {
	t.Helper()
	b, e := s.Bus()
	must(t, e)
	got, e := b.Read(t.Context(), bus.ReadFilter{Channel: "m/" + h, Labels: map[string]string{"mission.event": event}, Limit: 100})
	must(t, e)
	return got
}

func TestLastStepOpensOnePullRequest(t *testing.T) {
	s, h, hub := pullFixture(t, 2, false)
	finishStep(t, s, h, "S01")
	if len(hub.opened(t)) != 0 {
		t.Fatal("a pull request opened before the last step")
	}
	out := asMap(t, finishStep(t, s, h, "S02"))
	r := load(t, s, h)
	if r.State.Status != mission.StatusSucceeded || r.State.PullRequestURL() != pullURL || r.State.PullRequest.Number != 7 {
		t.Fatalf("ledger lacks the pull request: %s %+v", r.State.Status, r.State.PullRequest)
	}
	if pr, _ := out["pull_request"].(map[string]any); pr["url"] != pullURL {
		t.Fatalf("complete does not report the link: %v", out)
	}
	branch := r.State.Runtime.Branch
	if local, pushed := gitFixture(t, r.State.Runtime.Cwd, "rev-parse", branch), gitFixture(t, hub.origin, "rev-parse", branch); local != pushed {
		t.Fatalf("pushed %s, want %s", pushed, local)
	}
	opened := hub.opened(t)
	if len(opened) != 1 {
		t.Fatalf("opened %d pull requests", len(opened))
	}
	want := map[string]string{"title": "Lifecycle crew", "head": branch, "base": "main", "body": `Exercise sorties with stub crews

## S01: Build

Summarize the patch.

**Checks**

- ` + "`nonempty-artifact`" + `: passed
- ` + "`true`" + `: passed

**Evidence**

- https://example.invalid/evidence

## S02: Ship

Summarize the patch.

**Checks**

- ` + "`nonempty-artifact`" + `: passed

**Evidence**

- https://example.invalid/evidence
`}
	for key, value := range want {
		if opened[0][key] != value {
			t.Errorf("%s =\n%s\nwant\n%s", key, opened[0][key], value)
		}
	}
	list := strings.Join(humanLines(general(t, s, "list"), nil), "\n")
	if !strings.Contains(list, pullURL) {
		t.Errorf("mission list lacks the link: %s", list)
	}
	if got := missionEvents(t, s, h, "pull-request"); len(got) != 1 || !strings.Contains(got[0].Text, pullURL) || got[0].Labels["kind"] == "event" {
		t.Errorf("channel posts: %+v", got)
	}
	if again := asMap(t, general(t, s, "pr", h)); again["already"] != true || again["url"] != pullURL || len(hub.opened(t)) != 1 {
		t.Errorf("a second run opened another: %v", again)
	}
}

func TestAcceptOpensOnceAndReplaysFindIt(t *testing.T) {
	s, h, hub := pullFixture(t, 1, true)
	finishStep(t, s, h, "S01")
	if len(hub.opened(t)) != 0 {
		t.Fatal("a pull request opened before the checkpoint was accepted")
	}
	accept := func() string {
		return strings.Join(humanLines(general(t, s, "accept", h, "C01", "--note", "Looks right"), nil), "\n")
	}
	if line := accept(); !strings.Contains(line, pullURL) {
		t.Fatalf("accept does not name the link: %s", line)
	}
	_, e := s.ledger().Update(h, func(r *mission.Record) error {
		r.State.PullRequest = nil
		return nil
	})
	must(t, e)
	accept()
	if r := load(t, s, h); r.State.PullRequestURL() != pullURL || len(hub.opened(t)) != 1 {
		t.Fatalf("replayed acceptance: %+v, opened %d", r.State.PullRequest, len(hub.opened(t)))
	}
}

func TestPullRequestFailureKeepsSuccessAndNamesTheRetry(t *testing.T) {
	retry := "mission pr dotfiles/" + crewSlug
	for name, broken := range map[string]struct {
		breakIt, fix func(*testing.T, fakeHub)
		reason       string
	}{
		"push": {
			func(t *testing.T, f fakeHub) { must(t, os.Rename(f.origin, f.origin+".gone")) },
			func(t *testing.T, f fakeHub) { must(t, os.Rename(f.origin+".gone", f.origin)) }, "git push origin"},
		"github": {
			func(t *testing.T, f fakeHub) { f.touch(t, "down", "") },
			func(t *testing.T, f fakeHub) { must(t, os.Remove(filepath.Join(f.dir, "down"))) }, "HTTP 502"},
	} {
		t.Run(name, func(t *testing.T) {
			s, h, hub := pullFixture(t, 1, false)
			broken.breakIt(t, hub)
			out := asMap(t, finishStep(t, s, h, "S01"))
			r := load(t, s, h)
			if r.State.Status != mission.StatusSucceeded || !r.State.PullRequestFailed() || !strings.Contains(r.State.PullRequest.Error, broken.reason) {
				t.Fatalf("failure not recorded: %s %+v", r.State.Status, r.State.PullRequest)
			}
			if out["next_command"] != retry {
				t.Errorf("next command %v, want %s", out["next_command"], retry)
			}
			if list := strings.Join(humanLines(general(t, s, "list"), nil), "\n"); !strings.Contains(list, retry) {
				t.Errorf("mission list lacks the retry: %s", list)
			}
			posts := missionEvents(t, s, h, "pull-request-failed")
			if len(posts) != 1 || !strings.Contains(posts[0].Text, retry) || len(posts[0].Mentions) != 1 {
				t.Errorf("failure posts: %+v", posts)
			}
			if _, e := generalCLI(t, s, "pr", h, "--as", "general"); e == nil {
				t.Error("a retry against the same failure passed")
			}
			broken.fix(t, hub)
			general(t, s, "pr", h)
			r = load(t, s, h)
			if r.State.PullRequestURL() != pullURL || r.State.PullRequest.Error != "" || len(hub.opened(t)) != 1 {
				t.Fatalf("retry: %+v, opened %d", r.State.PullRequest, len(hub.opened(t)))
			}
		})
	}
}

func TestPullRequestOpenedByAnotherProcessIsRecorded(t *testing.T) {
	s, h, hub := pullFixture(t, 1, false)
	hub.touch(t, "raced", "")
	finishStep(t, s, h, "S01")
	if r := load(t, s, h); r.State.PullRequestURL() != pullURL {
		t.Fatalf("raced open: %+v", r.State.PullRequest)
	}
}

func TestOnlyOpenOrIdenticalPullRequestsCount(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_GH", dir)
	hub := fakeHub{dir: dir}
	for name, c := range map[string]struct {
		pulls string
		want  int
	}{
		"none":              {`[]`, 0},
		"old merged branch": {`[{"number":1,"state":"closed","head":{"sha":"old"}}]`, 0},
		"same tip":          {`[{"number":2,"state":"closed","head":{"sha":"tip"}}]`, 2},
		"open wins":         {`[{"number":2,"state":"closed","head":{"sha":"tip"}},{"number":3,"state":"open","head":{"sha":"old"}}]`, 3},
	} {
		hub.touch(t, "pulls.json", c.pulls)
		got, e := ghpulls.CLI{}.Find(t.Context(), "git@github.com:acme/widgets.git", "mission/x", "main", "tip")
		must(t, e)
		if number := 0; got != nil {
			number = got.Number
			if number != c.want {
				t.Errorf("%s: found #%d, want #%d", name, number, c.want)
			}
		} else if c.want != 0 {
			t.Errorf("%s: found none, want #%d", name, c.want)
		}
	}
	if calls := fileText(t, filepath.Join(dir, "calls")); !strings.Contains(calls, "repos/acme/widgets/pulls?") || !strings.Contains(calls, "head=acme%3Amission%2Fx") {
		t.Errorf("calls: %s", calls)
	}
}

func TestPullRequestNeedsASucceededMissionWithABranch(t *testing.T) {
	s, h, _ := pullFixture(t, 1, false)
	_, e := generalCLI(t, s, "pr", h, "--as", "general")
	wantCode(t, e, "not_succeeded")
	_, e = generalCLI(t, s, "pr", h, "--as", stepActor)
	wantCode(t, e, "forbidden")
}

func TestMissionWithoutOriginSucceedsQuietly(t *testing.T) {
	s, h, hub := pullFixture(t, 1, false)
	gitFixture(t, load(t, s, h).State.Runtime.Cwd, "remote", "remove", "origin")
	finishStep(t, s, h, "S01")
	if r := load(t, s, h); r.State.Status != mission.StatusSucceeded || r.State.PullRequest != nil || len(hub.opened(t)) != 0 {
		t.Fatalf("%s %+v", r.State.Status, r.State.PullRequest)
	}
}

func TestPullRequestUsesTheTemplateHeadings(t *testing.T) {
	s, h, hub := pullFixture(t, 1, false)
	a := stepClaim(t, s, h, "S01")
	must(t, os.MkdirAll(filepath.Join(a.Cwd, ".github"), 0o755))
	stepCommit(t, a.Cwd, ".github/pull_request_template.md", "<!-- say why -->\n## Why\n\n## Changes\n\n```\n# not a heading\n```\n\n## Testing\n- [ ] ran it\n\n## Rollback\n")
	stepCLI(t, s, stepActor, "complete", h, "S01", "--brief", testBrief(t, successBrief))
	body := hub.opened(t)[0]["body"]
	last := -1
	for _, want := range []string{"## Why\n\nExercise sorties", "## Changes\n\n### S01: Build\n\nSummarize the patch.", "## Testing\n\nS01 Build\n\n- `nonempty-artifact`: passed", "## Rollback\n\nSee the mission steps"} {
		at := strings.Index(body, want)
		if at <= last {
			t.Fatalf("missing or misplaced %q in:\n%s", want, body)
		}
		last = at
	}
	for _, gone := range []string{"say why", "not a heading", "ran it"} {
		if strings.Contains(body, gone) {
			t.Errorf("body keeps %q", gone)
		}
	}
}
