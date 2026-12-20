package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

const successBrief = "# Result\n\n## Outcome\nPassed\n\n## Summary\nSummarize the patch.\n\n## Changes\nAdded a tracked file.\n\n## Evidence\n- https://example.invalid/evidence\n"
const failureBrief = successBrief + "\n## Cause\nThe fixture failed.\n\n## What was tried\nRan the fixture.\n\n## Next time\nCheck the input.\n"
const stepActor = "trooper-" + crewSlug + "-1"

func stepFixture(t *testing.T, steps int, gated bool, checks ...string) (*crew, *missions.App, string) {
	t.Helper()
	c := stubCrew(t)
	c.inRex(t)
	s, h := crewMission(t)
	r := load(t, s, h)
	m := r.Mission
	m.Steps = m.Steps[:steps]
	m.Checkpoints = nil
	if gated {
		m.Checkpoints = []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Merge?"}}
	}
	m.Labels["sorties"], m.Labels["attempts"] = "1", "2"
	m.Steps[0].Labels["harness"], m.Steps[0].Labels["model"] = "pi", "step-model"
	m.Steps[0].Checks = append(m.Steps[0].Checks, checks...)
	_, e := s.EditMission(h, m, r.State.Revision, false)
	must(t, e)
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	return c, s, h
}

func stepCLI(t *testing.T, s *missions.App, actor string, argv ...string) any {
	t.Helper()
	v, e := generalCLI(t, s, append(argv, "--as", actor)...)
	must(t, e)
	return v
}

func stepClaim(t *testing.T, s *missions.App, h, step string) mission.Attempt {
	t.Helper()
	stepCLI(t, s, stepActor, "claim", h, step, "--agent", stepActor)
	return latestRun(t, s, h)
}

func testBrief(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "result.md")
	must(t, os.WriteFile(path, []byte(text), 0600))
	return path
}

func stepFile(t *testing.T, s *missions.App, h, rel string) string {
	t.Helper()
	d, e := s.Files.Dir(h)
	must(t, e)
	return filepath.Join(d, filepath.FromSlash(rel))
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	b, e := os.ReadFile(path)
	must(t, e)
	return string(b)
}

func stepCommit(t *testing.T, cwd, filename, contents string) string {
	t.Helper()
	must(t, os.WriteFile(filepath.Join(cwd, filename), []byte(contents), 0600))
	gitFixture(t, cwd, "add", "--", filename)
	gitFixture(t, cwd, "commit", "-m", "trooper work: "+filename)
	return gitFixture(t, cwd, "rev-parse", "HEAD")
}

func assertNoBranch(t *testing.T, cwd, branch string) {
	t.Helper()
	e := exec.Command("git", "-C", cwd, "show-ref", "--verify", "--quiet", "refs/heads/"+branch).Run()
	if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("expected branch %s to be absent, git show-ref: %v", branch, e)
	}
}

func TestStepBranchFromMissionTip(t *testing.T) {
	for _, b := range []string{"mission/" + crewSlug, "mission/" + crewSlug + "-sortie-2"} {
		t.Run(b, func(t *testing.T) {
			c, s, h := stepFixture(t, 2, false)
			if strings.HasSuffix(b, "-sortie-2") {
				general(t, s, "cancel", h, "--note", "reopen from scratch")
				general(t, s, "reopen", h, "--from", "scratch")
				c.waitCalls(t, "pi", 2)
			}
			rt := load(t, s, h).State.Runtime
			tip := stepCommit(t, rt.Cwd, "tip.txt", "mission tip\n")
			_, e := generalCLI(t, s, "claim", h, "S02", "--agent", stepActor, "--as", stepActor)
			wantCode(t, e, "step_blocked")
			assertNoBranch(t, rt.Cwd, b+"-S02")
			a := stepClaim(t, s, h, "S01")
			if a.Branch != b+"-S01" || a.Cwd != rt.Cwd || gitFixture(t, a.Cwd, "branch", "--show-current") != a.Branch {
				t.Fatalf("expected %s in the same worktree, got %+v", b+"-S01", a)
			}
			if got := gitFixture(t, rt.Cwd, "rev-parse", a.Branch); got != tip || load(t, s, h).State.Steps["S01"].Base != tip || gitFixture(t, a.Cwd, "show", "HEAD:tip.txt") != "mission tip" {
				t.Fatalf("step head and recorded base must match mission tip %s, got %s", tip, got)
			}
		})
	}
}

const tailCommand = `i=1; while [ "$i" -le 23 ]; do printf 'output-%02d\n' "$i"; i=$((i+1)); done`
const secondCommand = `printf 'second-check\n'`

func TestCompleteSquashMerges(t *testing.T) {
	_, s, h := stepFixture(t, 1, false, "cmd:"+tailCommand, "cmd:"+secondCommand)
	a := stepClaim(t, s, h, "S01")
	cwd, b := a.Cwd, load(t, s, h).State.Runtime.Branch
	base := gitFixture(t, cwd, "rev-parse", b)
	stepCommit(t, cwd, "first.txt", "first\n")
	tip := stepCommit(t, cwd, "second.txt", "second\n")
	stepCLI(t, s, "judge-"+crewSlug+"-1", "complete", h, "S01", "--brief", testBrief(t, successBrief))
	if got := gitFixture(t, cwd, "rev-list", "--count", base+".."+b); got != "1" {
		t.Fatalf("mission must gain one squash commit, got %s", got)
	}
	if got := gitFixture(t, cwd, "show", "-s", "--format=%P", b); got != base {
		t.Fatalf("squash parent = %s, want %s", got, base)
	}
	if got := gitFixture(t, cwd, "show", "-s", "--format=%s", b); got != "Build" {
		t.Fatalf("squash title = %q", got)
	}
	if got, want := gitFixture(t, cwd, "rev-parse", b+"^{tree}"), gitFixture(t, cwd, "rev-parse", tip+"^{tree}"); got != want {
		t.Fatalf("merged tree %s != step tree %s", got, want)
	}
	body := gitFixture(t, cwd, "show", "-s", "--format=%b", b)
	assertStepChecks(t, body)
	for _, line := range []string{"Summarize the patch.", "https://example.invalid/evidence"} {
		if !strings.Contains(body, line) {
			t.Errorf("squash body misses %q:\n%s", line, body)
		}
	}
	assertNoBranch(t, cwd, b+"-S01")
	got := load(t, s, h)
	if gitFixture(t, cwd, "branch", "--show-current") != b || got.State.Status != mission.StatusSucceeded || got.State.Sorties[0].Outcome != mission.StatusSucceeded {
		t.Fatalf("last merge must return to mission branch and finish the sortie: %+v", got.State)
	}
	if contents := fileText(t, stepFile(t, s, h, a.Artifact)); !strings.Contains(contents, "## Checks\n") {
		t.Errorf("stored briefing missing generated checks:\n%s", contents)
	}
}

func assertStepChecks(t *testing.T, text string) {
	t.Helper()
	start := strings.Index(text, tailCommand)
	second := strings.Index(text, secondCommand)
	if start < 0 || second <= start {
		t.Fatalf("expected both check commands in order:\n%s", text)
	}
	first := text[start:second]
	if !strings.Contains(first, "Verdict: passed") {
		t.Errorf("first check misses its verdict:\n%s", first)
	}
	for i := 4; i <= 23; i++ {
		if line := fmt.Sprintf("output-%02d\n", i); !strings.Contains(first, line) {
			t.Errorf("first check misses %q:\n%s", line, first)
		}
	}
	for _, line := range []string{"output-01", "output-02", "output-03"} {
		if strings.Contains(first, line) {
			t.Errorf("first check exceeds a 20-line output tail:\n%s", first)
		}
	}
	if later := text[second+len(secondCommand):]; !strings.Contains(later, "passed") || !strings.Contains(later, "second-check") {
		t.Errorf("second check misses its verdict or output:\n%s", later)
	}
}

func TestMergeWaitsForCheckpoint(t *testing.T) {
	for _, verb := range []string{"accept", "retry", "define-then-retry", "drop-checkpoint-then-retry"} {
		t.Run(verb, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "check-runs")
			c, s, h := stepFixture(t, 2, true, "cmd:echo once >> "+missions.ShellQuote(marker))
			a := stepClaim(t, s, h, "S01")
			b := load(t, s, h).State.Runtime.Branch
			base := gitFixture(t, a.Cwd, "rev-parse", b)
			tip := stepCommit(t, a.Cwd, "checkpoint.txt", "work under review\n")
			stepCLI(t, s, stepActor, "complete", h, "S01", "--brief", testBrief(t, successBrief))
			waiting := load(t, s, h)
			if waiting.State.Pending != "C01" || waiting.State.Status != mission.StatusWaiting || gitFixture(t, a.Cwd, "rev-parse", b) != base || gitFixture(t, a.Cwd, "rev-parse", b+"-S01") != tip {
				t.Fatalf("complete must keep the checkpoint unmerged: %+v", waiting.State)
			}
			_, e := generalCLI(t, s, "claim", h, "S02", "--agent", stepActor, "--as", stepActor)
			wantCode(t, e, "review_pending")
			p := stepFile(t, s, h, a.Artifact)
			original := fileText(t, p)
			if verb == "accept" {
				must(t, os.WriteFile(p, []byte(original+"changed\n"), 0600))
				_, e = generalCLI(t, s, "accept", h, "C01", "--note", "reviewed", "--as", "general")
				wantCode(t, e, "evidence_changed")
				must(t, os.WriteFile(p, []byte(original), 0600))
				stepCommit(t, a.Cwd, "unchecked.txt", "unchecked change\n")
				_, e = generalCLI(t, s, "accept", h, "C01", "--note", "reviewed", "--as", "general")
				wantCode(t, e, "evidence_changed")
				if gitFixture(t, a.Cwd, "rev-parse", b) != base {
					t.Fatal("refused acceptance changed the mission branch")
				}
				gitFixture(t, a.Cwd, "reset", "--hard", tip)
				general(t, s, "accept", h, "C01", "--note", "reviewed")
				if gitFixture(t, a.Cwd, "rev-list", "--count", base+".."+b) != "1" || gitFixture(t, a.Cwd, "show", b+":checkpoint.txt") != "work under review" || fileText(t, marker) != "once\n" {
					t.Fatal("accept must merge the checked change without running checks again")
				}
				assertNoBranch(t, a.Cwd, b+"-S01")
				next := stepClaim(t, s, h, "S02")
				if next.Branch != b+"-S02" || load(t, s, h).State.Steps["S02"].Base != gitFixture(t, a.Cwd, "rev-parse", b) {
					t.Fatal("next step must start from the accepted commit")
				}
				stepCLI(t, s, stepActor, "complete", h, "S02", "--brief", testBrief(t, successBrief))
				if current := load(t, s, h); current.State.Status != mission.StatusSucceeded || current.State.Checkpoints["C01"].Status != "accepted" {
					t.Fatal("last merge must succeed without invalidating the earlier accepted checkpoint")
				}
				return
			}
			if verb == "define-then-retry" || verb == "drop-checkpoint-then-retry" {
				m := waiting.Mission
				if verb == "define-then-retry" {
					m.Steps[0].Title = "Edited while unmerged"
				} else {
					m.Checkpoints = nil
				}
				brief, e := vaultfs.Markdown(m, m.Body)
				must(t, e)
				general(t, s, "define", h, "--file", testBrief(t, string(brief)))
				if r := load(t, s, h); r.Mission.Steps[0].Title != m.Steps[0].Title || r.State.Pending != "" || mission.Merged(r.Mission, r.State, "S01") || len(r.Mission.Checkpoints) != len(m.Checkpoints) {
					t.Fatalf("define must edit the unmerged step without merging it: %+v", r.State)
				}
			}
			stepCLI(t, s, crewCaptain, "retry", h, "S01", "--note", "Change the checkpoint work")
			c.waitCalls(t, "pi", 2)
			if r := load(t, s, h); r.State.Pending != "" || r.State.Steps["S01"].Attempts != 2 || fileText(t, p) != original || gitFixture(t, a.Cwd, "rev-parse", b+"-S01") != base {
				t.Fatalf("retry must discard the unmerged Git change but keep checked evidence: %+v", r.State)
			}
		})
	}
}

func TestBriefingRequired(t *testing.T) {
	for _, verb := range []string{"complete", "fail"} {
		t.Run(verb, func(t *testing.T) {
			_, s, h := stepFixture(t, 1, false, "cmd:"+tailCommand, "cmd:"+secondCommand)
			a := stepClaim(t, s, h, "S01")
			_, e := generalCLI(t, s, verb, h, "S01", "--as", stepActor)
			if e == nil || !strings.Contains(e.Error(), "--brief") {
				t.Fatalf("%s without --brief: %v", verb, e)
			}
			_, e = generalCLI(t, s, verb, h, "S01", "--brief", testBrief(t, "## Outcome\nSomething\n"), "--as", stepActor)
			if e == nil {
				t.Fatal("incomplete briefing was accepted")
			}
			missing := []string{"Summary", "Changes", "Evidence"}
			body := successBrief
			if verb == "fail" {
				missing = append(missing, "Cause", "What was tried", "Next time")
				body = failureBrief
			}
			for _, name := range missing {
				if !strings.Contains(e.Error(), name) {
					t.Errorf("error does not name missing section %q: %v", name, e)
				}
			}
			if r := load(t, s, h); r.State.Active != a.ID || len(r.State.Attempts[0].Verifications) != 0 {
				t.Fatal("malformed briefings must not run checks or end the claim")
			}
			source := body + "\n## Checks\nforged verdict\n"
			p := testBrief(t, source)
			stepCLI(t, s, stepActor, verb, h, "S01", "--brief", p)
			result := fileText(t, stepFile(t, s, h, a.Artifact))
			if fileText(t, p) != source || strings.Contains(result, "forged verdict") || strings.Count(result, "## Checks\n") != 1 {
				t.Fatalf("CLI must replace untrusted check results in the vault copy only:\n%s", result)
			}
			assertStepChecks(t, result)
		})
	}
}

func TestStepRetryResets(t *testing.T) {
	c, s, h := stepFixture(t, 1, false)
	before := load(t, s, h)
	cwd, b := before.State.Runtime.Cwd, before.State.Runtime.Branch
	base := stepCommit(t, cwd, "base.txt", "mission tree\n")
	brief := testBrief(t, failureBrief)
	t.Setenv("REX_BLOCK", c.block("captain "+crewSlug))
	t.Setenv("FAKE_TROOPER", `printf 'not merged\n' > work.txt; git add work.txt && git commit -m bad && mission fail S01 --brief `+missions.ShellQuote(brief))
	stepCLI(t, s, crewCaptain, "run", h, "S01")
	c.waitCalls(t, "pi", 2)
	waitFor(t, "first stub to end its attempt", func() bool { return !mission.Active(latestRun(t, s, h)) })
	old := latestRun(t, s, h)
	if old.Status != "failed" {
		t.Fatalf("stub fail exited without recording failure: %+v", old.Events)
	}
	oldArtifact := fileText(t, stepFile(t, s, h, old.Artifact))
	oldTranscript := fileText(t, stepFile(t, s, h, old.Transcript))
	if got := gitFixture(t, cwd, "show", b+"-S01:work.txt"); got != "not merged" {
		t.Fatalf("first stub did not commit its work: %s", got)
	}
	missionPath := stepFile(t, s, h, "mission.md")
	missionText := fileText(t, missionPath)
	t.Setenv("FAKE_TROOPER", `git rev-parse HEAD > "${MISSION_BRIEF}.head"; git rev-parse HEAD^{tree} > "${MISSION_BRIEF}.tree"; mission fail S01 --brief `+missions.ShellQuote(brief))
	c.inRex(t)
	stepCLI(t, s, "general", "retry", h, "S01", "--note", "Check retry input")
	calls := c.waitCalls(t, "pi", 3)
	waitFor(t, "final stub to fail", func() bool { return load(t, s, h).State.Status == mission.StatusFailed })
	r := load(t, s, h)
	fresh := r.State.Attempts[1]
	call := calls[2]
	if len(r.State.Attempts) != 2 || r.State.Steps["S01"].Attempts != 2 || fresh.ID == old.ID || fresh.SessionID == old.SessionID || call.flag("--session") != fresh.SessionID || call.flag("--model") != "step-model" || call.has("-p") || call.Env["MISSION_RUN"] != fresh.ID || call.Env["MISSION_ACTOR"] != "trooper-"+crewSlug+"-2" {
		t.Fatalf("retry should spend one attempt and start a fresh, label-configured stub: %+v %+v", fresh, call)
	}
	briefPath := call.Env["MISSION_BRIEF"]
	if call.Argv[len(call.Argv)-1] != "@"+briefPath || !strings.Contains(fileText(t, briefPath), "## What to do differently\n\nCheck retry input\n") {
		t.Fatalf("retry must supply the new brief with the note: %q", call.Argv)
	}
	if got := strings.TrimSpace(fileText(t, briefPath+".head")); got != base || strings.TrimSpace(fileText(t, briefPath+".tree")) != gitFixture(t, cwd, "rev-parse", base+"^{tree}") || gitFixture(t, cwd, "rev-parse", b+"-S01") != base {
		t.Fatalf("retry did not start from the exact base %s, got %s", base, got)
	}
	if got := c.rexArgs("session.new_layer"); len(got) != 2 || got[1]["window_id"] != c.window("captain "+crewSlug) || c.rexArgs("session.set_layer_state")[1]["state"] != "minimized" {
		t.Fatalf("retry must float minimized in the captain's tab: %+v", got)
	}
	if r.State.SpecHash != before.State.SpecHash || fresh.SpecHash != old.SpecHash || fileText(t, missionPath) != missionText || fileText(t, stepFile(t, s, h, old.Artifact)) != oldArtifact || fileText(t, stepFile(t, s, h, old.Transcript)) != oldTranscript {
		t.Fatal("retry changed the old briefing, transcript or mission brief")
	}
	if len(r.State.Sorties) != 1 || r.State.Sorties[0].Outcome != mission.StatusFailed || r.State.Sorties[0].Ended == "" {
		t.Fatalf("the final fail must end the last sortie: %+v", r.State.Sorties)
	}
	_, e := generalCLI(t, s, "retry", h, "S01", "--note", "no attempts remain", "--as", "general")
	wantCode(t, e, "attempts_spent")
	if len(c.rexArgs("session.new_layer")) != 2 || len(load(t, s, h).State.Attempts) != 2 {
		t.Fatal("refused retry created a new attempt or float")
	}
}

func TestRetryRefusesLiveClaim(t *testing.T) {
	c, s, h := stepFixture(t, 1, false)
	a := stepClaim(t, s, h, "S01")
	tip := stepCommit(t, a.Cwd, "held.txt", "holder work\n")
	must(t, s.Beats.Beat(a.ID, time.Now()))
	_, e := generalCLI(t, s, "retry", h, "S01", "--note", "a note", "--as", stepActor)
	wantCode(t, e, "forbidden")
	_, e = generalCLI(t, s, "retry", h, "S01", "--note", "a note", "--as", "commander")
	wantCode(t, e, "claim_held")
	if !strings.Contains(e.Error(), a.Agent) || !strings.Contains(e.Error(), a.ID) || gitFixture(t, a.Cwd, "rev-parse", "HEAD") != tip || len(c.floats()) != 0 || load(t, s, h).State.Steps["S01"].Attempts != 1 {
		t.Fatalf("retry must name the holder and leave its work alone: %v", e)
	}
	must(t, s.Beats.Beat(a.ID, time.Now().Add(-2*missions.LiveWindow)))
	stepCLI(t, s, "commander", "retry", h, "S01", "--note", "The heartbeat is stale")
	c.waitCalls(t, "pi", 2)
	r := load(t, s, h)
	if len(r.State.Attempts) != 2 || r.State.Attempts[0].ID != a.ID || mission.Active(r.State.Attempts[0]) || r.State.Steps["S01"].Attempts != 2 || len(c.floats()) != 1 {
		t.Fatalf("commander must be able to end a stale claim and start one attempt: %+v", r.State)
	}
	_, e = generalCLI(t, s, "heartbeat", h, "--attempt", a.ID, "--as", stepActor)
	wantCode(t, e, "claim_lost")
}
