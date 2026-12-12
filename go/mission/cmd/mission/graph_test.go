package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func graphDiamond(t *testing.T) (*App, string) {
	t.Helper()
	s, h := fixture(t)
	brief := testBrief(t, `---
title: Diamond
goal: Join the branches
kind: research
steps:
  - Root
  - Left
  - {title: Right, needs: [S01]}
  - {title: Join, needs: [S02, S03]}
  - {title: Docs, needs: [S01]}
  - {title: Fix, needs: []}
---
`)
	_, err := cli(t, s, "define", h, "--file", brief)
	must(t, err)
	_, err = s.mutate(h, func(r *mission.Record) error {
		r.State.Status, r.State.Current = "running", "S03"
		for id, status := range map[string]string{"S01": "merged", "S02": "passed", "S03": "running", "S06": "needs_changes"} {
			r.State.Steps[id] = mission.StepState{Status: status}
		}
		return nil
	})
	must(t, err)
	return s, h
}

func graphGolden(t *testing.T, s *App, args ...string) {
	t.Helper()
	v, err := cli(t, s, args...)
	must(t, err)
	var got bytes.Buffer
	emitTo(&got, v, nil, true)
	want, err := os.ReadFile("testdata/" + t.Name() + ".golden")
	must(t, err)
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("got:\n%swant:\n%s", &got, want)
	}
}

func TestBoardGraphDiamond(t *testing.T) {
	s, h := graphDiamond(t)
	graphGolden(t, s, "steps", h)
}

func TestMissionPageGraphDiamond(t *testing.T) {
	s, h := graphDiamond(t)
	graphGolden(t, s, "steps", h, "--record")
}

func TestMissionPageGraphLinear(t *testing.T) {
	s, _, _ := soloFixture(t)
	graphGolden(t, s, "steps", "dotfiles/solo", "--record")
}

func TestGraphJSON(t *testing.T) {
	s, h := graphDiamond(t)
	type node struct {
		ID, Title, State string
		WaitingOn        []string `json:"waiting_on"`
	}
	type edge struct{ From, To string }
	wantNodes := []node{{"S01", "Root", "merged", nil}, {"S02", "Left", "passed", nil}, {"S03", "Right", "running", nil}, {"S04", "Join", "waiting", []string{"S02", "S03"}}, {"S05", "Docs", "ready", nil}, {"S06", "Fix", "needs_changes", nil}}
	wantEdges := []edge{{"S01", "S02"}, {"S01", "S03"}, {"S02", "S04"}, {"S03", "S04"}, {"S01", "S05"}}
	for _, args := range [][]string{{"open", h, "--json"}, {"steps", h, "--record", "--json"}} {
		v, err := cli(t, s, args...)
		must(t, err)
		var out struct {
			Graph struct {
				Nodes []node
				Edges []edge
			}
		}
		must(t, json.Unmarshal([]byte(rendered(t, v)), &out))
		if !reflect.DeepEqual(out.Graph.Nodes, wantNodes) || !reflect.DeepEqual(out.Graph.Edges, wantEdges) {
			t.Errorf("%v graph: %+v", args, out.Graph)
		}
	}
}
