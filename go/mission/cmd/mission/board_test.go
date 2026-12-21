package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/sortie"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/domain/mission"
)

const soloBrief = `---
title: Solo flow
kind: implementation
goal: Work a mission by hand with the board names
steps:
    - {id: S01, title: Write the plan}
    - {id: S02, title: Build it, checks: ["cmd:test -f built"]}
checkpoints:
    - {id: C01, after: S02, kind: human, question: "Ship it?"}
---
Brief body.
`

func cli(t *testing.T, s *app, argv ...string) (any, error) {
	t.Helper()
	a, e := parseArgs(argv)
	must(t, e)
	if !a.Has("as") {
		switch a.At(0) {
		case "claim", "complete", "fail", "release":
			a.Flags["as"] = []string{"captain-solo"}
		}
	}
	return dispatch(a.At(0), a, s)
}

func soloFixture(t *testing.T, kind ...string) (*app, string, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	checkout := t.TempDir()
	_, e = s.Store.AddRepo("dotfiles", checkout, "")
	must(t, e)
	brief := filepath.Join(t.TempDir(), "brief.md")
	text := soloBrief
	if len(kind) > 0 {
		text = strings.Replace(text, "kind: implementation", "kind: "+kind[0], 1)
	}
	must(t, os.WriteFile(brief, []byte(text), 0600))
	_, e = cli(t, s, "define", "dotfiles/solo", "--file", brief)
	must(t, e)
	return s, checkout, brief
}

func TestSoloFlowWithTheBoardNames(t *testing.T) {
	s, checkout, brief := soloFixture(t)
	h := "dotfiles/solo"
	v, e := cli(t, s, "steps", h)
	must(t, e)
	rows := v.([]views.StepRow)
	if len(rows) != 2 || rows[0].State != "ready" || rows[0].NextCommand == nil || *rows[0].NextCommand != "mission claim "+h+" S01" {
		t.Fatalf("a fresh mission offers S01: %+v", rows)
	}
	result := testBrief(t, successBrief)
	out, e := cli(t, s, "complete", h, "S01", "--brief", result, "--evidence", "https://example.invalid/plan", "--actor", "owner")
	must(t, e)
	if out.(verify.Completion).Status != "succeeded" {
		t.Fatalf("complete S01: %+v", out)
	}
	_, e = cli(t, s, "complete", h+"/S02", "--brief", result, "--evidence", "abc1234", "--actor", "owner")
	wantCode(t, e, "checks_failed")
	v, e = cli(t, s, "steps", h, "--state", "running")
	must(t, e)
	if rows := v.([]views.StepRow); len(rows) != 1 || rows[0].Step != "S02" || rows[0].Claim != claims.ClaimUnknown || !strings.Contains(rows[0].Checks, "cmd:test -f built: failed") {
		t.Fatalf("the failed complete keeps the claim and shows its checks: %+v", rows)
	}
	must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
	out, e = cli(t, s, "complete", h, "S02", "--brief", result, "--actor", "owner")
	must(t, e)
	c := out.(verify.Completion)
	if c.Status != "succeeded" || c.NextCommand == nil || !strings.HasPrefix(*c.NextCommand, "mission accept "+h+" C01") {
		t.Fatalf("complete S02 opens the review: %+v", c)
	}
	_, e = cli(t, s, "accept", h, "C01", "--note", "Looks right")
	must(t, e)
	r, e := s.ledger().Load(h)
	must(t, e)
	if r.State.Status != "succeeded" || r.State.Checkpoints["C01"].Status != "accepted" {
		t.Fatalf("review accept finishes the mission: %+v", r.State)
	}
	_, e = cli(t, s, "define", h, "--file", brief)
	must(t, e)
	_, e = cli(t, s, "cancel", h)
	wantCode(t, e, "usage")
	closed, e := cli(t, s, "cancel", h, "--note", "shipped")
	must(t, e)
	if closed.(sortie.ClosedView).Status != "succeeded" || !closed.(sortie.ClosedView).Already {
		t.Fatalf("cancel: %+v", closed)
	}
}

func TestDefineEditsAnExistingMission(t *testing.T) {
	s, _, brief := soloFixture(t)
	h := "dotfiles/solo"
	edited := strings.Replace(soloBrief, "Write the plan}", "Write the plan, instructions: Use the template}\n    - {id: S03, title: Tidy}", 1)
	must(t, os.WriteFile(brief, []byte(edited), 0600))
	_, e := cli(t, s, "define", h, "--file", brief)
	must(t, e)
	r, e := s.ledger().Load(h)
	must(t, e)
	if len(r.Mission.Steps) != 3 || r.Mission.Steps[0].Instructions != "Use the template" || r.State.Steps["S03"].Status != "pending" {
		t.Fatalf("create edits steps: %+v", r.Mission.Steps)
	}
	_, e = cli(t, s, "complete", h, "S01", "--brief", testBrief(t, successBrief), "--evidence", "abc", "--actor", "owner")
	must(t, e)
	must(t, os.WriteFile(brief, []byte(strings.Replace(edited, "Use the template", "Use another template", 1)), 0600))
	_, e = cli(t, s, "define", h, "--file", brief)
	wantCode(t, e, "step_merged")
	d, _ := s.Store.Dir(h)
	b, e := os.ReadFile(filepath.Join(d, "mission.md"))
	must(t, e)
	must(t, os.WriteFile(filepath.Join(d, "mission.md"), append(b, []byte("\nhand edit")...), 0600))
	_, e = cli(t, s, "define", h, "--file", brief)
	wantCode(t, e, "brief_changed")
}

func TestClaimReleaseFailConsumesAttempts(t *testing.T) {
	s, _, _ := soloFixture(t, "research")
	h := "dotfiles/solo"
	_, e := cli(t, s, "claim", h, "S02", "--agent", "worker")
	wantCode(t, e, "step_blocked")
	c, e := cli(t, s, "claim", h+"/S01", "--agent", "worker")
	must(t, e)
	run := c.(mission.Claim).Attempt.ID
	_, e = cli(t, s, "release", h, "S01")
	must(t, e)
	result := testBrief(t, failureBrief)
	for range 2 {
		_, e = cli(t, s, "claim", h, "S01", "--agent", "worker")
		must(t, e)
		_, e = cli(t, s, "fail", h, "S01", "--brief", result, "--note", "blocked on credentials")
		must(t, e)
	}
	v, e := cli(t, s, "steps", h, "--state", "failed")
	must(t, e)
	if rows := v.([]views.StepRow); len(rows) != 1 || rows[0].NextCommand == nil || *rows[0].NextCommand != "mission reopen "+h {
		t.Fatalf("an exhausted sortie offers mission reopen: %+v", rows)
	}
	_, e = cli(t, s, "reopen", h, "S01")
	wantCode(t, e, "usage")
	_, e = cli(t, s, "retry", h, "S01", "--note", "Try again")
	wantCode(t, e, "attempts_spent")
	r, e := s.ledger().Load(h)
	must(t, e)
	if r.State.Steps["S01"].Status != "failed" || r.State.Steps["S01"].Attempts != 3 || r.State.Attempts[0].ID != run || r.State.Attempts[0].Status != claims.ClaimReleased {
		t.Fatalf("release did not refund an attempt: %+v", r.State)
	}
}

func TestAcceptDoesNotRebindChangedEvidence(t *testing.T) {
	s, h, c, _ := pendingFixture(t)
	result(t, s, c, "Fixed evidence\n")
	for range 2 {
		_, e := cli(t, s, "accept", h, "C01", "--note", "Reviewed")
		wantCode(t, e, "evidence_changed")
		if !strings.Contains(e.Error(), "mission accept "+h+" C01") {
			t.Fatalf("refusal names the decision again: %v", e)
		}
	}
}

func TestOldNamesAndFlagsAreGone(t *testing.T) {
	s, h := fixture(t)
	for _, name := range []string{"finish", "new", "step", "record", "pickup", "abandon", "repair", "checkpoint", "close", "next", "ready", "show", "settle", "ui", "render", "review"} {
		a, e := parseArgs([]string{name, h})
		must(t, e)
		_, e = dispatch(name, a, s)
		wantCode(t, e, "usage")
		if !strings.Contains(e.Error(), "unknown command") || emitTo(io.Discard, nil, e, false) != 2 {
			t.Fatalf("mission %s must be an unknown command: %v", name, e)
		}
	}
	for _, flag := range []string{"--owner", "--token=x", "--from=b.md", "--human"} {
		_, e := parseArgs([]string{"complete", h, "S01", flag})
		wantCode(t, e, "usage")
	}
	_, e := s.reports().Hook(h, "attempt-x", mission.Event{Type: "agent-start"})
	wantCode(t, e, "invalid_event")
	_, e = cli(t, s, "review", "reopen", h)
	wantCode(t, e, "usage")
}

func TestTerminalOutputIsOneLinePerResult(t *testing.T) {
	s, h := fixture(t)
	claimTest(t, s, h)
	rows, e := s.views().Board(h, "")
	must(t, e)
	var out bytes.Buffer
	emitTo(&out, rows, nil, true)
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != len(rows) || strings.Contains(out.String(), "{") {
		t.Fatalf("want %d readable lines:\n%s", len(rows), out.String())
	}
	if !strings.HasPrefix(lines[0], h+" · S01 · running · claim unknown · scout on ") || !strings.HasSuffix(lines[0], "→ mission claim "+h+" S01 --take") {
		t.Fatalf("row line: %s", lines[0])
	}
	out.Reset()
	_, e = s.claims().Claim(h, "S01", claims.RunSpec{Actor: "other"})
	emitTo(&out, nil, e, true)
	if !strings.HasPrefix(out.String(), "claim_unknown: ") {
		t.Fatalf("an error is one readable line: %s", out.String())
	}
	out.Reset()
	emitTo(&out, rows, nil, false)
	if !strings.Contains(out.String(), `"next_command"`) || !strings.Contains(out.String(), `"ok": true`) {
		t.Fatalf("JSON keeps the envelope and next_command: %s", out.String())
	}
}

func TestAStepWaitingOnACheckpointOffersAccept(t *testing.T) {
	s, _, brief := soloFixture(t)
	h := "dotfiles/solo"
	must(t, os.WriteFile(brief, []byte(strings.Replace(soloBrief, "after: S02", "after: S01", 1)), 0600))
	_, e := cli(t, s, "define", h, "--file", brief)
	must(t, e)
	_, e = cli(t, s, "complete", h, "S01", "--brief", testBrief(t, successBrief), "--evidence", "abc", "--actor", "owner")
	must(t, e)
	rows, e := s.views().Board(h, "")
	must(t, e)
	accept := `mission accept ` + h + ` C01 --note "Reviewed the evidence"`
	for _, row := range rows {
		if row.NextCommand == nil || *row.NextCommand != accept {
			t.Fatalf("%s waits on C01 and must offer its accept command: %+v", row.Step, row)
		}
	}
	_, e = cli(t, s, "accept", h, "C01", "--note", "Looks right")
	must(t, e)
	rows, e = s.views().Board(h, "")
	must(t, e)
	if rows[0].NextCommand != nil || rows[1].NextCommand == nil || *rows[1].NextCommand != "mission claim "+h+" S02" {
		t.Fatalf("after acceptance S02 is next: %+v", rows)
	}
}

func TestAFailedCompleteOffersCompleteAgain(t *testing.T) {
	s, checkout, _ := soloFixture(t)
	h := "dotfiles/solo"
	result := testBrief(t, successBrief)
	_, e := cli(t, s, "complete", h, "S01", "--brief", result, "--evidence", "abc", "--actor", "owner")
	must(t, e)
	_, e = cli(t, s, "complete", h, "S02", "--brief", result, "--evidence", "abc", "--actor", "owner")
	wantCode(t, e, "checks_failed")
	rows, e := s.views().Board(h, "running")
	must(t, e)
	if len(rows) != 1 || rows[0].NextCommand == nil || *rows[0].NextCommand != "mission complete "+h+" S02 --brief FILE" {
		t.Fatalf("the kept claim offers complete again: %+v", rows)
	}
	_ = checkout
}
