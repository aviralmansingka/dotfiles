package trackersync

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

func TestViewOfHarnessSmoke(t *testing.T) {
	v := View(missionstest.HarnessSmoke(), nil)
	states := map[string]missions.ItemView{}
	var keys []string
	for _, it := range v.Items {
		states[it.Key] = it
		keys = append(keys, it.Key)
	}
	if got := strings.Join(keys, ","); got != ",S01,S02,C01,S03,S04" {
		t.Fatalf("items %q", got)
	}
	if !states["S01"].Closed || states["S01"].Reason != missions.Completed || !states["C01"].Closed || states["S03"].Closed ||
		states["S03"].State != "running" || states["S04"].State != "pending" || states[""].State != "running" || states[""].Closed {
		t.Fatalf("states %+v", states)
	}
	notes := map[string]missions.Note{}
	for _, n := range v.Notes {
		notes[n.Item+"/"+n.Key] = n
	}
	want := "**running** · sortie 1 · captain `captain-harness-smoke` · branch `mission/harness-smoke`\n\n" +
		"| | Step | State | Attempts |\n|---|---|---|---|\n" +
		"| S01 | Probe each harness binary | passed | 1 of 3 |\n" +
		"| S02 | Claim and heartbeat a step | passed | 1 of 3 |\n" +
		"| C01 | Do the claim and heartbeat look right? | accepted by aviral: \"beats look steady\" | |\n" +
		"| S03 | Run a step end to end with Codex | running (run-3) | 1 of 3 |\n" +
		"| S04 | Report what broke | pending | 0 of 3 |"
	if got := notes["/status"].Body; got != want {
		t.Fatalf("status note:\n%s\nwant:\n%s", got, want)
	}
	run1 := notes["S01/attempt run-1"].Body
	for _, part := range []string{"**run-1** · succeeded · `trooper-harness-smoke-1` · codex `gpt-5-codex` · homelab",
		"2026-12-20 09:02 → 09:20 UTC", "> claude, codex and pi answer --help", "Evidence: `step.md` ("} {
		if !strings.Contains(run1, part) {
			t.Fatalf("attempt note lacks %q:\n%s", part, run1)
		}
	}
	if got := notes["C01/decision 1"].Body; got != `**accept** · aviral · "beats look steady" · covers run-2` {
		t.Fatalf("decision note %q", got)
	}
	if _, ok := notes["S03/attempt run-3"]; !ok {
		t.Fatal("the live attempt has no note")
	}
}

func TestViewClosesFinishedMissionsAndAssignsPendingReviews(t *testing.T) {
	r := missionstest.HarnessSmoke()
	r.State.Checkpoints["C01"] = mission.CheckState{Status: mission.CheckpointPending}
	r.State.Status = mission.StatusCanceled
	v := View(r, nil)
	if top := v.Items[0]; !top.Closed || top.Reason != missions.NotPlanned {
		t.Fatalf("canceled mission %+v", top)
	}
	if c := v.Items[3]; c.Key != "C01" || !c.Assign || c.Closed {
		t.Fatalf("pending review %+v", c)
	}
}
