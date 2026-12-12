package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

const dagBrief = `---
title: Diamond
goal: Review one branch
kind: research
steps:
  - Root
  - Left
  - {title: Right, needs: [S01]}
  - {title: Join, needs: [S02, S03]}
  - {title: Independent, needs: []}
checkpoints:
  - {id: C01, after: S02, kind: human, question: "Accept?"}
---
`

func dagFixture(t *testing.T) (*App, string) {
	t.Helper()
	s, h := fixture(t)
	_, err := cli(t, s, "define", h, "--file", testBrief(t, dagBrief))
	must(t, err)
	_, err = cli(t, s, "complete", h, "S01", "--brief", testBrief(t, successBrief))
	must(t, err)
	return s, h
}

func TestStepReadinessJSON(t *testing.T) {
	s, h := dagFixture(t)
	type row struct {
		Step, Status, Readiness string
		Needs                   []string
	}
	want := []row{{"S01", "merged", "waiting", []string{}}, {"S02", "pending", "ready", []string{"S01"}}, {"S03", "pending", "ready", []string{"S01"}}, {"S04", "pending", "waiting", []string{"S02", "S03"}}, {"S05", "pending", "ready", []string{}}}
	for _, args := range [][]string{{"--json", "steps", h}, {"open", "--json", h}, {"open", h, "S04", "--json"}} {
		t.Run(args[0], func(t *testing.T) {
			v, err := cli(t, s, args...)
			must(t, err)
			b, err := json.Marshal(v)
			must(t, err)
			var got []row
			if args[0] == "open" {
				var view struct{ Steps []row }
				must(t, json.Unmarshal(b, &view))
				got = view.Steps
			} else {
				must(t, json.Unmarshal(b, &got))
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("step rows: %+v", got)
			}
		})
	}
}

func TestClaimAnyReadyStep(t *testing.T) {
	s, h := dagFixture(t)
	_, err := cli(t, s, "claim", h, "S03", "--agent", "worker")
	must(t, err)
}

func TestCheckpointRevisionKeepsSibling(t *testing.T) {
	s, h := dagFixture(t)
	for _, id := range []string{"S03", "S02"} {
		_, err := cli(t, s, "complete", h, id, "--brief", testBrief(t, successBrief))
		must(t, err)
	}
	d, err := s.decide(decisionRequest{Handle: h, Decision: "revise", Note: "Try again", Actor: "owner"})
	must(t, err)
	if steps := d.Record.State.Steps; steps["S02"].Status != "pending" || steps["S03"].Status != "merged" {
		t.Fatalf("revision changed a sibling: %+v", steps)
	}
}

func TestCompleteBesideCheckpoint(t *testing.T) {
	s, h := dagFixture(t)
	complete := func(id string) error {
		_, err := cli(t, s, "complete", h, id, "--brief", testBrief(t, successBrief))
		return err
	}
	must(t, complete("S02"))
	must(t, complete("S03"))
	wantCode(t, complete("S04"), "step_blocked")
	if st := load(t, s, h).State; st.Pending != "C01" || st.Steps["S02"].Status != "passed" || st.Steps["S03"].Status != "merged" {
		t.Fatalf("checkpoint state: %+v", st.Steps)
	}
	_, err := cli(t, s, "accept", h, "C01", "--note", "Reviewed")
	must(t, err)
	must(t, complete("S04"))
	must(t, complete("S05"))
	if st := load(t, s, h).State; st.Status != "succeeded" || st.Steps["S02"].Status != "merged" {
		t.Fatalf("final state: %s %+v", st.Status, st.Steps)
	}
}
