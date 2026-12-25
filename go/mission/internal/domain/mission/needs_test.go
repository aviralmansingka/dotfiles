package mission_test

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"mission.local/prototype/internal/domain/mission"
)

func branching(needs map[string]mission.Needs, steps int, after ...string) mission.Mission {
	m := shape(steps, nil, after...)
	for i, st := range m.Steps {
		if need, ok := needs[st.ID]; ok {
			m.Steps[i].Needs = need
		}
	}
	return m
}

func diamond(after ...string) mission.Mission {
	return branching(map[string]mission.Needs{"S03": {"S01"}, "S04": {"S02", "S03"}}, 4, after...)
}

func wantReady(t *testing.T, r mission.Record, want ...string) {
	t.Helper()
	var got []string
	for _, st := range mission.ReadySteps(r.Mission, r.State) {
		got = append(got, st.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ready = %v, want %v", got, want)
	}
	next, e := mission.NextStep(r.Mission, r.State)
	if (len(want) == 0) != (e != nil) || len(want) > 0 && next.ID != want[0] {
		t.Fatalf("next = %s, %v, want the first of %v", next.ID, e, want)
	}
}

func finished(t *testing.T, r mission.Record, steps ...string) mission.Record {
	t.Helper()
	for _, step := range steps {
		if r.State.Claim(step) == nil {
			r, _ = claimed(t, r, step)
		}
		a := r.State.Claim(step)
		a.ArtifactWritten("sha256:" + step)
		must(t, r.CompleteRun(a, "", ""))
	}
	return r
}

func TestStepsNeedTheStepBeforeThem(t *testing.T) {
	r := begun(t, shape(3, nil))
	if r.Mission.Branching() {
		t.Fatal("a mission without needs branches")
	}
	for _, id := range []string{"S01", "S02", "S03"} {
		wantReady(t, r, id)
		r = finished(t, r, id)
	}
	if r.State.Status != mission.StatusSucceeded {
		t.Fatalf("mission is %s", r.State.Status)
	}
}

func TestInvalidNeedsAreRefused(t *testing.T) {
	for code, needs := range map[string]mission.Needs{"unknown_need": {"S09"}, "self_need": {"S01"}, "needs_cycle": {"S03"}, "invalid_step": {"S02", "S02"}} {
		wantCode(t, mission.Validate(branching(map[string]mission.Needs{"S01": needs}, 3)), code)
	}
	must(t, mission.Validate(branching(map[string]mission.Needs{"S01": {"S02"}, "S02": {}}, 3)))
}

func TestNeedsSurviveStorage(t *testing.T) {
	b, e := yaml.Marshal(shape(2, nil))
	must(t, e)
	if strings.Contains(string(b), "needs") {
		t.Fatalf("a mission without needs stores them:\n%s", b)
	}
	b, e = yaml.Marshal(branching(map[string]mission.Needs{"S02": {}, "S03": {"S01"}}, 3))
	must(t, e)
	var got mission.Mission
	must(t, yaml.Unmarshal(b, &got))
	wantReady(t, fresh(got), "S01", "S02")
	r := fresh(got)
	if again := snapshot(t, r); !strings.Contains(again, `"needs":[]`) || !strings.Contains(again, `"needs":["S01"]`) {
		t.Fatalf("needs in JSON: %s", again)
	}
}

func TestIndependentStepsRunTogether(t *testing.T) {
	r := finished(t, begun(t, diamond()), "S01")
	wantReady(t, r, "S02", "S03")
	r, _ = claimed(t, r, "S02")
	wantReady(t, r, "S03")
	r, _ = claimed(t, r, "S03")
	wantReady(t, r)
	if len(r.State.Held()) != 2 || r.State.Claim("S02") == nil || r.State.Claim("S03") == nil {
		t.Fatalf("held: %+v", r.State.Held())
	}
	_, e := r.ClaimedRun("", "")
	wantCode(t, e, "usage")
	r = finished(t, r, "S03")
	if held := r.State.Held(); len(held) != 1 || r.State.Active != held[0].ID || r.State.Current != "S02" || r.State.Status != mission.StatusRunning {
		t.Fatalf("after S03: %+v", r.State)
	}
	wantReady(t, r)
	r = finished(t, r, "S02")
	wantReady(t, r, "S04")
	if r = finished(t, r, "S04"); r.State.Status != mission.StatusSucceeded {
		t.Fatalf("mission is %s", r.State.Status)
	}
}

func TestCheckpointHoldsOnlyItsDependents(t *testing.T) {
	r := finished(t, begun(t, diamond("S02")), "S01", "S02")
	if r.State.Status != mission.StatusWaiting || r.State.Pending != "C01" {
		t.Fatalf("pending review: %+v", r.State)
	}
	wantReady(t, r, "S03")
	r = finished(t, r, "S03")
	wantReady(t, r)
	if r.State.Status != mission.StatusWaiting || r.State.Pending != "C01" {
		t.Fatalf("a sibling cleared the review: %+v", r.State)
	}
	must(t, r.Decide("C01", mission.RulingAccept, "aviral", "ok"))
	wantReady(t, r, "S04")
}

func TestRevisionKeepsTheSibling(t *testing.T) {
	r := finished(t, begun(t, diamond("S02")), "S01", "S02", "S03")
	must(t, r.Decide("C01", mission.RulingRevise, "aviral", "again"))
	if !r.State.Passed("S03") || r.State.Status != mission.StatusRunning {
		t.Fatalf("after the revision: %+v", r.State)
	}
	wantReady(t, r, "S02")
}

func TestReviewDuringASiblingRun(t *testing.T) {
	r := finished(t, begun(t, diamond("S02")), "S01")
	r, _ = claimed(t, r, "S02")
	r, _ = claimed(t, r, "S03")
	r = finished(t, r, "S02")
	if r.State.Pending != "C01" || r.State.Status != mission.StatusRunning {
		t.Fatalf("review beside a run: %+v", r.State)
	}
	must(t, r.Decide("C01", mission.RulingAccept, "aviral", "ok"))
	if r.State.Claim("S03") == nil || r.State.Pending != "" || r.State.Status != mission.StatusRunning {
		t.Fatalf("accepting ended the sibling: %+v", r.State)
	}
}

func TestReleasingARunReturnsToTheReview(t *testing.T) {
	r := finished(t, begun(t, diamond("S02")), "S01", "S02")
	r, a := claimed(t, r, "S03")
	r.State.Release(a, "stop", "")
	if r.State.Pending != "C01" || r.State.Status != mission.StatusWaiting {
		t.Fatalf("after the release: %+v", r.State)
	}
	wantReady(t, r, "S03")
}

func TestASpentStepEndsItsSiblings(t *testing.T) {
	m := diamond()
	m.Labels = mission.Labels{"attempts": "1", "sorties": "1"}
	r := finished(t, begun(t, m), "S01")
	r, a := claimed(t, r, "S02")
	r, _ = claimed(t, r, "S03")
	must(t, r.FailRun(r.State.Claim("S02"), "broken", ""))
	if r.State.Status != mission.StatusFailed || len(r.State.Held()) != 0 || r.State.Active != "" {
		t.Fatalf("after the failure of %s: %+v", a.Step, r.State)
	}
	if s := r.State.Attempts[len(r.State.Attempts)-1]; s.Step != "S03" || s.Status != mission.AttemptReleased {
		t.Fatalf("sibling: %+v", s)
	}
}

func TestMissingWorkIsOnlyUpstream(t *testing.T) {
	r := finished(t, begun(t, diamond()), "S01")
	must(t, r.MissingBefore("S03"))
	if e := wantCode(t, r.MissingBefore("S04"), "step_blocked"); !strings.Contains(e.Message, "S02") || !strings.Contains(e.Message, "S03") {
		t.Fatalf("missing: %s", e.Message)
	}
}
