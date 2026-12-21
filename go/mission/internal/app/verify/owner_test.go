package verify

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/missionstore"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

func TestNeverRunBriefIsRebaselined(t *testing.T) {
	s, h, _ := recordFixture(t)
	editOutside(t, s, h, "Edited after defining the mission")
	editOutside(t, s, h, "Edited twice")
	out, e := s.Complete(h, "S01", CompleteReq{Evidence: []string{"abc1234"}, Note: "Done", Actor: "owner"})
	must(t, e)
	if out.Status != "succeeded" {
		t.Fatalf("complete after a brief edit: %+v", out)
	}
	j, e := s.Records.(*missionstore.Store).Runtime.MissionJournal(context.Background(), h)
	must(t, e)
	if !slices.ContainsFunc(j, func(e missions.JournalEntry) bool { return strings.Contains(e.Writer, "brief re-baselined") }) {
		t.Fatalf("journal misses the re-baseline: %+v", j)
	}
}

func TestCompleteRunsChecksInCwd(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	result(t, s, c, "work done")
	_, e := s.mutate(h, func(r *mission.Record) error {
		st := *r.State.Attempts[0].Definition
		st.Checks = []string{"cmd:test -f marker"}
		r.State.Attempts[0].Definition = &st
		r.State.Attempts[0].Cwd = "/gone/checkout"
		return nil
	})
	must(t, e)
	_, e = s.Complete(h, "S01", CompleteReq{})
	wantCode(t, e, "missing_checkout")
	if !strings.Contains(e.Error(), "/gone/checkout") || !strings.Contains(e.Error(), "--cwd") {
		t.Fatalf("missing checkout must name the directory and --cwd: %v", e)
	}
	_, e = s.Complete(h, "S01", CompleteReq{Cwd: "/also/gone"})
	wantCode(t, e, "missing_checkout")
	dir := t.TempDir()
	must(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("ok"), 0600))
	out, e := s.Complete(h, "S01", CompleteReq{Cwd: dir})
	must(t, e)
	if out.Status != "succeeded" || out.Attempt != c.Attempt.ID {
		t.Fatalf("complete in --cwd: %+v", out)
	}
}
