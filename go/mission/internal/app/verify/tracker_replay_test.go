package verify

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/trackertest"
)

func TestTrackerReplayAfterEdit(t *testing.T) {
	s, h := fixture(t)
	fake := &trackertest.Fake{}
	s.Mirror = fake
	s.wire()
	r := load(t, s, h)
	m := r.Mission
	m.Goal = "new goal"
	_, err := s.EditMission(h, m, r.State.Revision, false)
	must(t, err)
	if len(fake.Calls) != 1 || fake.Calls[0].Event.Kind != "define" || fake.Calls[0].Record.Goal != m.Goal {
		t.Fatalf("definition was not synced after removing edit journal: %+v", fake.Calls)
	}
	c := claimTest(t, s, h)
	data := []byte("private file contents")
	name := "report.txt"
	must(t, vaultfs.AtomicWrite(filepath.Join(filepath.Dir(s.Artifacts(c)), name), data))
	_, err = s.Progress(h, c.Attempt.ID, "", mission.Progress{ID: "progress", Summary: "proof", Status: "ready"}, []string{"artifacts/001/" + name})
	must(t, err)
	fake.OnSync = func(tracker.Record, tracker.Event) (*mission.Ticket, error) { return nil, errors.New("down") }
	brief := ledger.ParseBriefing(successBrief)
	_, err = s.Complete(h, "S01", CompleteReq{Briefing: &brief})
	must(t, err)
	first := fake.Calls[len(fake.Calls)-1].Event
	if first.Kind != "step-completed" || len(first.Evidence) != 2 || first.Evidence[1] != (mission.Evidence{Path: name, Hash: mission.Digest(data)}) {
		t.Fatalf("missing progress evidence: %+v", first)
	}
	restarted, err := openApp(t, s.Files.VaultPath())
	must(t, err)
	restarted.Mirror = fake
	restarted.wire()
	fake.Calls, fake.OnSync = nil, nil
	_, err = restarted.checkpoint(h, "C01", "accept", "ok", "general", 0)
	must(t, err)
	if len(fake.Calls) != 2 || !reflect.DeepEqual(first, fake.Calls[0].Event) || fake.Calls[1].Event.Kind != "checkpoint-decided" {
		t.Fatalf("retry did not send the same event first: %+v", fake.Calls)
	}
}
