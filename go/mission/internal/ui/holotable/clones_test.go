package holotable

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
	"mission.local/prototype/internal/ports/usage"
)

var clonesNow = time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local)

func clonesAt(t *testing.T, w, h int, opts ...Option) (*Model, *fakeAgents) {
	t.Helper()
	pinNow(t, clonesNow)
	s := tempStore(t)
	if err := SeedDemoClones(context.Background(), s.(usage.Store), clonesNow); err != nil {
		t.Fatal(err)
	}
	agents := &fakeAgents{result: AgentResult{Flash: "focused"}}
	m := open(t, s, "aviral", w, h, append([]Option{WithClones(s.(usage.Store), DemoRates), WithAgents(agents)}, opts...)...)
	press(m, "gl")
	return m, agents
}

func screen(m *Model) string { return strings.Join(plain(m), "\n") }

func TestClonesGroupsTodaysLanesByMissionWithCostAndBurn(t *testing.T) {
	m, _ := clonesAt(t, 160, 45)
	got := screen(m)
	for _, want := range []string{"≋ Clones", "● 3 running", "spend rate", "dispatch outside a mission", "✓ 10 done", "mohzi/soc2", "dotfiles/demo", "now"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "rex-tabs") || strings.Contains(got, "Open a channel to write") {
		t.Fatalf("today shows only today's lanes and no composer:\n%s", got)
	}
	if m.view.Location() != "clones" {
		t.Fatalf("location %q", m.view.Location())
	}
	assertFrame(t, m, 160, 45)
}

func TestClonesStepsThroughTheSelectedLanesTurns(t *testing.T) {
	m, _ := clonesAt(t, 160, 45)
	press(m, "j", "j")
	if got := screen(m); !strings.Contains(got, "mohzi/soc2 › S02") || !strings.Contains(got, "turn 3/3") {
		t.Fatalf("the cloud lane opens on its latest turn:\n%s", got)
	}
	press(m, "[", "[")
	if got := screen(m); !strings.Contains(got, "turn 1/3") || !strings.Contains(got, "demo turn 1") {
		t.Fatalf("[ steps back to the first turn:\n%s", got)
	}
	press(m, "]")
	if !strings.Contains(screen(m), "turn 2/3") {
		t.Fatal("] steps forward")
	}
}

var axisRange = regexp.MustCompile(`today  (\d\d:\d\d–\d\d:\d\d)`)

func TestClonesPansZoomsAndRefits(t *testing.T) {
	m, _ := clonesAt(t, 160, 45)
	span := func() string { return axisRange.FindStringSubmatch(screen(m))[1] }
	fit := span()
	press(m, "+")
	zoomed := span()
	press(m, "l")
	panned := span()
	if zoomed == fit || panned == zoomed {
		t.Fatalf("zoom and pan move the axis: fit %s, zoomed %s, panned %s", fit, zoomed, panned)
	}
	press(m, "0")
	if span() != fit {
		t.Fatalf("0 refits: %s, want %s", span(), fit)
	}
}

func TestClonesUnfoldsAndFoldsFinishedLanes(t *testing.T) {
	m, _ := clonesAt(t, 160, 45)
	press(m, "enter")
	got := screen(m)
	if strings.Contains(got, "✓ 10 done") || strings.Count(got, "COM") < 3 {
		t.Fatalf("enter unfolds the dispatch lanes:\n%s", got)
	}
	press(m, "c")
	if !strings.Contains(screen(m), "✓ 10 done") {
		t.Fatal("c folds them again")
	}
}

func TestClonesGridOpensADay(t *testing.T) {
	m, _ := clonesAt(t, 160, 45)
	press(m, "w")
	got := screen(m)
	if !strings.Contains(got, "Spend by agent and day") || !strings.Contains(got, "7 days") {
		t.Fatalf("w shows the grid:\n%s", got)
	}
	press(m, "h", "h", "enter")
	got = screen(m)
	if !strings.Contains(got, "Sat 19 Dec") || !strings.Contains(got, "dotfiles/rex-tabs") || !strings.Contains(got, "turn 6/6") {
		t.Fatalf("enter opens Saturday's lanes:\n%s", got)
	}
	press(m, "esc")
	if !strings.Contains(screen(m), "Spend by agent and day") {
		t.Fatal("esc returns to the grid")
	}
}

func TestClonesOOpensTheSelectedLanesAgent(t *testing.T) {
	m, agents := clonesAt(t, 160, 45)
	press(m, "O")
	if len(agents.calls) != 0 || !strings.Contains(m.flash, "select a lane") {
		t.Fatalf("a folded strip opens nothing: %+v %q", agents.calls, m.flash)
	}
	press(m, "j", "j", "O")
	if len(agents.calls) != 1 || agents.calls[0].target.Author != "aviral/cody" || agents.calls[0].acting != "aviral" || m.flash != "focused" {
		t.Fatalf("O opens the lane's actor: %+v %q", agents.calls, m.flash)
	}
}

func TestClonesOOnADispatchLaneOpensItsThreadNotRex(t *testing.T) {
	pinNow(t, clonesNow)
	s := tempStore(t)
	ctx := context.Background()
	if err := s.CreateChannel(ctx, "general", false, "aviral"); err != nil {
		t.Fatal(err)
	}
	root := post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "@cody triage the SOC2 evidence"})
	start := clonesNow.Add(-time.Hour).UTC()
	turn := usage.Turn{Key: usage.Key("claude", "c-1", 0), Actor: "aviral/cody", Harness: "claude", Session: "c-1", Machine: "cloud", Thread: root.ID,
		Started: start, Ended: start.Add(5 * time.Minute), Input: 10}
	if err := s.(usage.Store).RecordUsage(ctx, []usage.Turn{turn}); err != nil {
		t.Fatal(err)
	}
	agents := &fakeAgents{}
	m := open(t, s, "aviral", 160, 45, WithClones(s.(usage.Store), DemoRates), WithAgents(agents))
	press(m, "gl", "O")
	if len(agents.calls) != 0 {
		t.Fatalf("a dispatch lane never asks the ledger for a Rex pane: %+v", agents.calls)
	}
	if m.view.kind != entryChannel || m.view.path != "general" || !m.threadOpen || !strings.Contains(m.flash, "aviral/cody ran headless from this thread") {
		t.Fatalf("O opens the thread the cloud turn answered: view %+v open %v flash %q", m.view, m.threadOpen, m.flash)
	}
	if !strings.Contains(screen(m), "triage the SOC2 evidence") {
		t.Fatalf("the thread shows:\n%s", screen(m))
	}
	press(m, "gl")
	if !strings.Contains(screen(m), "O open its thread") {
		t.Fatalf("the thread shows:\n%s", screen(m))
	}
}

func TestClonesFitsAPhone(t *testing.T) {
	m, _ := clonesAt(t, 50, 34)
	press(m, "j", "j")
	assertFrame(t, m, 50, 34)
	if got := screen(m); !strings.Contains(got, "turn 3/3") || !strings.Contains(got, "mohzi/soc2") {
		t.Fatalf("the phone keeps the lanes and the selected turn:\n%s", got)
	}
}

func TestClonesWithoutAUsageStoreSaysSo(t *testing.T) {
	m := open(t, tempStore(t), "aviral", 160, 45)
	press(m, "gl")
	if !strings.Contains(screen(m), "no usage store") {
		t.Fatalf("explains the empty view:\n%s", screen(m))
	}
}
