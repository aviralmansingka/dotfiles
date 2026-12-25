package main

import (
	"context"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

type calmMissions = missions.Missions

type racingMissions struct {
	calmMissions
	moved func() bool
	write func()
	raced *bool
}

func (m racingMissions) SaveMission(ctx context.Context, d missions.Doc, base int, writer string, out []missions.Outbound) (missions.Doc, error) {
	if !*m.raced && m.moved() {
		*m.raced = true
		m.write()
	}
	return m.calmMissions.SaveMission(ctx, d, base, writer, out)
}

func raceOnce(t *testing.T, s *app, h, when string, moved func() bool, act func()) {
	t.Helper()
	calm, raced := s.Store.Runtime, false
	s.Store.Runtime = racingMissions{calmMissions: calm, raced: &raced,
		moved: moved,
		write: func() {
			other := *s.Store
			other.Runtime = calm
			_, e := other.Update(h, "another writer", func(r *mission.Record) error { return nil })
			must(t, e)
		}}
	defer func() { s.Store.Runtime = calm }()
	act()
	if !raced {
		t.Fatalf("no save happened once %s", when)
	}
}

func TestAnotherWriterDoesNotUndoGitWork(t *testing.T) {
	_, s, h := stepFixture(t, 2, true)
	b := load(t, s, h).State.Runtime
	cut := func() bool { return gitFixture(t, b.Cwd, "branch", "--show-current") == b.Branch+"-S01" }
	landed := func() func() bool {
		tip := gitFixture(t, b.Cwd, "rev-parse", b.Branch)
		return func() bool { return gitFixture(t, b.Cwd, "rev-parse", b.Branch) != tip }
	}
	raceOnce(t, s, h, "the step branch is cut", cut, func() { stepClaim(t, s, h, "S01") })
	base := gitFixture(t, b.Cwd, "rev-parse", b.Branch)
	stepCommit(t, b.Cwd, "one.txt", "one\n")
	stepCLI(t, s, stepActor, "complete", h, "S01", "--brief", testBrief(t, successBrief))
	raceOnce(t, s, h, "the step is merged", landed(), func() { general(t, s, "accept", h, "C01", "--note", "reviewed") })
	stepClaim(t, s, h, "S02")
	stepCommit(t, b.Cwd, "two.txt", "two\n")
	raceOnce(t, s, h, "the step is merged", landed(), func() {
		stepCLI(t, s, stepActor, "complete", h, "S02", "--brief", testBrief(t, successBrief))
	})
	if r := load(t, s, h); r.State.Status != mission.StatusSucceeded {
		t.Fatalf("both steps pass: %+v", r.State)
	}
	if n := gitFixture(t, b.Cwd, "rev-list", "--count", base+".."+b.Branch); n != "2" {
		t.Fatalf("each step is merged once, got %s commits", n)
	}
}
