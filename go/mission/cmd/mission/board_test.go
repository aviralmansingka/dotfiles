package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/platform"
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

func cli(t *testing.T, s *App, argv ...string) (any, error) {
	t.Helper()
	a, e := platform.ParseArgs(argv)
	must(t, e)
	aliasNote(a.At(0), a)
	return dispatch(a.At(0), a, s)
}

func soloFixture(t *testing.T, kind ...string) (*App, string, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	checkout := t.TempDir()
	_, e = s.addRepo("dotfiles", checkout, "")
	must(t, e)
	brief := filepath.Join(t.TempDir(), "brief.md")
	text := soloBrief
	if len(kind) > 0 {
		text = strings.Replace(text, "kind: implementation", "kind: "+kind[0], 1)
	}
	must(t, os.WriteFile(brief, []byte(text), 0600))
	_, e = cli(t, s, "create", "dotfiles/solo", "--file", brief)
	must(t, e)
	return s, checkout, brief
}

func TestSoloFlowWithTheBoardNames(t *testing.T) {
	s, checkout, brief := soloFixture(t)
	h := "dotfiles/solo"
	v, e := cli(t, s, "steps", h)
	must(t, e)
	rows := v.([]stepRow)
	if len(rows) != 2 || rows[0].State != "ready" || rows[0].NextCommand == nil || *rows[0].NextCommand != "mission claim "+h+" S01" {
		t.Fatalf("a fresh mission offers S01: %+v", rows)
	}
	out, e := cli(t, s, "complete", h, "S01", "--evidence", "https://example.invalid/plan", "--actor", "owner")
	must(t, e)
	if out.(completion).Status != "succeeded" {
		t.Fatalf("complete S01: %+v", out)
	}
	_, e = cli(t, s, "complete", h+"/S02", "--evidence", "abc1234", "--actor", "owner")
	wantCode(t, e, "checks_failed")
	v, e = cli(t, s, "steps", h, "--state", "running")
	must(t, e)
	if rows := v.([]stepRow); len(rows) != 1 || rows[0].Step != "S02" || rows[0].Claim != claimUnknown || !strings.Contains(rows[0].Checks, "cmd:test -f built: failed") {
		t.Fatalf("the failed complete keeps the claim and shows its checks: %+v", rows)
	}
	must(t, os.WriteFile(filepath.Join(checkout, "built"), []byte("ok"), 0600))
	out, e = cli(t, s, "complete", h, "S02", "--actor", "owner")
	must(t, e)
	c := out.(completion)
	if c.Status != "succeeded" || c.NextCommand == nil || !strings.HasPrefix(*c.NextCommand, "mission review "+h+" S02 accept") {
		t.Fatalf("complete S02 opens the review: %+v", c)
	}
	_, e = cli(t, s, "review", h, "S02", "accept", "--note", "Looks right", "--actor", "owner")
	must(t, e)
	r, e := s.load(h)
	must(t, e)
	if r.State.Status != "done" || r.State.Checkpoints["C01"].Status != "accepted" {
		t.Fatalf("review accept finishes the mission: %+v", r.State)
	}
	_, e = cli(t, s, "create", h, "--file", brief)
	must(t, e)
	_, e = cli(t, s, "cancel", h)
	wantCode(t, e, "usage")
	closed, e := cli(t, s, "cancel", h, "--note", "shipped")
	must(t, e)
	if closed.(closedView).Status != closedStatus {
		t.Fatalf("cancel: %+v", closed)
	}
}

func TestCreateEditsAnExistingMission(t *testing.T) {
	s, _, brief := soloFixture(t)
	h := "dotfiles/solo"
	edited := strings.Replace(soloBrief, "Write the plan}", "Write the plan, instructions: Use the template}\n    - {id: S03, title: Tidy}", 1)
	must(t, os.WriteFile(brief, []byte(edited), 0600))
	_, e := cli(t, s, "create", h, "--file", brief)
	must(t, e)
	r, e := s.load(h)
	must(t, e)
	if len(r.Mission.Steps) != 3 || r.Mission.Steps[0].Instructions != "Use the template" || r.State.Steps["S03"].Status != "pending" {
		t.Fatalf("create edits steps: %+v", r.Mission.Steps)
	}
	_, e = cli(t, s, "complete", h, "S01", "--evidence", "abc", "--actor", "owner")
	must(t, e)
	must(t, os.WriteFile(brief, []byte(strings.Replace(edited, "Use the template", "Use another template", 1)), 0600))
	_, e = cli(t, s, "create", h, "--file", brief)
	wantCode(t, e, "step_started")
	d, _ := s.dir(h)
	b, e := os.ReadFile(filepath.Join(d, "mission.md"))
	must(t, e)
	must(t, os.WriteFile(filepath.Join(d, "mission.md"), append(b, []byte("\nhand edit")...), 0600))
	_, e = cli(t, s, "create", h, "--file", brief, "--reset")
	wantCode(t, e, "brief_changed")
}

func TestClaimReleaseFailReopenByStep(t *testing.T) {
	s, _, _ := soloFixture(t, "research")
	h := "dotfiles/solo"
	_, e := cli(t, s, "claim", h, "S02", "--agent", "worker")
	wantCode(t, e, "step_blocked")
	c, e := cli(t, s, "claim", h+"/S01", "--agent", "worker")
	must(t, e)
	run := c.(mission.Claim).Attempt.ID
	_, e = cli(t, s, "release", h, "S01")
	must(t, e)
	_, e = cli(t, s, "claim", h, "S01", "--agent", "worker")
	must(t, e)
	_, e = cli(t, s, "fail", h, "S01", "--note", "blocked on credentials")
	must(t, e)
	v, e := cli(t, s, "steps", h, "--state", "failed")
	must(t, e)
	if rows := v.([]stepRow); len(rows) != 1 || *rows[0].NextCommand != "mission reopen "+h+" S01" {
		t.Fatalf("a failed step offers reopen: %+v", rows)
	}
	_, e = cli(t, s, "reopen", h, "S01")
	must(t, e)
	r, e := s.load(h)
	must(t, e)
	if r.State.Steps["S01"].Status != "pending" || r.State.Attempts[0].ID != run || r.State.Attempts[0].Status != claimReleased {
		t.Fatalf("reopen: %+v", r.State)
	}
}

func TestReviewRebindsChangedEvidence(t *testing.T) {
	s, h, c, _ := pendingFixture(t)
	result(t, s, c, "Fixed evidence\n")
	_, e := cli(t, s, "review", h, "S01", "accept", "--note", "Reviewed", "--actor", "owner")
	wantCode(t, e, "evidence_changed")
	if !strings.Contains(e.Error(), "mission review "+h+" S01 accept") {
		t.Fatalf("refusal names the decision again: %v", e)
	}
	_, e = cli(t, s, "review", h, "S01", "accept", "--note", "Reviewed", "--actor", "owner")
	must(t, e)
}

func TestOldCommandsStillWorkAndNameTheirReplacement(t *testing.T) {
	var notes bytes.Buffer
	stderr = &notes
	t.Cleanup(func() { stderr = os.Stderr })
	s, h := fixture(t)
	brief := filepath.Join(t.TempDir(), "b.md")
	must(t, os.WriteFile(brief, []byte(strings.Replace(soloBrief, "kind: implementation", "kind: research", 1)), 0600))
	steps := [][]string{
		{"list"}, {"next"}, {"show", h},
		{"step", "show", h, "S01"},
		{"step", "edit", h, "S01", "--acceptance", "Recorded"},
		{"pickup", "--agent", "scout"},
		{"abandon", h, "--attempt", "@run", "--note", "gone"},
		{"record", h, "S01", "--evidence", "abc", "--note", "done", "--actor", "owner"},
		{"checkpoint", "accept", h, "C01", "--note", "ok", "--actor", "owner"},
		{"pickup", "--agent", "scout", "--repo", "dotfiles"},
		{"fail", h, "--note", "stuck"},
		{"retry", h},
		{"pickup", "--agent", "scout", "--repo", "dotfiles"},
		{"finish", h, "--evidence", "def5678"},
		{"repair", h},
		{"close", h, "--force", "--note", "done"},
		{"new", "dotfiles/aliased", "--from", brief},
	}
	run := ""
	for _, argv := range steps {
		for i := range argv {
			if argv[i] == "@run" {
				argv[i] = run
			}
		}
		notes.Reset()
		v, e := cli(t, s, argv...)
		if e != nil {
			t.Fatalf("%v: %v", argv, e)
		}
		if c, ok := v.(mission.Claim); ok {
			run = c.Attempt.ID
		}
		if replacement, ok := aliases[argv[0]]; ok && (!strings.Contains(notes.String(), replacement) || !strings.Contains(notes.String(), "deprecated")) {
			t.Fatalf("%v printed %q, want %q", argv, notes.String(), replacement)
		}
	}
	notes.Reset()
	if _, e := cli(t, s, "steps", h); e != nil || notes.Len() != 0 {
		t.Fatalf("a new name prints no note: %q %v", notes.String(), e)
	}
}

func TestTerminalOutputIsOneLinePerResult(t *testing.T) {
	s, h := fixture(t)
	claimTest(t, s, h)
	rows, e := s.board(h, "")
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
	_, e = s.claim(h, "S01", runSpec{Actor: "other"})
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

func TestAFailedCompleteOffersCompleteAgain(t *testing.T) {
	s, checkout, _ := soloFixture(t)
	h := "dotfiles/solo"
	_, e := cli(t, s, "complete", h, "S01", "--evidence", "abc", "--actor", "owner")
	must(t, e)
	_, e = cli(t, s, "complete", h, "S02", "--evidence", "abc", "--actor", "owner")
	wantCode(t, e, "checks_failed")
	rows, e := s.board(h, "running")
	must(t, e)
	if len(rows) != 1 || rows[0].NextCommand == nil || *rows[0].NextCommand != "mission complete "+h+" S02" {
		t.Fatalf("the kept claim offers complete again: %+v", rows)
	}
	_ = checkout
}
