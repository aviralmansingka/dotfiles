package ticketmd_test

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/ticketmd"
)

func TestBlockHashAndRepair(t *testing.T) {
	r := tracker.Record{Goal: "old goal", Labels: mission.Labels{"update_every": "3m", "evidence_count": "2"}}
	body := ticketmd.Body(r, "")
	for _, want := range []string{"3m", "evidence 2"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q: %s", want, body)
		}
	}
	r.Ticket = &mission.Ticket{BlockHash: mission.Digest([]byte(body))}
	r.Goal = "new goal"
	before, after := "my notes\r\n", "\nend notes "
	for _, old := range []string{body, strings.ReplaceAll(body, "old goal", "changed")} {
		next, hash, comment := ticketmd.Render(r, before+old+after)
		want := ticketmd.Body(r, "")
		if next != before+want+after || hash != mission.Digest([]byte(want)) || (comment != "") != (old != body) {
			t.Fatalf("unexpected replacement %q, %s, %q", next, hash, comment)
		}
	}
}
