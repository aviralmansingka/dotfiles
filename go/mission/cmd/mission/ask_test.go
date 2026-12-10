package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/platform"
)

func asksOf(t *testing.T, s *App, h string) []Ask {
	t.Helper()
	d, e := s.dir(h)
	must(t, e)
	ents, e := os.ReadDir(filepath.Join(d, "asks"))
	if os.IsNotExist(e) {
		return nil
	}
	must(t, e)
	out := []Ask{}
	for _, ent := range ents {
		b, e := os.ReadFile(filepath.Join(d, "asks", ent.Name()))
		must(t, e)
		var ask Ask
		must(t, json.Unmarshal(b, &ask))
		out = append(out, ask)
	}
	return out
}

func askCmd(t *testing.T, s *App, argv ...string) (any, error) {
	t.Helper()
	a, e := platform.ParseArgs(append([]string{"ask"}, argv...))
	must(t, e)
	return cmdAsk(a, s)
}

func TestAskWritesOneDurableFile(t *testing.T) {
	s, h := fixture(t)
	v, e := askCmd(t, s, h, "--text", "Which branch name should the migration use?", "--step", "S02", "--attempt", "attempt-1", "--kind", "decision", "--json")
	must(t, e)
	receipt := v.(askFile)
	if receipt.ID == "" || receipt.Path == "" || receipt.Handle != h {
		t.Fatalf("receipt = %+v", receipt)
	}
	asks := asksOf(t, s, h)
	if len(asks) != 1 {
		t.Fatalf("wrote %d asks", len(asks))
	}
	ask := asks[0]
	if ask.ID != receipt.ID || ask.Handle != h || ask.Step != "S02" || ask.Attempt != "attempt-1" || ask.Kind != "decision" ||
		ask.Text != "Which branch name should the migration use?" || ask.At == "" || ask.DeliveredAt != "" || ask.DeliveredTo != "" {
		t.Fatalf("ask = %+v", ask)
	}
	if !strings.Contains(filepath.Base(receipt.Path), ask.ID) {
		t.Fatalf("ask path %q does not carry its id", receipt.Path)
	}
}

func TestSecondAskGetsADistinctID(t *testing.T) {
	s, h := fixture(t)
	first, e := askCmd(t, s, h, "--text", "Which branch?", "--json")
	must(t, e)
	second, e := askCmd(t, s, h, "--text", "Which remote?", "--json")
	must(t, e)
	a, b := first.(askFile), second.(askFile)
	if a.ID == b.ID || a.Path == b.Path {
		t.Fatalf("two asks shared an identity: %+v %+v", a, b)
	}
	asks := asksOf(t, s, h)
	if len(asks) != 2 || asks[0].Kind != "blocked" || asks[1].Kind != "blocked" {
		t.Fatalf("asks = %+v", asks)
	}
	if asks[0].Text != "Which branch?" || asks[1].Text != "Which remote?" {
		t.Fatalf("asks are out of oldest-first order: %+v", asks)
	}
}

func TestAskRefusesAClosedMission(t *testing.T) {
	s, h := fixture(t)
	_, e := s.close(h, "shipped", true)
	must(t, e)
	_, e = askCmd(t, s, h, "--text", "Can I reopen this?", "--json")
	wantCode(t, e, "closed_mission")
	if !strings.Contains(e.Error(), "mission define dotfiles/NAME") {
		t.Fatalf("the refusal does not offer the new-mission hint: %v", e)
	}
	if asks := asksOf(t, s, h); len(asks) != 0 {
		t.Fatalf("a closed mission wrote %d asks", len(asks))
	}
}

func TestAskRefusesEmptyText(t *testing.T) {
	s, h := fixture(t)
	for _, argv := range [][]string{{h, "--json"}, {h, "--text", "   ", "--json"}, {h, "--text", "Question?", "--kind", "urgent", "--json"}} {
		_, e := askCmd(t, s, argv...)
		if e == nil {
			t.Fatalf("%v was accepted", argv)
		}
		wantCode(t, e, "usage")
	}
	if asks := asksOf(t, s, h); len(asks) != 0 {
		t.Fatalf("refused asks still wrote %d files", len(asks))
	}
	_, e := askCmd(t, s, "dotfiles/missing", "--text", "Question?", "--json")
	wantCode(t, e, "not_found")
}

func TestAskListShowsPendingThenDelivered(t *testing.T) {
	s, h := fixture(t)
	written, e := askCmd(t, s, h, "--text", "Which branch?", "--step", "S01", "--json")
	must(t, e)
	v, e := askCmd(t, s, "--list", h, "--json")
	must(t, e)
	list := v.(askListing)
	if list.Handle != h || len(list.Pending) != 1 || len(list.Delivered) != 0 {
		t.Fatalf("listing = %+v", list)
	}
	if list.Pending[0].ID != written.(askFile).ID || list.Pending[0].Step != "S01" {
		t.Fatalf("pending = %+v", list.Pending)
	}
	ask := list.Pending[0].Ask
	ask.DeliveredAt, ask.DeliveredTo = "2026-11-05T19:20:00Z", "commander-session"
	b, e := json.Marshal(ask)
	must(t, e)
	must(t, platform.AtomicWrite(list.Pending[0].Path, append(b, '\n')))
	v, e = askCmd(t, s, "--list", h, "--json")
	must(t, e)
	list = v.(askListing)
	if len(list.Pending) != 0 || len(list.Delivered) != 1 || list.Delivered[0].DeliveredTo != "commander-session" {
		t.Fatalf("listing after delivery = %+v", list)
	}
}

func TestPendingAskCountShowsOnEveryRow(t *testing.T) {
	s, h := fixture(t)
	if _, e := askCmd(t, s, h, "--text", "Which branch?", "--step", "S01", "--json"); e != nil {
		t.Fatal(e)
	}
	views, e := s.listViews()
	must(t, e)
	for _, v := range views {
		if v.Handle == h && v.PendingAsks != 1 {
			t.Fatalf("list pending_asks = %d, want 1", v.PendingAsks)
		}
	}
	shown, e := cli(t, s, "steps", h, "--record")
	must(t, e)
	if got := shown.(contextView).PendingAsks; got != 1 {
		t.Fatalf("show pending_asks = %d, want 1", got)
	}
	l, e := s.asks(h)
	must(t, e)
	ask := l.Pending[0].Ask
	ask.DeliveredAt, ask.DeliveredTo = "2026-11-05T19:20:00Z", "commander-session"
	b, e := json.Marshal(ask)
	must(t, e)
	must(t, platform.AtomicWrite(l.Pending[0].Path, append(b, '\n')))
	views, e = s.listViews()
	must(t, e)
	for _, v := range views {
		if v.Handle == h && v.PendingAsks != 0 {
			t.Fatalf("pending_asks after delivery = %d, want 0", v.PendingAsks)
		}
	}
}

func TestCaptainBriefNamesTheAskChannel(t *testing.T) {
	s, h, _ := piFixture(t)
	r, e := s.load(h)
	must(t, e)
	brief := captainOrders(r)
	for _, want := range []string{"mission ask " + h, "<full briefing>", "what you tried, and the decision you need", "it is the record", "ask_user_question", "never treat an unanswered menu as sent", "Then stop"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("the captain brief does not say %q:\n%s", want, brief)
		}
	}
	held := false
	for _, tool := range strings.Split(captainLoadout, ",") {
		if tool == "ask_user_question" {
			held = true
		}
	}
	if !held {
		t.Fatalf("the captain cannot ask the human a question: %s", captainLoadout)
	}
}

func TestDispatchRoutesAsk(t *testing.T) {
	s, h := fixture(t)
	a, e := platform.ParseArgs([]string{"ask", h, "--text", "Which branch?", "--step", "S01", "--json", "--as", "captain-test"})
	must(t, e)
	v, e := dispatch("ask", a, s)
	must(t, e)
	if r, ok := v.(askFile); !ok || r.ID == "" {
		t.Fatalf("dispatch ask = %#v", v)
	}
	a, e = platform.ParseArgs([]string{"ask", "--list", h, "--json"})
	must(t, e)
	if _, e := dispatch("ask", a, s); e != nil {
		t.Fatalf("dispatch ask --list: %v", e)
	}
	if !strings.Contains(help, "mission ask REPO/SLUG --text") {
		t.Fatal("help does not document mission ask")
	}
}
