package sortie

import (
	"testing"

	"mission.local/prototype/internal/app/ledger"
	"mission.local/prototype/internal/domain/mission"
)

type contended struct {
	ledger.Records
	raced bool
}

func (c *contended) Update(h, writer string, fn func(*mission.Record) error) (mission.Record, error) {
	return c.Records.Update(h, writer, func(r *mission.Record) error {
		if e := fn(r); e != nil || c.raced {
			return e
		}
		c.raced = true
		_, e := c.Records.Update(h, writer, func(*mission.Record) error { return nil })
		return e
	})
}

func TestResumeRestartsEachRunOnceWhenTheSaveIsRetried(t *testing.T) {
	s, h := fixture(t)
	t.Setenv("REX_SESSION", "")
	t.Setenv("REX_BLOCK", "")
	_, e := s.Start(h, "general")
	must(t, e)
	run := claimTest(t, s, h).Attempt.ID
	_, e = s.Sorties.Stop(h, "pause", "general")
	must(t, e)
	_, e = s.Ledger.Update(h, func(r *mission.Record) error {
		r.State.Attempts[0].Machine = "elsewhere"
		return nil
	})
	must(t, e)
	race := &contended{Records: s.Records}
	s.Records = race
	s.wire()
	v, e := s.Resume(h, "general")
	must(t, e)
	if !race.raced || len(v.Runs) != 1 || v.Runs[0].Run != run {
		t.Fatalf("raced %v, runs %+v", race.raced, v.Runs)
	}
}
