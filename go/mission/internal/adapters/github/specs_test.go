package github

import (
	"context"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/github/githubfake"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

func fakeSpecs(t *testing.T, owner string) (*Specs, *githubfake.Server) {
	gh := githubfake.New(t, "aviralmansingka/mission-sandbox")
	return &Specs{Repo: gh.Repo, BaseURL: gh.URL, Owner: owner, Token: func(context.Context) (string, error) { return "tok", nil }}, gh
}

func TestSpecsConformance(t *testing.T) {
	missionstest.RunSpecs(t, func(t *testing.T) missionstest.Tracker {
		s, gh := fakeSpecs(t, "aviralmansingka")
		return missionstest.Tracker{Specs: s, Desk: gh, Count: gh.Count, Notes: gh.Notes, Clock: gh.Now, Person: "aviralmansingka"}
	})
}

func TestSpecsRefuseTicketsFromAnotherRepo(t *testing.T) {
	s, _ := fakeSpecs(t, "")
	tk, err := s.Publish(context.Background(), missionstest.SmokeSpec(), nil)
	if err != nil {
		t.Fatal(err)
	}
	moved := tk
	moved.URL = "https://github.com/someone/else/issues/" + tk.ID
	if _, err := s.Fetch(context.Background(), moved, time.Time{}); err == nil {
		t.Fatal("fetched through a ticket from another repo")
	}
	other := missionstest.SmokeSpec()
	other.Handle = "sandbox/other"
	if _, err := s.Publish(context.Background(), other, &tk); err == nil {
		t.Fatal("published one mission over another's issue")
	}
}

func TestSpecsRecoverFromAFailedLink(t *testing.T) {
	s, gh := fakeSpecs(t, "")
	gh.FailNext("POST sub_issues", 1)
	if _, err := s.Publish(context.Background(), missionstest.SmokeSpec(), nil); err == nil {
		t.Fatal("a failed link reported success")
	}
	tk, err := s.Publish(context.Background(), missionstest.SmokeSpec(), nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.Fetch(context.Background(), tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Spec.Mission.Steps) != 4 || len(snap.Items) != 6 {
		t.Fatalf("recovered spec has %d steps and %d items", len(snap.Spec.Mission.Steps), len(snap.Items))
	}
}

func TestLiveCheckPassesAgainstTheFake(t *testing.T) {
	s, _ := fakeSpecs(t, "aviralmansingka")
	missionstest.RunLive(t, s, "fake")
}
