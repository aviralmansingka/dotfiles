package missionboard

import (
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

func TestAMergingMissionIsRunningAndSaysWhatItWaitsFor(t *testing.T) {
	l := newLab(t)
	next := time.Now().Add(time.Hour).Truncate(time.Second)
	h := l.mission(t, "merging", nil, func(r *mission.Record) {
		r.State.Status = mission.StatusMerging
		r.State.Merge = &mission.Merge{Since: l.at(0), Detail: "in the merge queue"}
		r.State.PullRequest = &mission.PullRequest{URL: "https://github.com/acme/widgets/pull/7", Number: 7}
		r.State.Checkup = &mission.Checkup{Next: next.Format(time.RFC3339Nano)}
	})
	c := cards(t, l)[h]
	if c.Lane != LaneRunning || c.Merging != "in the merge queue" || c.PullURL != "https://github.com/acme/widgets/pull/7" || !c.NextCheck.Equal(next) {
		t.Fatalf("%+v", c)
	}
}
