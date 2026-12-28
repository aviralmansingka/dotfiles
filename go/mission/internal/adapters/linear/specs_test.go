package linear

import (
	"context"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
	"mission.local/prototype/internal/ports/missions/specmd"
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

func TestALongModelNameStaysALabel(t *testing.T) {
	s, _ := fakeSpecs(t)
	ctx := context.Background()
	model50 := strings.Repeat("m", 44)
	model70 := strings.Repeat("n", 64)
	spec := missionstest.SmokeSpec()
	spec.Mission.Labels["captain_model"] = strings.Repeat("c", 60)
	spec.Mission.Steps[0].Labels["model"] = model50
	spec.Mission.Steps[1].Labels["model"] = model70
	tk, err := s.Publish(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.Fetch(ctx, tk, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if specmd.Hash(snap.Spec.Mission) != specmd.Hash(spec.Mission) {
		t.Fatalf("fetched spec differs: %+v", snap.Spec.Mission)
	}
	if got := snap.Spec.Mission.Steps[0].Labels["model"]; got != model50 {
		t.Fatalf("model %q, want %q", got, model50)
	}
	if got := snap.Spec.Mission.Steps[1].Labels["model"]; got != model70 {
		t.Fatalf("model %q, want %q", got, model70)
	}
	if got := snap.Spec.Mission.Labels["captain_model"]; got != strings.Repeat("c", 60) {
		t.Fatalf("captain_model %q", got)
	}
	tooLong := missionstest.SmokeSpec()
	tooLong.Mission.Steps[3].Labels["model"] = strings.Repeat("x", 81)
	if _, err := s.Publish(ctx, tooLong, &tk); err == nil {
		t.Fatal("a label name over 80 characters was accepted")
	}
}

func TestLiveCheckPassesAgainstTheFake(t *testing.T) {
	s, _ := fakeSpecs(t)
	missionstest.RunLive(t, s, "fake")
}

func TestParkedUsesInProgressUnlessOverridden(t *testing.T) {
	for _, tc := range []struct {
		name, override, want string
	}{
		{"default", "", "st-progress"},
		{"override", "In Review", "st-review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, lin := fakeSpecs(t)
			if tc.override != "" {
				s.States = map[string]string{"parked": tc.override}
			}
			ctx := context.Background()
			tk, err := s.Publish(ctx, missionstest.SmokeSpec(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Project(ctx, tk, missionViews("", "parked", false)); err != nil {
				t.Fatal(err)
			}
			if top, ok := lin.Issue(tk.ID); !ok || top.State != tc.want {
				t.Fatalf("parked issue state = %+v, want %s", top, tc.want)
			}
		})
	}
}

func TestMergingUsesInReviewUnlessOverridden(t *testing.T) {
	for name, tc := range map[string]struct {
		states map[string]string
		want   string
	}{
		"default":  {nil, "st-review"},
		"override": {map[string]string{"merging": "In Progress"}, "st-progress"},
	} {
		t.Run(name, func(t *testing.T) {
			s, lin := fakeSpecs(t)
			s.States = tc.states
			tk, err := s.Publish(t.Context(), missionstest.SmokeSpec(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Project(t.Context(), tk, missionViews("", "merging", false)); err != nil {
				t.Fatal(err)
			}
			if top, ok := lin.Issue(tk.ID); !ok || top.State != tc.want {
				t.Fatalf("merging issue state = %+v, want %s", top, tc.want)
			}
		})
	}
}
