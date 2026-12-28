package mission_test

import (
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func landed(t *testing.T) mission.Record {
	t.Helper()
	r := apply(t, fresh(shape(1, nil)), mv("start"), mv("claim", "S01"), mission.Move{Event: "complete", Step: "S01", Lands: true})
	r.State.Runtime = &mission.RuntimeBinding{Branch: "mission/lifecycle", Base: "main"}
	r.State.PullRequest = &mission.PullRequest{URL: "https://github.com/acme/widgets/pull/7", Number: 7}
	return r
}

func look(head string, troubles ...mission.Trouble) mission.PullLook {
	l := mission.PullLook{Head: head, Troubles: troubles}
	for _, known := range []mission.Trouble{mission.TroubleConflict, mission.TroubleChecks, mission.TroubleChanges, mission.TroubleClosed} {
		found := false
		for _, t := range troubles {
			found = found || t == known
		}
		if !found {
			l.Gone = append(l.Gone, known)
		}
	}
	for _, t := range troubles {
		l.Reasons = append(l.Reasons, "It has "+string(t)+".")
	}
	return l
}

func TestAPullRequestTroubleIsToldOncePerCommit(t *testing.T) {
	r := landed(t)
	steps := []struct {
		name string
		look mission.PullLook
		want string
	}{
		{"clean", look("a"), ""},
		{"conflict", look("a", mission.TroubleConflict), "It has conflict."},
		{"same conflict", look("a", mission.TroubleConflict), ""},
		{"and a failed check", look("a", mission.TroubleConflict, mission.TroubleChecks), "It has checks."},
		{"unknown", mission.PullLook{Head: "a"}, ""},
		{"still there", look("a", mission.TroubleConflict, mission.TroubleChecks), ""},
		{"new push, still a conflict", look("b", mission.TroubleConflict), "It has conflict."},
		{"solved", look("b"), ""},
		{"again on the same commit", look("b", mission.TroubleConflict), "It has conflict."},
	}
	for _, s := range steps {
		r.LookedAt(s.look)
		if r.State.MergeNote != s.want {
			t.Errorf("%s: note %q, want %q", s.name, r.State.MergeNote, s.want)
		}
	}
	if r.LookedAt(look("b", mission.TroubleConflict)) {
		t.Error("an unchanged look was written")
	}
}

func TestLeavingTheMergeQueueIsToldOnce(t *testing.T) {
	r := landed(t)
	queued := look("a")
	queued.Queued = true
	r.LookedAt(queued)
	r.LookedAt(look("a"))
	if !strings.Contains(r.State.MergeNote, "left the merge queue") || r.MergeWait() != "left the merge queue" {
		t.Fatalf("note %q, wait %q", r.State.MergeNote, r.MergeWait())
	}
	r.LookedAt(look("a"))
	if r.State.MergeNote != "" {
		t.Fatalf("told again: %q", r.State.MergeNote)
	}
	r.LookedAt(queued)
	r.LookedAt(look("a"))
	if r.State.MergeNote == "" {
		t.Fatal("a second time in the queue was not told")
	}
}

func addFix(t *testing.T, r mission.Record, text string) mission.Record {
	t.Helper()
	next, step := r.Mission, r.FixStep(text)
	next.Steps = append(append([]mission.Step{}, r.Mission.Steps...), step)
	must(t, r.Redefine(next, "sha256:next"))
	return apply(t, r, mv("claim", step.ID), mv("complete", step.ID))
}

func TestThreeFixesForOneTroubleTellTheGeneralOnce(t *testing.T) {
	r := landed(t)
	r.LookedAt(look("h0", mission.TroubleConflict))
	stuck := 0
	for i, head := range []string{"h1", "h2", "h3", "h4", "h5"} {
		r = addFix(t, r, "Merge main "+head)
		if r.State.Status != mission.StatusMerging || r.State.PullRequest.Number != 7 {
			t.Fatalf("after fix %d: %s", i+1, r.State.Status)
		}
		r.LookedAt(look(head, mission.TroubleConflict))
		if r.State.MergeStuck != "" {
			stuck++
			if i != 2 || !strings.Contains(r.State.MergeStuck, "S02 Merge main h1; S03 Merge main h2; S04 Merge main h3") {
				t.Fatalf("after fix %d: %q", i+1, r.State.MergeStuck)
			}
		}
		if (r.State.MergeNote == "") != (i >= 2) {
			t.Fatalf("after fix %d the captain got %q", i+1, r.State.MergeNote)
		}
	}
	if stuck != 1 {
		t.Fatalf("the general was told %d times", stuck)
	}
	r.LookedAt(look("h5"))
	r.LookedAt(look("h5", mission.TroubleConflict))
	if r.State.MergeNote == "" || r.State.MergeStuck != "" {
		t.Fatal("a solved trouble starts over")
	}
}

func TestAFixStepCarriesTheLastStepsChecks(t *testing.T) {
	r := landed(t)
	r.Mission.Steps[0].Checks = []string{"cmd:true"}
	st := r.FixStep("Take main in\n\nKeep both sides.")
	if st.ID != "S02" || st.Title != "Fix: Take main in" || len(st.Checks) != 1 || st.Acceptance == "" {
		t.Fatalf("%+v", st)
	}
	for _, want := range []string{"Keep both sides.", "`git merge`", "`origin/main`", "Never rebase, never force-push"} {
		if !strings.Contains(st.Instructions, want) {
			t.Errorf("instructions lack %q:\n%s", want, st.Instructions)
		}
	}
	if _, e := mission.Transition(apply(t, fresh(shape(1, nil)), mv("start")), mv("fix"), captain); e == nil {
		t.Error("a running mission took a fix")
	}
}

func TestWhatAMergingMissionWaitsFor(t *testing.T) {
	r := landed(t)
	if got := r.MergeWait(); got != "waiting for GitHub" {
		t.Errorf("before the first look: %q", got)
	}
	l := look("a")
	l.Detail = "checks running"
	r.LookedAt(l)
	if got := r.MergeWait(); got != "checks running" {
		t.Errorf("looked at: %q", got)
	}
	r.LookedAt(look("a", mission.TroubleConflict))
	next, step := r.Mission, r.FixStep("Merge main")
	next.Steps = append(append([]mission.Step{}, r.Mission.Steps...), step)
	must(t, r.Redefine(next, "sha256:next"))
	if got := r.MergeWait(); r.State.Status != mission.StatusRunning || got != "fixing a conflict" {
		t.Errorf("%s: %q", r.State.Status, got)
	}
	r = landed(t)
	r.State.PullRequest = &mission.PullRequest{Error: "HTTP 502"}
	if got := r.MergeWait(); got != "the pull request did not open" {
		t.Errorf("failed: %q", got)
	}
}

func TestCheckEveryLabel(t *testing.T) {
	r := fresh(shape(1, map[string]string{"check_every": "15m"}))
	if got := r.CheckEvery(30 * time.Minute); got != 15*time.Minute {
		t.Errorf("label: %s", got)
	}
	r.State.Parked = &mission.Park{Target: "x", CheckEvery: "10m"}
	r.State.Status = mission.StatusParked
	if got := r.CheckEvery(30 * time.Minute); got != 10*time.Minute {
		t.Errorf("this wait: %s", got)
	}
	r.State.Parked.CheckEvery = "off"
	if got := r.CheckEvery(30 * time.Minute); got != 0 {
		t.Errorf("off: %s", got)
	}
	if got := fresh(shape(1, nil)).CheckEvery(30 * time.Minute); got != 30*time.Minute {
		t.Errorf("default: %s", got)
	}
	for _, bad := range []string{"4m", "0", "-1m", "soon"} {
		if _, e := mission.ParseCheckEvery(bad); e == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if d, e := mission.ParseCheckEvery("5m"); e != nil || d != 5*time.Minute {
		t.Errorf("5m: %s %v", d, e)
	}
}
