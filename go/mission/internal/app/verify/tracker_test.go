package verify

import (
	"errors"
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type pushes struct {
	handles []string
	fail    error
}

func (p *pushes) push(h string) error {
	p.handles = append(p.handles, h)
	return p.fail
}

func tracked(s *testApp) *pushes {
	p := &pushes{}
	s.Tracked = func(mission.Repo) bool { return true }
	s.Push = p.push
	s.wire()
	return p
}

func kinds(r mission.Record) []string {
	var out []string
	for _, e := range r.State.Outbox {
		out = append(out, e.Kind)
	}
	return out
}

func TestTrackedWritesQueueEventsAndPush(t *testing.T) {
	s, h := fixture(t, mission.Labels{"attempts": "1", "sorties": "1"})
	p := tracked(s)
	r := load(t, s, h)
	m := r.Mission
	m.Goal = "new goal"
	_, err := s.EditMission(h, m, r.State.Revision, false)
	must(t, err)
	if len(p.handles) != 1 || p.handles[0] != h {
		t.Fatalf("an edit did not push: %v", p.handles)
	}
	if got := kinds(load(t, s, h)); len(got) != 1 || got[0] != "define" {
		t.Fatalf("an edit queued %v", got)
	}
	claimTest(t, s, h)
	p.fail = errors.New("github: 502")
	b := ledger.ParseBriefing(failureBrief)
	_, err = s.Fail(h, "S01", "", "", &b)
	must(t, err)
	got := kinds(load(t, s, h))
	if len(got) < 4 || got[len(got)-2] != "step-failed" || got[len(got)-1] != "failed" {
		t.Fatalf("a failed push must keep every event queued: %v", got)
	}
}

func TestUntrackedWritesQueueNothing(t *testing.T) {
	s, h := fixture(t)
	p := &pushes{}
	s.Tracked = func(mission.Repo) bool { return false }
	s.Push = p.push
	s.wire()
	claimTest(t, s, h)
	if r := load(t, s, h); len(r.State.Outbox) != 0 || len(p.handles) != 0 {
		t.Fatalf("an untracked mission queued %v and pushed %v", kinds(r), p.handles)
	}
}
