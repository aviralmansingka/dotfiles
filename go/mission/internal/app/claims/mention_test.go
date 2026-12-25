package claims

import (
	"context"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestClaimedTrooperCanBeTaggedBeforeItPosts(t *testing.T) {
	s, h := fixture(t)
	t.Setenv("USER", "ana")
	c, e := s.Claim(h, "S01", RunSpec{Actor: "trooper-test-mission-1", Harness: "claude"})
	must(t, e)
	_, e = s.Release(h, "S01", c.Attempt.ID, "done without a word")
	must(t, e)
	b, e := s.Bus()
	must(t, e)
	actors, e := b.Actors(context.Background())
	must(t, e)
	m, e := bus.ResolveMentions("m/"+h, "ana", "@trooper-1 what did you change?", actors)
	must(t, e)
	if len(m) != 1 || m[0] != "ana/trooper-test-mission-1" {
		t.Fatalf("mentions = %q", m)
	}
}

func TestClaimRegistersOnlyCrew(t *testing.T) {
	s, h := fixture(t)
	t.Setenv("USER", "bo")
	_, e := s.Claim(h, "S01", RunSpec{Actor: "claude", Harness: "claude"})
	must(t, e)
	b, e := s.Bus()
	must(t, e)
	actors, e := b.Actors(context.Background())
	must(t, e)
	for _, a := range actors {
		if a.ID == "bo/claude" {
			t.Fatal("a claim under a harness's name must not make it taggable")
		}
	}
}
