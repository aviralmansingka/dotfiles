package verify

import (
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker/trackertest"
)

func TestSyncAfterWriteFinalFailure(t *testing.T) {
	s, h := fixture(t, mission.Labels{"attempts": "1", "sorties": "1"})
	claimTest(t, s, h)
	f := &trackertest.Fake{}
	s.Mirror = f
	s.wire()
	b := ledger.ParseBriefing(failureBrief)
	_, err := s.Fail(h, "S01", "", "", &b)
	must(t, err)
	if len(f.Calls) != 2 || f.Calls[0].Event.Kind != "step-failed" || f.Calls[1].Event.Kind != "failed" || f.Calls[1].Event.Briefing != failureBrief {
		t.Fatalf("missing failure briefing: %+v", f.Calls)
	}
}
