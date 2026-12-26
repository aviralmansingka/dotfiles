package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/linear/linearfake"
	"mission.local/prototype/internal/domain/mission"
)

func TestEveryLinearTicketIsListedAndNoneIsTouched(t *testing.T) {
	t.Setenv("MISSION_ACTOR", "")
	lin := linearfake.New(t)
	t.Setenv("MISSION_LINEAR_API_URL", lin.URL)
	t.Setenv("LINEAR_API_KEY", "lin_api_test")
	s, e := openApp(t, t.TempDir())
	must(t, e)
	for _, args := range [][]string{
		{"work", "--tracker", "linear", "--linear-team", linearfake.TeamKey, "--read-only", "yes"},
		{"plain", "--tracker", "none"},
	} {
		_, e = generalCLI(t, s, append([]string{"repo", "add", args[0], "--checkout", t.TempDir()}, args[1:]...)...)
		must(t, e)
	}
	must(t, lin.AddItem(lin.Open("Labelled", ""), "Child", "Its text"))
	lin.File("Started", "", "st-progress")
	lin.File("Waiting", "", "st-backlog")
	lin.File("Shipped", "", "st-done")
	lin.File("Dropped", "", "st-canceled")
	syncOnce(t, s)

	b, e := openBus(t.Context())
	must(t, e)
	defer b.Close()
	srv := httptest.NewServer(&httpbus.Handler{Backend: b, Tokens: map[string]string{"ana": "t"}, Trackers: linearProjects{b}})
	defer srv.Close()
	before := lin.Count()
	list := func(args ...string) []mission.TrackerTicket {
		t.Helper()
		v, e := generalCLI(t, s, append([]string{"tickets"}, args...)...)
		must(t, e)
		raw, e := json.Marshal(v)
		must(t, e)
		var out []mission.TrackerTicket
		must(t, json.Unmarshal(raw, &out))
		return out
	}
	titles := func(ts []mission.TrackerTicket) string {
		var out []string
		for _, tk := range ts {
			out = append(out, tk.Title)
		}
		return strings.Join(out, ",")
	}
	local := list()
	t.Setenv("MISSION_BUS", srv.URL)
	t.Setenv("MISSION_BUS_TOKEN", "t")
	open := list("work")
	if titles(open) != titles(local) {
		t.Fatalf("over HTTP %s, locally %s", titles(open), titles(local))
	}
	if got := titles(open); got != "Started,Child,Labelled,Waiting" {
		t.Fatalf("open tickets %s", got)
	}
	if got := titles(list("--finished")); got != "Shipped,Dropped" {
		t.Fatalf("finished tickets %s", got)
	}
	child := open[1]
	if child.Repo != "work" || child.Parent != open[2].ID || child.Text != "Its text" || child.State != "Todo" || child.Mission || !open[2].Mission {
		t.Fatalf("listed %+v then %+v", child, open[2])
	}
	if _, e := generalCLI(t, s, "tickets", "plain"); e == nil {
		t.Fatal("listed tickets of a repo without a tracker")
	}

	docs, e := s.Store.List()
	must(t, e)
	if len(docs) != 1 || docs[0].Mission.Title != "Labelled" {
		t.Fatalf("listing made missions: %d", len(docs))
	}
	if n := writes(lin); n != 0 || lin.Count() != before {
		t.Fatalf("%d writes to Linear", n)
	}
}
