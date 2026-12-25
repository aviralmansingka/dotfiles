package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/domain/mission"
)

func TestLinearProjectsAreListedAndImported(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	_, e = generalCLI(t, s, "repo", "add", "work", "--checkout", t.TempDir(), "--tracker", "linear", "--linear-team", linearfake.TeamKey, "--read-only", "yes")
	must(t, e)
	lin.AddProject("Zebra", "In Progress", "started")
	lin.AddProject("Done", "Completed", "completed")
	soc2 := lin.AddProject("SOC2", "Planned", "planned")
	lin.AddProject("Alpha", "In Progress", "started")
	tk := lin.Open("Access review", "")
	lin.MoveToProject(tk, soc2)
	other := lin.Open("Loose end", "")
	syncOnce(t, s)

	b, e := openBus(t.Context())
	must(t, e)
	defer b.Close()
	srv := httptest.NewServer(&httpbus.Handler{Backend: b, Tokens: map[string]string{"ana": "t"}, Trackers: linearProjects{b}})
	defer srv.Close()
	t.Setenv("MISSION_BUS_TOKEN", "t")
	client, e := httpbus.Dial(srv.URL, blobstore.Dir(t.TempDir()))
	must(t, e)
	src := holotableProjects{projects: client, repos: client, trackers: client, records: s.Store.List}

	list, e := src.TrackerProjects(t.Context())
	must(t, e)
	var names []string
	for _, p := range list {
		names = append(names, p.Name)
		if p.Repo != "work" || p.Team != linearfake.TeamKey || p.Label != mission.LinearLabel(p.ID) {
			t.Fatalf("listed %+v", p)
		}
	}
	if got := strings.Join(names, ","); got != "Alpha,Zebra,SOC2" {
		t.Fatalf("listed %s", got)
	}

	imported := mission.Project{Name: "SOC2", Repo: "work", Label: mission.LinearLabel(soc2)}
	must(t, src.Create(t.Context(), imported))
	wantCode(t, src.Create(t.Context(), mission.Project{Name: "soc2", Repo: "work"}), "exists")
	filed := func() map[string]string {
		book, e := src.Book(t.Context())
		must(t, e)
		out := map[string]string{}
		for path, labels := range book.Labels {
			out[path] = mission.ProjectName(book.Projects, "work", labels)
		}
		return out
	}
	if got := filed(); got["m/work/access-review-lab-41"] != "SOC2" || got["m/work/loose-end-lab-42"] != "work" {
		t.Fatalf("filed %v", got)
	}
	lin.MoveToProject(tk, "")
	lin.MoveToProject(other, soc2)
	syncOnce(t, s)
	if got := filed(); got["m/work/access-review-lab-41"] != "work" || got["m/work/loose-end-lab-42"] != "SOC2" {
		t.Fatalf("after the tickets moved, filed %v", got)
	}
	if n := writes(lin); n != 0 {
		t.Fatalf("%d writes to Linear", n)
	}
}

func TestALinearProjectGoesToTheRepoThatOwnsIt(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	own := lin.AddProject("Own", "Planned", "planned")
	lin.AddProject("Shared", "Planned", "planned")
	for slug, project := range map[string]string{"team-repo": "", "own-repo": own} {
		_, e := s.Store.Registry.PutMissionRepo(t.Context(), mission.Repo{Slug: slug, TrackerSettings: mission.TrackerSettings{Tracker: "linear", LinearTeam: linearfake.TeamKey, LinearProject: project}})
		must(t, e)
	}
	list, e := linearProjects{s.Store.Registry}.TrackerProjects(t.Context())
	must(t, e)
	got := map[string]string{}
	for _, p := range list {
		got[p.Name] = p.Repo + " " + p.Label
	}
	if len(list) != 2 || got["Own"] != "own-repo " || !strings.HasPrefix(got["Shared"], "team-repo linear:") {
		t.Fatalf("listed %v", got)
	}
}
