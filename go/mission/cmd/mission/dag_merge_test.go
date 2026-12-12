package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

const diamond = `---
title: Parallel writers
goal: Merge the diamond
kind: implementation
steps:
  - Root
  - {title: Left, checks: ["cmd:test ! -f left || test ! -f incompatible"]}
  - {title: Right, needs: [S01]}
  - {title: Join, needs: [S02, S03]}
---
`

func writers(t *testing.T) *ledgerCLI {
	t.Helper()
	t.Parallel()
	f := ledgerSandbox(t)
	f.handle = "dotfiles/diamond"
	must(t, os.WriteFile(f.brief, []byte(successBrief), 0600))
	must(t, os.WriteFile(filepath.Join(f.bin, "writer"), []byte("#!/bin/sh\nexec mission --json \"$@\"\n"), 0755))
	gitFixture(t, f.root, "init", "-b", "main")
	gitFixture(t, f.root, "config", "user.name", "Writer")
	gitFixture(t, f.root, "config", "user.email", "writer@example.invalid")
	gitFixture(t, f.root, "config", "commit.gpgsign", "false")
	stepCommit(t, f.root, "shared", "original\n")
	f.ok("general", "repo", "add", "dotfiles", "--checkout", f.root)
	f.ok("general", "define", f.handle, "--file", testBrief(t, diamond))
	f.writer("claim", "S01")().ok(t)
	f.writer("complete", "S01", "--brief", f.brief)().ok(t)
	return f
}

type writerResult struct {
	ledgerEnvelope
	verb string
}

func (r writerResult) ok(t *testing.T) mission.Attempt {
	t.Helper()
	if !r.OK {
		t.Fatalf("%s: %s", r.Error.Code, r.Error.Message)
	}
	var c mission.Claim
	if r.verb == "claim" || r.verb == "attach" {
		must(t, json.Unmarshal(r.Data, &c))
	}
	return c.Attempt
}

func (f *ledgerCLI) writer(verb string, args ...string) func() writerResult {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), 15*time.Second)
	f.t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, filepath.Join(f.bin, "writer"), append([]string{verb, f.handle}, args...)...)
	cmd.Dir, cmd.Env = f.root, append(f.env, "MISSION_ACTOR=trooper-diamond-1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	must(f.t, cmd.Start())
	return func() writerResult {
		err := cmd.Wait()
		r := writerResult{verb: verb}
		if json.Unmarshal(stdout.Bytes(), &r.ledgerEnvelope) != nil || r.OK != (err == nil) {
			f.t.Fatalf("%v: %v %s %s", cmd.Args, err, stdout.String(), stderr.String())
		}
		return r
	}
}

func (f *ledgerCLI) parents() (mission.Attempt, mission.Attempt) {
	left := f.writer("claim", "S02")().ok(f.t)
	right := f.writer("claim", "S03")().ok(f.t)
	return left, right
}

func (f *ledgerCLI) finishStep(a mission.Attempt) func() writerResult {
	return f.writer("complete", a.Step, "--attempt", a.ID, "--brief", f.brief)
}

func TestDAGParallelClaims(t *testing.T) {
	f := writers(t)
	one, two := f.writer("claim", "--ready"), f.writer("claim", "--ready")
	a, b := one().ok(t), two().ok(t)
	s := f.record().State
	if a.Step == b.Step || a.Cwd == b.Cwd || s.Steps["S02"].Status != "running" || s.Steps["S03"].Status != "running" {
		t.Fatalf("claims: %s %s %+v", a.Step, b.Step, s.Steps)
	}
	for _, run := range []mission.Attempt{a, b} {
		if run.Cwd == s.Runtime.Cwd || run.Branch != s.Runtime.Branch+"-"+run.Step || gitFixture(t, run.Cwd, "branch", "--show-current") != run.Branch || gitFixture(t, run.Cwd, "rev-parse", "HEAD") != gitFixture(t, f.root, "rev-parse", s.Runtime.Branch) {
			t.Fatalf("wrong worktree: %s %s", run.Cwd, run.Branch)
		}
		f.ok(ledgerTrooper, "heartbeat", f.handle, "--attempt", run.ID)
	}
}

func TestDAGStepOwnership(t *testing.T) {
	f := writers(t)
	left := f.writer("claim", "S02", "--session-id", "left")().ok(t)
	right := f.writer("claim", "S03", "--session-id", "right")().ok(t)
	attached := f.writer("attach", "S02", "--session-id", "left", "--harness", "pi")().ok(t)
	if attached.ID != left.ID || attached.Cwd != left.Cwd {
		t.Fatal("attach lost the first claim")
	}
	f.writer("release", "S03")().ok(t)
	if r := f.writer("heartbeat", "--attempt", right.ID)(); r.Error.Code != "claim_lost" {
		t.Fatalf("released claim: %+v", r.Error)
	}
	f.writer("heartbeat", "--attempt", left.ID)().ok(t)
	f.writer("complete", "S02", "--brief", f.brief)().ok(t)
}

func checkMerged(t *testing.T, f *ledgerCLI) {
	t.Helper()
	s := f.record().State
	for id, file := range map[string]string{"S02": "left", "S03": "right"} {
		if s.Steps[id].Status != "merged" || gitFixture(t, f.root, "show", s.Runtime.Branch+":"+file) != file {
			t.Fatalf("missing %s: %+v", file, s.Steps)
		}
	}
}

func TestDAGMergeClean(t *testing.T) {
	f := writers(t)
	a, b := f.parents()
	stepCommit(t, a.Cwd, "left", "left\n")
	stepCommit(t, b.Cwd, "right", "right\n")
	f.finishStep(b)().ok(t)
	f.finishStep(a)().ok(t)
	checkMerged(t, f)
	if gitFixture(t, a.Cwd, "branch", "--show-current") != a.Branch || gitFixture(t, b.Cwd, "branch", "--show-current") != b.Branch {
		t.Fatal("merge switched a checkout")
	}
}

func refused(t *testing.T, f *ledgerCLI, a mission.Attempt, reason string) {
	t.Helper()
	branch := f.record().State.Runtime.Branch
	tip := gitFixture(t, f.root, "rev-parse", branch)
	r := f.finishStep(a)()
	ss := f.record().State.Steps[a.Step]
	if r.OK || !strings.Contains(r.Error.Message, reason) || ss.Status != "needs_changes" || !strings.Contains(ss.MergeError, reason) || gitFixture(t, f.root, "rev-parse", branch) != tip {
		t.Fatalf("refusal: %+v %+v", r.Error, ss)
	}
}

func TestDAGMergeConflict(t *testing.T) {
	f := writers(t)
	a, b := f.parents()
	stepCommit(t, a.Cwd, "shared", "left\n")
	stepCommit(t, b.Cwd, "shared", "right\n")
	f.finishStep(a)().ok(t)
	refused(t, f, b, "shared")
	branch := f.record().State.Runtime.Branch
	gitFixture(t, b.Cwd, "reset", "--hard", branch)
	stepCommit(t, b.Cwd, "shared", "resolved\n")
	f.finishStep(b)().ok(t)
	if f.record().State.Steps[b.Step].Status != "merged" || gitFixture(t, f.root, "show", branch+":shared") != "resolved" {
		t.Fatal("resolution did not merge")
	}
}

func TestDAGMergedChecksUnion(t *testing.T) {
	f := writers(t)
	a, b := f.parents()
	stepCommit(t, a.Cwd, "left", "left\n")
	stepCommit(t, b.Cwd, "incompatible", "right\n")
	f.finishStep(a)().ok(t)
	refused(t, f, b, "cmd:test ! -f left || test ! -f incompatible")
}

func TestDAGMergeRace(t *testing.T) {
	f := writers(t)
	a, b := f.parents()
	stepCommit(t, a.Cwd, "left", "left\n")
	stepCommit(t, b.Cwd, "right", "right\n")
	one, two := f.finishStep(a), f.finishStep(b)
	one().ok(t)
	two().ok(t)
	checkMerged(t, f)
}

func TestClaimReadyWait(t *testing.T) {
	f := writers(t)
	a := f.writer("claim", "--ready")().ok(t)
	b := f.writer("claim", "--ready")().ok(t)
	if a.Step != "S02" || b.Step != "S03" {
		t.Fatalf("order %s %s", a.Step, b.Step)
	}
	f.finishStep(a)().ok(t)
	if r := f.writer("claim", "--ready", "--wait", "--timeout", "100ms")(); r.Error.Code != "timeout" {
		t.Fatalf("timeout: %+v", r.Error)
	}
	wait := f.writer("claim", "--ready", "--wait", "--timeout", "10s")
	f.finishStep(b)().ok(t)
	start := time.Now()
	join := wait().ok(t)
	if join.Step != "S04" || time.Since(start) > 5*time.Second {
		t.Fatalf("join: %s after %s", join.Step, time.Since(start))
	}
	f.finishStep(join)().ok(t)
	if r := f.writer("claim", "--ready", "--wait", "--timeout", "1s")(); r.Error.Code != "complete" {
		t.Fatalf("done: %+v", r.Error)
	}
}
