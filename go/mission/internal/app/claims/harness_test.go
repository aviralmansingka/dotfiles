package claims

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestDecisionReplyBriefingUsesHarnessDelivery(t *testing.T) {
	for _, name := range []string{"pi", "claude", "agy", ""} {
		t.Run(name, func(t *testing.T) {
			r := mission.Record{
				Handle: "dotfiles/decision-delivery",
				State: mission.State{
					Active: "attempt-1",
					Attempts: []mission.Attempt{{
						ID: "attempt-1", Step: "S01", Status: "running", Harness: name,
						Brief: "Keep the assigned step instructions.",
					}},
				},
			}
			text := stepBrief(r, mission.Step{ID: "S01"})
			for _, line := range []string{
				"After you ask for a decision, keep working on anything unblocked.",
				"The reply arrives in this Pi session automatically.",
				"Do not poll or wait for the reply.",
			} {
				if strings.Contains(text, line) != (name == "pi") {
					t.Errorf("%s decision delivery must match its harness: missing or unexpected %q in %q", name, line, text)
				}
			}
			if !strings.Contains(text, r.State.Attempts[0].Brief) {
				t.Fatal("delivery guidance replaced the assigned step instructions")
			}
		})
	}
}
