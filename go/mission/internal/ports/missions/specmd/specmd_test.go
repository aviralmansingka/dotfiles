package specmd

import (
	"reflect"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func smoke() mission.Mission {
	return mission.Mission{
		Title: "Smoke-test the trooper harnesses", Goal: "Smoke-test the trooper harnesses", Kind: "research",
		Body:   "# Old brief\n\n## Goal\nA heading inside the brief stays in the brief.\n\n```md\n## Brief\n```",
		Labels: mission.Labels{"attempts": "3"},
		Steps: []mission.Step{
			{ID: "S01", Title: "Probe each harness binary", Labels: mission.Labels{"harness": "codex"}, Checks: []string{"nonempty-artifact"}},
			{ID: "S03", Title: "Run a step end to end", Instructions: "Drive one step.\n\n## Notes\nKeep it short.", Acceptance: "Checks pass.",
				Checks: []string{"nonempty-artifact", "cmd:go test ./...", "cmd:echo `x`"}},
		},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Do the claim and heartbeat look right?"}},
	}
}

func TestMissionRoundTrips(t *testing.T) {
	m := smoke()
	var got mission.Mission
	ParseMission(MissionPage(m), &got)
	if got.Title != m.Title || got.Goal != m.Goal || got.Body != m.Body || got.Kind != m.Kind || !reflect.DeepEqual(got.Labels, m.Labels) {
		t.Fatalf("parsed %+v", got)
	}
}

func TestMissionWithoutBriefOrHeadings(t *testing.T) {
	var got mission.Mission
	ParseMission(Page{Title: " T ", Body: "Just a goal written by hand.\n"}, &got)
	if got.Goal != "Just a goal written by hand." || got.Body != "" || got.Labels != nil || got.Title != "T" {
		t.Fatalf("parsed %+v", got)
	}
	if p := MissionPage(mission.Mission{Title: "T", Goal: "G"}); p.Body != "## Goal\nG\n" {
		t.Fatalf("body = %q", p.Body)
	}
}

func TestStepsRoundTrip(t *testing.T) {
	for _, st := range smoke().Steps {
		got := ParseStep(StepPage(st))
		if !reflect.DeepEqual(got, st) {
			t.Fatalf("step %s:\n got %+v\nwant %+v", st.ID, got, st)
		}
	}
}

func TestHandEditedStep(t *testing.T) {
	got := ParseStep(Page{Title: "S07: Write the report", Body: "Summarise.\r\n\r\n## checks\r\n* go-test\r\n- `` cmd:a `b` ``\r\nnot a check\r\n"})
	want := mission.Step{ID: "S07", Title: "Write the report", Instructions: "Summarise.", Checks: []string{"go-test", "cmd:a `b`"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if st := ParseStep(Page{Title: "Something new"}); st.ID != "" || st.Title != "Something new" {
		t.Fatalf("unkeyed = %+v", st)
	}
}

func TestCheckpointsRoundTrip(t *testing.T) {
	cp := smoke().Checkpoints[0]
	if got := ParseCheckpoint(CheckpointPage(cp)); got != cp {
		t.Fatalf("got %+v", got)
	}
	other := mission.Checkpoint{ID: "C02", After: "S03", Kind: "advisor", Question: "Ship it?"}
	if got := ParseCheckpoint(CheckpointPage(other)); got != other {
		t.Fatalf("got %+v", got)
	}
}

func TestHashIgnoresWhitespaceAndDeprecatedFields(t *testing.T) {
	m := smoke()
	n := smoke()
	n.Goal += "\n"
	n.Steps[0].Agent, n.Steps[0].Output, n.Steps[0].Checks = "any", "step-01.md", nil
	n.Checkpoints[0].Kind = ""
	n.ID, n.Created = "mission-x", "today"
	if Hash(m) != Hash(n) {
		t.Fatal("cosmetic differences changed the hash")
	}
	n.Steps[1].Acceptance = "Different."
	if Hash(m) == Hash(n) {
		t.Fatal("an acceptance edit kept the hash")
	}
}

func TestNeedsRoundTrip(t *testing.T) {
	for _, needs := range []mission.Needs{nil, {}, {"S01"}, {"S01", "S02"}} {
		st := mission.Step{ID: "S03", Title: "Join", Instructions: "Join them.", Needs: needs, Acceptance: "Joined.", Checks: []string{"nonempty-artifact"}}
		if got := ParseStep(StepPage(st)); !reflect.DeepEqual(got, st) {
			t.Fatalf("needs %#v came back as %+v from:\n%s", needs, got, StepPage(st).Body)
		}
	}
	got := ParseStep(Page{Title: "S03 · Join", Body: "Join them.\n\n## Needs\n* `S01`\n- S02 · Left half\n"})
	if !reflect.DeepEqual(got.Needs, mission.Needs{"S01", "S02"}) {
		t.Fatalf("hand-written needs = %q", got.Needs)
	}
}

func TestNeedsChangeTheHash(t *testing.T) {
	m, n := smoke(), smoke()
	n.Steps[1].Needs = mission.Needs{}
	if Hash(m) == Hash(n) {
		t.Fatal("a step that needs nothing kept the hash of one that waits")
	}
}
