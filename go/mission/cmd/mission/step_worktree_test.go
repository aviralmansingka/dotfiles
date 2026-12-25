package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/domain/mission"
)

func parallelFixture(t *testing.T, gated string, checks ...string) (*crew, *app, string) {
	t.Helper()
	c := stubCrew(t)
	c.inRex(t)
	s, h := crewMission(t)
	r := load(t, s, h)
	m := r.Mission
	left := m.Steps[0]
	left.ID, left.Title, left.Needs, left.Checks = "S01", "Left", mission.Needs{}, checks
	left.Labels["harness"] = "pi"
	right := left
	right.ID, right.Title = "S02", "Right"
	join := left
	join.ID, join.Title, join.Needs = "S03", "Join", mission.Needs{"S01", "S02"}
	m.Steps, m.Checkpoints = []mission.Step{left, right, join}, nil
	if gated != "" {
		m.Checkpoints = []mission.Checkpoint{{ID: "C01", After: gated, Kind: "human", Question: "Merge?"}}
	}
	m.Labels["attempts"] = "2"
	_, e := s.definer().EditMission(h, m, r.State.Revision, false)
	must(t, e)
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	return c, s, h
}

func completeStep(t *testing.T, s *app, h, step string) error {
	t.Helper()
	_, e := generalCLI(t, s, "complete", h, step, "--brief", testBrief(t, successBrief), "--as", stepActor)
	return e
}

func TestParallelStepsMergeBack(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	_, s, h := parallelFixture(t, "", "cmd:ls >> "+ledger.ShellQuote(runs))
	rt := load(t, s, h).State.Runtime
	left, right := stepClaim(t, s, h, "S01"), stepClaim(t, s, h, "S02")
	for _, a := range []mission.Attempt{left, right} {
		if a.Cwd != rt.Cwd+"-"+a.Step || a.Branch != rt.Branch+"-"+a.Step || gitFixture(t, a.Cwd, "branch", "--show-current") != a.Branch {
			t.Fatalf("%s works in %s on %s", a.Step, a.Cwd, a.Branch)
		}
	}
	stepCommit(t, left.Cwd, "left.txt", "left\n")
	stepCommit(t, right.Cwd, "right.txt", "right\n")
	must(t, completeStep(t, s, h, "S01"))
	must(t, os.Remove(runs))
	must(t, completeStep(t, s, h, "S02"))
	if seen := fileText(t, runs); !strings.Contains(seen, "left.txt") || !strings.Contains(seen, "right.txt") {
		t.Fatalf("S02's checks did not see the merged work:\n%s", seen)
	}
	if got := gitFixture(t, rt.Cwd, "log", "--format=%s", "--first-parent", "-2"); got != "Right\nLeft" {
		t.Fatalf("mission commits = %q", got)
	}
	for _, name := range []string{"left.txt", "right.txt"} {
		if fileText(t, filepath.Join(rt.Cwd, name)) == "" {
			t.Fatalf("%s is missing from the mission worktree", name)
		}
	}
	if parents := gitFixture(t, rt.Cwd, "show", "-s", "--format=%P"); strings.Contains(parents, " ") {
		t.Fatalf("a step landed as a merge commit: %s", parents)
	}
	assertNoBranch(t, rt.Cwd, left.Branch)
	assertNoBranch(t, rt.Cwd, right.Branch)
	join := stepClaim(t, s, h, "S03")
	if fileText(t, filepath.Join(join.Cwd, "left.txt")) != "left\n" || fileText(t, filepath.Join(join.Cwd, "right.txt")) != "right\n" {
		t.Fatal("the join does not start from both halves")
	}
	must(t, completeStep(t, s, h, "S03"))
	if r := load(t, s, h); r.State.Status != mission.StatusSucceeded {
		t.Fatalf("mission is %s", r.State.Status)
	}
}

func TestStepsFinishingTogetherBothLand(t *testing.T) {
	_, s, h := parallelFixture(t, "", "cmd:sleep 0.2")
	rt := load(t, s, h).State.Runtime
	done := make(chan error)
	for _, step := range []string{"S01", "S02"} {
		stepCommit(t, stepClaim(t, s, h, step).Cwd, step+".txt", step+"\n")
	}
	brief := testBrief(t, successBrief)
	for _, step := range []string{"S01", "S02"} {
		go func() {
			_, e := generalCLI(t, s, "complete", h, step, "--brief", brief, "--as", stepActor)
			done <- e
		}()
	}
	must(t, <-done)
	must(t, <-done)
	if got := gitFixture(t, rt.Cwd, "ls-files", "S0*"); got != "S01.txt\nS02.txt" || gitFixture(t, rt.Cwd, "status", "--porcelain") != "" {
		t.Fatalf("mission branch holds %q", got)
	}
	wantRows(t, s, h, "S01 passed", "S02 passed", "S03 ready")
}

func TestConflictKeepsTheClaim(t *testing.T) {
	_, s, h := parallelFixture(t, "")
	rt := load(t, s, h).State.Runtime
	left, right := stepClaim(t, s, h, "S01"), stepClaim(t, s, h, "S02")
	stepCommit(t, left.Cwd, "same.txt", "left\n")
	stepCommit(t, right.Cwd, "same.txt", "right\n")
	must(t, completeStep(t, s, h, "S01"))
	tip := gitFixture(t, rt.Cwd, "rev-parse", "HEAD")
	e := completeStep(t, s, h, "S02")
	wantCode(t, e, "merge_conflict")
	for _, want := range []string{"S02", "same.txt", "git -C " + right.Cwd + " merge " + rt.Branch} {
		if !strings.Contains(e.Error(), want) {
			t.Errorf("the conflict does not name %q: %s", want, e)
		}
	}
	r := load(t, s, h)
	if r.State.Claim("S02") == nil || gitFixture(t, rt.Cwd, "rev-parse", "HEAD") != tip || gitFixture(t, right.Cwd, "status", "--porcelain") != "" {
		t.Fatalf("the conflict left something behind: %+v", r.State.Steps["S02"])
	}
	gitFixture(t, right.Cwd, "merge", "-X", "ours", rt.Branch)
	must(t, completeStep(t, s, h, "S02"))
	if got := fileText(t, filepath.Join(rt.Cwd, "same.txt")); got != "right\n" {
		t.Fatalf("resolved file = %q", got)
	}
}

func TestAcceptRechecksAfterASiblingMerged(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	_, s, h := parallelFixture(t, "S01", "cmd:echo $(ls) >> "+ledger.ShellQuote(runs))
	rt := load(t, s, h).State.Runtime
	left, right := stepClaim(t, s, h, "S01"), stepClaim(t, s, h, "S02")
	stepCommit(t, left.Cwd, "left.txt", "left\n")
	must(t, completeStep(t, s, h, "S01"))
	stepCommit(t, right.Cwd, "right.txt", "right\n")
	must(t, completeStep(t, s, h, "S02"))
	general(t, s, "accept", h, "C01", "--note", "reviewed")
	lines := strings.Split(strings.TrimSpace(fileText(t, runs)), "\n")
	if last := lines[len(lines)-1]; len(lines) != 3 || !strings.Contains(last, "left.txt") || !strings.Contains(last, "right.txt") {
		t.Fatalf("checks ran on %q", lines)
	}
	if fileText(t, filepath.Join(rt.Cwd, "left.txt")) != "left\n" {
		t.Fatal("the accepted step did not land")
	}
	wantRows(t, s, h, "S01 passed", "S02 passed", "S03 ready")
}

func TestAcceptNamesAConflict(t *testing.T) {
	c, s, h := parallelFixture(t, "S01")
	rt := load(t, s, h).State.Runtime
	left, right := stepClaim(t, s, h, "S01"), stepClaim(t, s, h, "S02")
	stepCommit(t, left.Cwd, "same.txt", "left\n")
	must(t, completeStep(t, s, h, "S01"))
	stepCommit(t, right.Cwd, "same.txt", "right\n")
	must(t, completeStep(t, s, h, "S02"))
	_, e := generalCLI(t, s, "accept", h, "C01", "--note", "reviewed")
	wantCode(t, e, "merge_conflict")
	if !strings.Contains(e.Error(), "mission retry "+h+" S01") {
		t.Fatalf("conflict: %s", e)
	}
	stepCLI(t, s, crewCaptain, "retry", h, "S01", "--note", "Build on the right half")
	c.waitCalls(t, "pi", 2)
	r := load(t, s, h)
	if tip := gitFixture(t, rt.Cwd, "rev-parse", "HEAD"); r.State.Steps["S01"].Base != tip || gitFixture(t, left.Cwd, "rev-parse", "HEAD") != tip {
		t.Fatalf("the retry did not start from the mission branch: %+v", r.State.Steps["S01"])
	}
}

func TestReopenStartsStepsAgainInTheirWorktrees(t *testing.T) {
	c, s, h := parallelFixture(t, "")
	rt := load(t, s, h).State.Runtime
	left, right := stepClaim(t, s, h, "S01"), stepClaim(t, s, h, "S02")
	stepCommit(t, left.Cwd, "left.txt", "left\n")
	stepCommit(t, right.Cwd, "right.txt", "right\n")
	must(t, completeStep(t, s, h, "S01"))
	general(t, s, "cancel", h, "--note", "Start again")
	general(t, s, "reopen", h)
	c.waitCalls(t, "pi", 2)
	assertNoBranch(t, rt.Cwd, right.Branch)
	again := stepClaim(t, s, h, "S02")
	if again.Cwd != right.Cwd || gitFixture(t, again.Cwd, "rev-parse", "HEAD") != gitFixture(t, rt.Cwd, "rev-parse", "HEAD") {
		t.Fatalf("S02 restarted in %s", again.Cwd)
	}
	general(t, s, "cancel", h, "--note", "From scratch")
	general(t, s, "reopen", h, "--from", "scratch")
	c.waitCalls(t, "pi", 3)
	if fresh := stepClaim(t, s, h, "S01"); fresh.Cwd != rt.Cwd+"-sortie-3-S01" {
		t.Fatalf("a scratch sortie reuses %s", fresh.Cwd)
	}
}

func TestCaptainOrdersRunReadySteps(t *testing.T) {
	_, s, h := parallelFixture(t, "S01")
	orders := sortie.CaptainOrders(load(t, s, h))
	for _, want := range []string{"Run all ready steps at the same time", "Needs nothing.", "Needs S01, S02.", "steps that need this one wait until the general accepts it", "dispatch only steps that do not wait for it"} {
		if !strings.Contains(orders, want) {
			t.Errorf("orders miss %q", want)
		}
	}
	if strings.Contains(orders, "one step at a time") {
		t.Error("orders still run one step at a time")
	}
}
