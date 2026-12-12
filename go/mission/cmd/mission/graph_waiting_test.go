package main

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestWaitingGraphFiltersMergedNeeds(t *testing.T) {
	s, h := dagFixture(t)
	for status, want := range map[string]string{"pending": "needs S02, S03", "accepted": "needs S03"} {
		_, err := s.mutate(h, func(r *mission.Record) error {
			r.State.Steps["S02"] = mission.StepState{Status: "merged"}
			r.State.Checkpoints["C01"] = mission.CheckState{Status: status}
			return nil
		})
		must(t, err)
		v, err := cli(t, s, "steps", h, "--state", "waiting")
		must(t, err)
		lines := humanLines(v, nil)
		if len(lines) != 1 || !strings.Contains(lines[0], "S02 + S03 → S04 · Waiting ("+want+")") {
			t.Fatalf("want %q on the filtered board, got %v", want, lines)
		}
	}
}
