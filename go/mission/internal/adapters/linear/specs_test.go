package linear

import (
	"context"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
)

func fakeSpecs(t *testing.T) (*Specs, *linearfake.Server) {
	lin := linearfake.New(t)
	return &Specs{Team: linearfake.TeamKey, BaseURL: lin.URL, Owner: linearfake.Owner,
		Key: func(context.Context) (string, error) { return "lin_api_test", nil }}, lin
}

func TestSpecsConformance(t *testing.T) {
	missionstest.RunSpecs(t, func(t *testing.T) missionstest.Tracker {
		s, lin := fakeSpecs(t)
		return missionstest.Tracker{Specs: s, Desk: lin, Count: lin.Count, Notes: lin.Notes, Clock: lin.Now, Person: linearfake.Owner}
	})
}

func TestSpecsUseStableIDsAndWorkflowStates(t *testing.T) {
	s, lin := fakeSpecs(t)
	ctx := context.Background()
	tk, err := s.Publish(ctx, missionstest.SmokeSpec(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if tk.ID != stableID("mission:"+linearfake.TeamID+":sandbox/harness-smoke") || tk.Tracker != "linear" {
		t.Fatalf("ticket = %+v", tk)
	}
	c01, ok := lin.Issue(stableID(tk.ID + ":C01"))
	if !ok || c01.State != "st-backlog" || c01.Parent != tk.ID {
		t.Fatalf("checkpoint = %+v", c01)
	}
	if err := s.Project(ctx, tk, missionViews("C01", "pending", true)); err != nil {
		t.Fatal(err)
	}
	if c01, _ = lin.Issue(c01.ID); c01.State != "st-review" || c01.Assignee != linearfake.Owner {
		t.Fatalf("pending checkpoint = %+v", c01)
	}
	other := missionstest.SmokeSpec()
	other.Handle = "sandbox/other"
	if _, err := s.Publish(ctx, other, &tk); err == nil {
		t.Fatal("published one mission over another's ticket")
	}
	lin.FailNext("MissionIssueCreate", 1)
	if _, err := s.Publish(ctx, other, nil); err == nil {
		t.Fatal("a failed create reported success")
	}
	if _, err := s.Publish(ctx, other, nil); err != nil {
		t.Fatal(err)
	}
	if n := lin.Count(); n != 12 {
		t.Fatalf("%d issues after a retried create, want 12", n)
	}
	if _, err := s.Fetch(ctx, tk, time.Time{}); err != nil {
		t.Fatal(err)
	}
}

func missionViews(key, state string, assign bool) missions.View {
	return missions.View{Items: []missions.ItemView{{Key: key, State: state, Assign: assign}}}
}

func TestLiveCheckPassesAgainstTheFake(t *testing.T) {
	s, _ := fakeSpecs(t)
	missionstest.RunLive(t, s, "fake")
}
