package main

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"mission.local/prototype/internal/app/claims"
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

func TestEachParallelRunReadsItsOwnContext(t *testing.T) {
	s, h := diamondFixture(t)
	must(t, finishByHand(t, s, h, "S01"))
	claimed := map[string]mission.Claim{}
	for _, step := range []string{"S02", "S03"} {
		v, e := cli(t, s, "claim", h, step, "--agent", "worker")
		must(t, e)
		claimed[step] = v.(mission.Claim)
	}
	for step, title := range map[string]string{"S02": "Left", "S03": "Right"} {
		run := claimed[step].Attempt.ID
		v, e := cli(t, s, "steps", h, "--record", "--attempt", run)
		must(t, e)
		got := v.(claims.ContextView)
		if !strings.Contains(got.Context, step+" — "+title) || !strings.Contains(got.Context, "Attempt "+run+" on step "+step) || !strings.Contains(strings.Join(got.Driver, "\n"), run) {
			t.Fatalf("%s was given another step's context:\n%s\n%s", step, got.Context, got.Driver)
		}
		if got.State.Active != claimed["S03"].Attempt.ID {
			t.Fatalf("reading %s changed the record's latest claim to %s", step, got.State.Active)
		}
	}
}

func TestTroopersThatStartTogetherGetDifferentNames(t *testing.T) {
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = s.Store.AddRepo("dotfiles", t.TempDir(), "")
	must(t, e)
	h, steps := "dotfiles/fan", []string{"S01", "S02", "S03", "S04", "S05", "S06"}
	brief := "---\ntitle: Fan\nkind: research\ngoal: Start together\nsteps:\n"
	for _, step := range steps {
		brief += "  - {id: " + step + ", title: Part " + step + ", needs: []}\n"
	}
	_, e = cli(t, s, "define", h, "--file", testBrief(t, brief+"---\nBrief body.\n"))
	must(t, e)
	var ready, done sync.WaitGroup
	ready.Add(len(steps))
	for _, step := range steps {
		done.Go(func() {
			ready.Done()
			ready.Wait()
			_, _ = cli(t, s, "run", h, step, "--as", "captain-fan", "--", "/bin/sh", "-c", "exit 0")
		})
	}
	done.Wait()
	r, e := s.ledger().Load(h)
	must(t, e)
	names := map[string]string{}
	for _, a := range r.State.Attempts {
		if other := names[a.Agent]; other != "" {
			t.Errorf("%s and %s both run as %s", other, a.Step, a.Agent)
		}
		names[a.Agent] = a.Step
	}
	if len(r.State.Attempts) < 2 {
		t.Fatalf("%d runs started", len(r.State.Attempts))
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
