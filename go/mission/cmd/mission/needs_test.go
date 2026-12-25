package main

import (
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/views"
	"mission.local/prototype/internal/domain/mission"
)

const diamondBrief = `---
title: Diamond
kind: research
goal: Look into two halves at once
steps:
    - {id: S01, title: Root}
    - {id: S02, title: Left}
    - {id: S03, title: Right, needs: [S01]}
    - {id: S04, title: Join, needs: [S02, S03]}
checkpoints:
    - {id: C01, after: S02, kind: human, question: "Keep the left half?"}
---
Brief body.
`

func diamondFixture(t *testing.T) (*app, string) {
	t.Helper()
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.Store.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	h := "dotfiles/diamond"
	_, e = cli(t, s, "define", h, "--file", testBrief(t, diamondBrief))
	must(t, e)
	return s, h
}

func finishByHand(t *testing.T, s *app, h, step string) error {
	t.Helper()
	_, e := cli(t, s, "complete", h, step, "--brief", testBrief(t, successBrief), "--actor", "owner")
	return e
}

func wantRows(t *testing.T, s *app, h string, want ...string) {
	t.Helper()
	v, e := cli(t, s, "steps", h)
	must(t, e)
	var got []string
	for _, row := range v.([]views.StepRow) {
		line := row.Step + " " + row.State
		if len(row.WaitingOn) > 0 {
			line += " on " + strings.Join(row.WaitingOn, "+")
		}
		got = append(got, line)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("steps = %q, want %q", got, want)
	}
}

func TestIndependentStepsAreClaimedTogether(t *testing.T) {
	s, h := diamondFixture(t)
	wantRows(t, s, h, "S01 ready", "S02 pending on S01", "S03 pending on S01", "S04 pending on S02+S03")
	must(t, finishByHand(t, s, h, "S01"))
	wantRows(t, s, h, "S01 passed", "S02 ready", "S03 ready", "S04 pending on S02+S03")
	_, e := cli(t, s, "claim", h, "S04", "--agent", "worker")
	wantCode(t, e, "step_blocked")
	_, e = cli(t, s, "claim", h, "--agent", "one")
	must(t, e)
	_, e = cli(t, s, "claim", h, "--agent", "two")
	must(t, e)
	wantRows(t, s, h, "S01 passed", "S02 running", "S03 running", "S04 pending on S02+S03")
	_, e = cli(t, s, "claim", h, "S04", "--agent", "three")
	wantCode(t, e, "busy")
	_, e = cli(t, s, "claim", h, "S03", "--agent", "three")
	wantCode(t, e, "claim_unknown")
	must(t, finishByHand(t, s, h, "S02"))
	r, e := s.ledger().Load(h)
	must(t, e)
	if r.State.Pending != "C01" || r.State.Claim("S03") == nil || r.State.Claim("S03").Agent != "two" {
		t.Fatalf("finishing S02 touched its sibling: %+v", r.State)
	}
	must(t, finishByHand(t, s, h, "S03"))
	wantRows(t, s, h, "S01 passed", "S02 passed", "S03 passed", "S04 pending on S02")
	_, e = generalCLI(t, s, "accept", h, "--note", "Keep it")
	must(t, e)
	must(t, finishByHand(t, s, h, "S04"))
	if r, e = s.ledger().Load(h); e != nil || r.State.Status != mission.StatusSucceeded {
		t.Fatalf("mission is %s, %v", r.State.Status, e)
	}
}

func TestCancelReleasesEveryClaim(t *testing.T) {
	s, h := diamondFixture(t)
	must(t, finishByHand(t, s, h, "S01"))
	for _, step := range []string{"S02", "S03"} {
		_, e := cli(t, s, "claim", h, step, "--agent", "worker")
		must(t, e)
	}
	_, e := generalCLI(t, s, "cancel", h, "--note", "Not needed")
	must(t, e)
	r, e := s.ledger().Load(h)
	must(t, e)
	for _, a := range r.State.Attempts {
		if mission.Active(a) {
			t.Fatalf("%s still runs %s", a.ID, a.Step)
		}
	}
}

func TestDefineRefusesACycle(t *testing.T) {
	s, h := diamondFixture(t)
	brief := strings.Replace(diamondBrief, "title: Root}", "title: Root, needs: [S04]}", 1)
	_, e := cli(t, s, "define", h, "--file", testBrief(t, brief))
	wantCode(t, e, "needs_cycle")
}
