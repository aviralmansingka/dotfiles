package trackertest

import (
	"maps"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

func sample() mission.Mission {
	m := mission.Mission{
		ID: "mission-test", Repo: "dotfiles", Slug: "tracker-test", Kind: "implementation",
		Title: "Test tracker", Goal: "Preserve labels", Body: "Include custom fields.",
		Labels: mission.Labels{"team.area": "infra", "custom/flag": ""},
		Steps: []mission.Step{
			{Title: "Inspect", Labels: mission.Labels{"team.area": "tools", "custom/size": "a=b"}},
			{Title: "Verify", Labels: mission.Labels{"team.area": "qa"}},
		},
		Checkpoints: []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Proceed?"}},
	}
	mission.NormalizeMission(&m)
	return m
}

func checkLabels(t *testing.T, got, want mission.Labels) {
	t.Helper()
	for k, v := range want {
		if value, ok := got[k]; !ok || value != v {
			t.Fatalf("projected labels %v missing %q=%q", got, k, v)
		}
	}
}

func Run(t *testing.T, s tracker.Tracker, create func(mission.Mission) (mission.Record, error)) {
	t.Helper()
	created, err := create(sample())
	if err != nil {
		t.Fatal(err)
	}
	m := sample()
	handle := m.Repo + "/" + m.Slug
	check := func(t *testing.T, r mission.Record) {
		t.Helper()
		if r.Handle != handle || !maps.Equal(r.Mission.Labels, m.Labels) || len(r.Mission.Steps) != len(m.Steps) {
			t.Fatalf("mission = %+v", r)
		}
		p := tracker.Project(r)
		if p.Handle != handle || p.Title != m.Title || p.Goal != m.Goal || p.Body != m.Body || p.State != "ready" ||
			p.SpecHash == "" || p.SpecHash != created.State.SpecHash || len(p.Steps) != len(m.Steps) {
			t.Fatalf("Project = %+v", p)
		}
		checkLabels(t, p.Labels, m.Labels)
		for i, step := range m.Steps {
			if got := r.Mission.Steps[i]; got.ID != step.ID || !maps.Equal(got.Labels, step.Labels) {
				t.Fatalf("step = %+v, want %+v", got, step)
			}
			if got := p.Steps[i]; got.ID != step.ID || got.Title != step.Title || got.State != "pending" {
				t.Fatalf("projected step = %+v", got)
			}
			checkLabels(t, p.Steps[i].Labels, step.Labels)
		}
		want := tracker.Checkpoint{ID: "C01", After: "S01", Question: "Proceed?", State: "not_reached"}
		if len(p.Checkpoints) != 1 || p.Checkpoints[0] != want {
			t.Fatalf("checkpoints = %+v, want %+v", p.Checkpoints, want)
		}
	}
	t.Run("Read", func(t *testing.T) {
		r, err := s.Read(handle)
		if err != nil {
			t.Fatal(err)
		}
		check(t, r)
		if _, err := s.Read("dotfiles/missing"); err == nil {
			t.Fatal("read missing mission without error")
		}
	})
	t.Run("List", func(t *testing.T) {
		all, err := s.List()
		if err != nil || len(all) != 1 {
			t.Fatalf("List = %+v, %v", all, err)
		}
		check(t, all[0])
	})
	t.Run("Sync", func(t *testing.T) {
		if _, err := s.Sync(tracker.Project(created), tracker.Event{Kind: "define"}); err != nil {
			t.Fatal(err)
		}
		r, err := s.Read(handle)
		if err != nil {
			t.Fatal(err)
		}
		check(t, r)
	})
}
