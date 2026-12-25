package mission

import (
	"strings"
	"testing"
)

func TestFreeProjectNameFitsTheRules(t *testing.T) {
	t.Parallel()
	taken := []Project{{Name: "soc2"}, {Name: "SOC2 2"}}
	for title, want := range map[string]string{
		"Billing & invoices": "Billing invoices", "🚀 Launch (2027)": "Launch 2027", "SOC2": "SOC2 3", "日本": "Linear project",
		strings.Repeat("a", 39) + " bc": strings.Repeat("a", 39),
	} {
		got := FreeProjectName(title, taken)
		if got != want {
			t.Errorf("%q became %q, want %q", title, got, want)
		}
		if err := (Project{Name: got, Repo: "work"}).Validate(); err != nil {
			t.Errorf("%q: %v", got, err)
		}
	}
}

func TestAMissionBelongsToItsLinearProject(t *testing.T) {
	t.Parallel()
	r := Record{Mission: Mission{Repo: "work", Labels: Labels{"area": "x"}}, State: State{Ticket: &Ticket{Tracker: "linear", Project: "p1"}}}
	ps := []Project{{Name: "Work", Repo: "work"}, {Name: "SOC2", Repo: "work", Label: LinearLabel("p1")}}
	if got := ProjectName(ps, "work", r.Facets()); got != "SOC2" {
		t.Fatalf("filed under %s", got)
	}
	if len(r.Mission.Labels) != 1 {
		t.Fatalf("the mission's own labels changed: %v", r.Mission.Labels)
	}
	r.State.Ticket.Project = ""
	if got := ProjectName(ps, "work", r.Facets()); got != "Work" {
		t.Fatalf("without a Linear project, filed under %s", got)
	}
}
