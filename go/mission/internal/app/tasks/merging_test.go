package tasks

import (
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestAMergingMissionsLastStepWaitsForTheMerge(t *testing.T) {
	l := newLab(t)
	h := l.mission(t, "merging", []string{"Build", "Ship"}, nil, func(r *mission.Record) {
		r.State.Status = mission.StatusMerging
		r.State.Merge = &mission.Merge{Detail: "checks running"}
		r.State.PullRequest = &mission.PullRequest{URL: "https://github.com/acme/widgets/pull/7", Number: 7}
		for _, id := range []string{"S01", "S02"} {
			r.State.Steps[id] = mission.StepState{Status: mission.StepPassed}
		}
	})
	got, e := l.src.List()
	must(t, e)
	by := byID(t, got)
	if first, last := by[h+"/S01"], by[h+"/S02"]; first.State != Completed || last.State != Waiting || last.Reason != "merging · checks running" {
		t.Fatalf("%+v\n%+v", first, last)
	}
}
