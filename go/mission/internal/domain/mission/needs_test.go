package mission_test

import (
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"
	"mission.local/prototype/internal/domain/mission"
)

func TestNeedsParse(t *testing.T) {
	for code, need := range map[string]string{"unknown_need": "S99", "self_need": "S01", "needs_cycle": "S03"} {
		t.Run(code, func(t *testing.T) {
			var m mission.Mission
			e := yaml.Unmarshal([]byte("steps: [{title: One, needs: ["+need+"]}, Two, Three]"), &m)
			wantCode(t, e, code)
		})
	}
}

func parseSteps(t *testing.T, steps string) mission.Record {
	t.Helper()
	m := shape(0, nil)
	must(t, yaml.Unmarshal([]byte("steps: "+steps), &m))
	mission.NormalizeMission(&m)
	must(t, mission.Validate(m))
	return fresh(m)
}

func wantReady(t *testing.T, r mission.Record, want ...string) {
	t.Helper()
	ready := mission.Ready(r.Mission, r.State)
	var got []string
	for _, st := range r.Mission.Steps {
		if ready[st.ID] {
			got = append(got, st.ID)
		}
	}
	next, err := mission.NextStep(r.Mission, r.State)
	if (len(want) == 0) != (err != nil) || len(want) > 0 && next.ID != want[0] {
		t.Errorf("next = %s, %v, want first of %v", next.ID, err, want)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ready = %v, want %v", got, want)
	}
}

func TestNeedsDefaultLinear(t *testing.T) {
	r := parseSteps(t, "[First, Second, Third]")
	for _, id := range []string{"S01", "S02", "S03"} {
		wantReady(t, r, id)
		r.State.Steps[id] = mission.StepState{Status: "merged"}
	}
	_, err := mission.NextStep(r.Mission, r.State)
	wantCode(t, err, "complete")
}

const diamond = `[Root, Left, {title: Right, needs: [S01]}, {title: Join, needs: [S02, S03]}]`

func TestReadyDiamond(t *testing.T) {
	r := parseSteps(t, diamond)
	wantReady(t, r, "S01")
	r.State.Steps["S01"] = mission.StepState{Status: "passed"}
	wantReady(t, r)
	r.State.Steps["S01"] = mission.StepState{Status: "merged"}
	wantReady(t, r, "S02", "S03")
	r.State.Steps["S03"] = mission.StepState{Status: "needs_changes"}
	r.State.Steps["S02"] = mission.StepState{Status: "merged"}
	wantReady(t, r, "S03")
	r.State.Steps["S03"] = mission.StepState{Status: "passed"}
	wantReady(t, r)
	r.State.Steps["S03"] = mission.StepState{Status: "merged"}
	wantReady(t, r, "S04")
}

func TestCheckpointGatesDescendants(t *testing.T) {
	r := parseSteps(t, diamond)
	r.Mission.Checkpoints = shape(0, nil, "S02").Checkpoints
	r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending"}
	r.State.Steps["S01"] = mission.StepState{Status: "merged"}
	r.State.Steps["S02"] = mission.StepState{Status: "merged"}
	wantReady(t, r, "S03")
	r.State.Steps["S03"] = mission.StepState{Status: "merged"}
	wantReady(t, r)
	r.State.Checkpoints["C01"] = mission.CheckState{Status: "accepted"}
	wantReady(t, r, "S04")
	r.Mission.Checkpoints[0].After = "S01"
	r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending"}
	wantReady(t, r)
}

func TestNeedsRoundTrip(t *testing.T) {
	m := shape(3, nil)
	m.Steps[2].Needs = []string{}
	b, err := yaml.Marshal(m)
	must(t, err)
	var got mission.Mission
	must(t, yaml.Unmarshal(b, &got))
	wantReady(t, fresh(got), "S01", "S03")
}

func TestReadyForwardNeedAndExplicitRoot(t *testing.T) {
	r := parseSteps(t, "[{title: Join, needs: [S02]}, {title: Root, needs: []}]")
	wantReady(t, r, "S02")
	r = apply(t, r, mv("start"), mv("claim", "S02"), mv("complete", "S02"))
	if r.State.Steps["S02"].Status != "merged" {
		t.Fatal("completion did not merge S02")
	}
	wantReady(t, r, "S01")
}

func TestLegacyPassedMigration(t *testing.T) {
	r := parseSteps(t, "[First, Second, Third]")
	r.Mission.Checkpoints = shape(0, nil, "S02").Checkpoints
	r.State.Schema = 2
	r.State.Steps["S01"] = mission.StepState{Status: "passed"}
	r.State.Steps["S02"] = mission.StepState{Status: "passed"}
	r.State.Checkpoints["C01"] = mission.CheckState{Status: "pending"}
	mission.MigrateState(r.Mission, &r.State)
	if r.State.Steps["S01"].Status != "merged" || r.State.Steps["S02"].Status != "passed" {
		t.Fatalf("legacy steps: %+v", r.State.Steps)
	}
}
