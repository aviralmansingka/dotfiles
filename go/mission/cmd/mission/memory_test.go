package main

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func memoryCLI(t *testing.T, argv ...string) (map[string]any, string) {
	t.Helper()
	out := captureStdout(t, func() { execute(append([]string{"--json"}, argv...)) })
	var res struct {
		Data  map[string]any `json:"data"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if e := json.Unmarshal([]byte(out), &res); e != nil {
		t.Fatalf("mission %v: %v\n%s", argv, e, out)
	}
	return res.Data, res.Error.Code
}

func noteTexts(t *testing.T, argv ...string) string {
	t.Helper()
	data, code := memoryCLI(t, argv...)
	if code != "" {
		t.Fatalf("mission %v: %s", argv, code)
	}
	var out []string
	for _, n := range data["notes"].([]any) {
		out = append(out, n.(map[string]any)["text"].(string))
	}
	return strings.Join(out, "|")
}

func TestMemoryCommands(t *testing.T) {
	d := newDelegateDesk(t)
	must(t, d.s.Projects.PutMissionProject(t.Context(), mission.Project{Name: "Battlefront", Repo: "dotfiles"}))
	ask := strconv.FormatInt(d.post("ana", bus.CommanderChannel, "From now on, record every PR.", nil).ID, 10)
	cody := func(argv ...string) []string { return append([]string{"--as", "commander", "memory"}, argv...) }

	t.Setenv("MISSION_PROJECT", "Battlefront")
	kept, code := memoryCLI(t, cody("add", "Record every PR.", "--source", ask)...)
	if code != "" || kept["project"] != "Battlefront" || kept["kind"] != "rule" || kept["author"] != "ana/commander" {
		t.Fatalf("kept %v, %s", kept, code)
	}
	if _, code = memoryCLI(t, cody("add", "Squash every merge.", "--source", ask, "--everywhere", "--decision")...); code != "" {
		t.Fatal(code)
	}
	for want, argv := range map[string][]string{
		"forbidden": cody("add", "Deploy at noon.", "--source", ask, "--project", "ops"),
		"usage":     cody("add", "Deploy at noon.", "--source", ask, "--project", "Battlefront", "--everywhere"),
	} {
		if _, code := memoryCLI(t, argv...); code != want {
			t.Errorf("mission %v: %q, want %s", argv, code, want)
		}
	}
	for _, argv := range [][]string{cody("add", "Deploy at noon."), cody("rm", "1"), cody("--project", "ops"),
		{"--as", "captain-docs", "memory", "add", "Deploy at noon.", "--source", ask}, {"--as", "trooper-docs-1", "memory", "rm", "1", "--source", ask}} {
		if _, code := memoryCLI(t, argv...); code != "forbidden" {
			t.Errorf("mission %v: %q", argv, code)
		}
	}

	t.Setenv("MISSION_PROJECT", "")
	if _, code := memoryCLI(t, "memory", "add", "Deploy at noon.", "--project", "OPS"); code != "" {
		t.Fatal(code)
	}
	if _, code := memoryCLI(t, "memory", "--project", "nowhere"); code != "not_found" {
		t.Errorf("an unknown project: %q", code)
	}
	if _, code := memoryCLI(t, "memory"); code != "usage" {
		t.Errorf("a folder of no project: %q", code)
	}
	if got := noteTexts(t, "memory", "--project", "dotfiles"); got != "Record every PR.|Squash every merge." {
		t.Errorf("Battlefront's notes: %q", got)
	}
	if got := noteTexts(t, "memory", "--project", "ops"); got != "Squash every merge.|Deploy at noon." {
		t.Errorf("ops's notes: %q", got)
	}
	d.mission("ops", "nightly", mission.StatusReady, 0)
	t.Setenv("MISSION_HANDLE", "ops/nightly")
	if got := noteTexts(t, "--as", "captain-nightly", "memory"); got != "Squash every merge.|Deploy at noon." {
		t.Errorf("a captain lists %q", got)
	}
	t.Setenv("MISSION_HANDLE", "")

	next, code := memoryCLI(t, "memory", "add", "Record every PR with VHS.", "--project", "Battlefront", "--replaces", fmt.Sprint(kept["id"]))
	if code != "" {
		t.Fatal(code)
	}
	if _, code := memoryCLI(t, "memory", "rm", fmt.Sprint(next["id"])); code != "" {
		t.Fatal(code)
	}
	if got := noteTexts(t, "memory", "--project", "Battlefront"); got != "Squash every merge." {
		t.Errorf("after rm: %q", got)
	}
	if got := noteTexts(t, "memory", "history", "--project", "Battlefront"); got != "Record every PR.|Squash every merge.|Record every PR with VHS." {
		t.Errorf("history: %q", got)
	}
}

func TestTheCrewStartsWithTheRulesAndTheTrackerNeverSeesThem(t *testing.T) {
	s, gh, h := trackedFixture(t)
	for _, in := range []bus.NoteInput{
		{Kind: bus.NoteRule, Text: "Squash every merge."},
		{Project: "dotfiles", Kind: bus.NoteRule, Text: "Record every PR."},
		{Project: "dotfiles", Kind: bus.NoteDecision, Text: "The bus stays on the homelab."},
		{Project: "ops", Kind: bus.NoteRule, Text: "Deploy at noon."},
	} {
		in.Actor = s.memory().User()
		_, e := s.Notes.Remember(t.Context(), in)
		must(t, e)
	}
	c := claimTest(t, s, h)
	r := load(t, s, h)
	for name, text := range map[string]string{"orders": s.captains().Orders(r), "briefing": fileText(t, c.Environment["MISSION_BRIEF"])} {
		if !strings.Contains(text, "Squash every merge.") || !strings.Contains(text, "Record every PR.") {
			t.Errorf("the %s miss a rule:\n%s", name, text)
		}
		if strings.Contains(text, "homelab") || strings.Contains(text, "Deploy at noon.") {
			t.Errorf("the %s hold a decision or another project's rule:\n%s", name, text)
		}
	}
	result(t, s, c, "First evidence\n")
	_, e := s.verifier().Finish(h, c.Attempt.ID, false, "")
	must(t, e)
	syncOnce(t, s)
	raw, e := json.Marshal(gh.Issues())
	must(t, e)
	published := string(raw)
	for _, it := range gh.Issues() {
		for _, key := range []string{"", "S01", "C01"} {
			published += strings.Join(gh.Notes(*r.State.Ticket, key), "\n")
		}
		published += it.Body
	}
	if !strings.Contains(published, "Test the tracker") {
		t.Fatal("the mission never reached the tracker")
	}
	for _, note := range []string{"Squash every merge", "Record every PR", "homelab", "Deploy at noon"} {
		if strings.Contains(published, note) {
			t.Errorf("the tracker holds the note %q", note)
		}
	}
}
