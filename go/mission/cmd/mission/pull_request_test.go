package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/ghpulls"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/review"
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
	if r.State.Status != mission.StatusMerging || r.State.PullRequestURL() != pullURL || r.State.PullRequest.Number != 7 {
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

func TestPullRequestFailureKeepsTheMissionMergingAndNamesTheRetry(t *testing.T) {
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
			if r.State.Status != mission.StatusMerging || !r.State.PullRequestFailed() || !strings.Contains(r.State.PullRequest.Error, broken.reason) {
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

func TestPullRequestNeedsAFinishedBranch(t *testing.T) {
	s, h, _ := pullFixture(t, 1, false)
	_, e := generalCLI(t, s, "pr", h, "--as", "general")
	wantCode(t, e, "not_merging")
	_, e = generalCLI(t, s, "pr", h, "--as", stepActor)
	wantCode(t, e, "forbidden")
}

func commitOnMain(t *testing.T, hub fakeHub, file, text string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "elsewhere")
	gitFixture(t, t.TempDir(), "clone", "-q", hub.origin, dir)
	gitFixture(t, dir, "config", "user.name", "t")
	gitFixture(t, dir, "config", "user.email", "t@example.invalid")
	stepCommit(t, dir, file, text)
	gitFixture(t, dir, "push", "-q", "origin", "HEAD:main")
}

func TestAFixStepBringsMainIntoTheSamePullRequest(t *testing.T) {
	for name, asked := range map[string]bool{"merging": false, "with an unanswered question": true} {
		t.Run(name, func(t *testing.T) { fixStepBringsMainIn(t, asked) })
	}
}

func fixStepBringsMainIn(t *testing.T, asked bool) {
	s, h, hub := pullFixture(t, 1, false)
	cwd := load(t, s, h).State.Runtime.Cwd
	gitFixture(t, cwd, "push", "-q", "origin", "HEAD:main")
	finishStep(t, s, h, "S01")
	commitOnMain(t, hub, "S01.txt", "theirs\n")
	r := load(t, s, h)
	branch := r.State.Runtime.Branch
	first := gitFixture(t, hub.origin, "rev-parse", branch)
	setState(t, s, h, func(r *mission.Record) {
		r.LookedAt(mission.PullLook{Head: first, Detail: "conflicts with main", Troubles: []mission.Trouble{mission.TroubleConflict}, Reasons: []string{"It conflicts with main."}})
	})

	captain, after := "captain-"+crewSlug, mission.StatusMerging
	if asked {
		stepCLI(t, s, captain, "ask", h, "--text", "Please merge it", "--to", "commander")
		after = mission.StatusWaiting
	}
	for actor, code := range map[string]string{"captain-other": "forbidden", stepActor: "forbidden", "general": "forbidden"} {
		_, e := generalCLI(t, s, "fix", h, "--text", "Take main in", "--as", actor)
		wantCode(t, e, code)
	}
	v := asMap(t, stepCLI(t, s, captain, "fix", h, "--text", "Take main in"))
	if v["step"] != "S02" {
		t.Fatalf("fix: %v", v)
	}
	r = load(t, s, h)
	if st := r.Mission.Steps[1]; r.State.Status != mission.StatusRunning || r.MergeWait() != "fixing a conflict" || st.Title != "Fix: Take main in" {
		t.Fatalf("%s %q %+v", r.State.Status, r.MergeWait(), st)
	}
	_, e := generalCLI(t, s, "fix", h, "--text", "Again", "--as", captain)
	wantCode(t, e, "invalid_move")

	a := stepClaim(t, s, h, "S02")
	gitFixture(t, a.Cwd, "fetch", "-q", "origin")
	if out, e := exec.Command("git", "-C", a.Cwd, "merge", "origin/main").CombinedOutput(); e == nil {
		t.Fatalf("the branches do not conflict: %s", out)
	}
	stepCommit(t, a.Cwd, "S01.txt", "both\n")
	stepCLI(t, s, stepActor, "complete", h, "S02", "--brief", testBrief(t, successBrief))

	r = load(t, s, h)
	if r.State.Status != after || r.State.PullRequestURL() != pullURL || len(hub.opened(t)) != 1 {
		t.Fatalf("%s %+v, opened %d", r.State.Status, r.State.PullRequest, len(hub.opened(t)))
	}
	pushed := gitFixture(t, hub.origin, "rev-parse", branch)
	if local := gitFixture(t, cwd, "rev-parse", branch); local != pushed || pushed == first {
		t.Fatalf("pushed %s, local %s, first %s", pushed, local, first)
	}
	gitFixture(t, hub.origin, "merge-base", "--is-ancestor", "main", pushed)
	gitFixture(t, hub.origin, "merge-base", "--is-ancestor", first, pushed)
	if got := gitFixture(t, hub.origin, "show", pushed+":S01.txt"); got != "both" {
		t.Fatalf("the pushed file holds %q", got)
	}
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

func TestAMergingCaptainAsksAndGoesOnWithTheAnswer(t *testing.T) {
	for name, fixing := range map[string]bool{"while it waits": false, "during a fix": true} {
		t.Run(name, func(t *testing.T) { captainGoesOnWithTheAnswer(t, fixing) })
	}
}

func captainGoesOnWithTheAnswer(t *testing.T, fixing bool) {
	s, h, _ := pullFixture(t, 1, false)
	finishStep(t, s, h, "S01")
	receipt := stepCLI(t, s, "captain-"+crewSlug, "ask", h, "--text", "Who merges this?", "--to", "general").(review.AskReceipt)
	if r := load(t, s, h); r.State.Status != mission.StatusWaiting || !r.AwaitsMerge() {
		t.Fatalf("after the question: %s", r.State.Status)
	}
	after := mission.StatusMerging
	if fixing {
		stepCLI(t, s, "captain-"+crewSlug, "fix", h, "--text", "Take main in")
		stepClaim(t, s, h, "S02")
		after = mission.StatusRunning
	}
	dir, e := s.Store.Dir(h)
	must(t, e)
	args, e := parseArgs([]string{"holotable", "--state-dir", filepath.Dir(filepath.Dir(filepath.Dir(dir)))})
	must(t, e)
	b, e := s.Bus()
	must(t, e)
	_, e = decisionBus{Store: b, Args: args}.Post(t.Context(), bus.PostInput{Author: ledger.User(), Re: receipt.Message.ID, Text: "I do, merge it."})
	must(t, e)
	r := load(t, s, h)
	if r.State.Status != after || r.State.Question != "" {
		t.Fatalf("after the answer: %s", r.State.Status)
	}
	captain, e := ledger.Actor(ledger.CaptainName(r))
	must(t, e)
	answers, e := b.Read(t.Context(), bus.ReadFilter{Channel: "m/" + h, Labels: map[string]string{"kind": "answer"}, Limit: 10})
	must(t, e)
	if len(answers) != 1 || !slices.Contains(answers[0].Mentions, captain) {
		t.Fatalf("the captain is not told: %+v", answers)
	}
}

func TestAMissionThatSucceededBeforeStaysSucceeded(t *testing.T) {
	s, gh, h := trackedFixture(t)
	gh.OpenPull(1401, "Old")
	succeedWithPull(t, s, gh, h, 1401)
	syncOnce(t, s)
	if r := load(t, s, h); r.State.Status != mission.StatusSucceeded || r.State.Merge != nil {
		t.Fatalf("%s %+v", r.State.Status, r.State.Merge)
	}
}
