package mission

import "testing"

func TestProjectForPrefersTheNarrowestScope(t *testing.T) {
	ps := []Project{
		{Name: "dotfiles", Repo: "dotfiles"},
		{Name: "Missions", Repo: "dotfiles", Label: "project:missions"},
		{Name: "Mohzi", Repo: "mohzi"},
	}
	cases := []struct {
		repo   string
		labels Labels
		want   string
	}{
		{"dotfiles", Labels{"project": "missions"}, "Missions"},
		{"dotfiles", Labels{"project": "nix"}, "dotfiles"},
		{"dotfiles", nil, "dotfiles"},
		{"mohzi", Labels{"project": "missions"}, "Mohzi"},
		{"homelab", nil, ""},
	}
	for _, c := range cases {
		got, ok := ProjectFor(ps, c.repo, c.labels)
		if got.Name != c.want || ok != (c.want != "") {
			t.Errorf("ProjectFor(%s, %v) = %q, %v; want %q", c.repo, c.labels, got.Name, ok, c.want)
		}
	}
}

func TestProjectValidate(t *testing.T) {
	good := []Project{{Name: "SOC2", Repo: "mohzi"}, {Name: "Missions", Repo: "dotfiles", Label: "project:missions"}, {Name: "a b.c_d-e", Repo: "abc"}}
	for _, p := range good {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	bad := []Project{{Name: "", Repo: "mohzi"}, {Name: "x", Repo: "No"}, {Name: "x", Repo: "mohzi", Label: "missions"},
		{Name: "x", Repo: "mohzi", Label: "project:"}, {Name: "x ", Repo: "mohzi"}, {Name: "a/b", Repo: "mohzi"}, {Name: "x", Repo: "mohzi", Label: "Project:a b"}}
	for _, p := range bad {
		if err := p.Validate(); err == nil {
			t.Errorf("%+v validated", p)
		}
	}
}
