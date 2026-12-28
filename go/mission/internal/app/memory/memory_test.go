package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func note(id int64, project, kind, text string) bus.Note {
	return bus.Note{ID: id, Owner: "ana", Project: project, Kind: kind, Text: text, CreatedAt: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)}
}

func TestTheCrewReadsRulesAndNoDecisions(t *testing.T) {
	notes := []bus.Note{note(1, "Battlefront", bus.NoteRule, "Record every PR."), note(2, "", bus.NoteDecision, "The bus stays on the homelab.")}
	text := ForCrew(notes, "Battlefront")
	if !strings.Contains(text, "Record every PR.") || strings.Contains(text, "homelab") || !strings.Contains(text, "Never copy them into an issue") {
		t.Fatalf("crew text:\n%s", text)
	}
	if text := ForCrew(notes[1:], "Battlefront"); text != "" {
		t.Fatalf("no rules, yet the crew reads:\n%s", text)
	}
}

func TestTheNotesFitTheirBudgetWithRulesFirst(t *testing.T) {
	var notes []bus.Note
	for i := range int64(20) {
		kind := bus.NoteDecision
		if i < 5 {
			kind = bus.NoteRule
		}
		notes = append(notes, note(i+1, "Battlefront", kind, fmt.Sprintf("n%02d ", i+1)+strings.Repeat("é", bus.MaxNote-4)))
	}
	text := ForCommander(notes, "Battlefront")
	if n := utf8.RuneCountInString(text); n > Budget {
		t.Fatalf("%d characters", n)
	}
	for i := range 5 {
		if !strings.Contains(text, fmt.Sprintf("n%02d ", i+1)) {
			t.Errorf("rule %d was left out for a decision", i+1)
		}
	}
	if !strings.Contains(text, "n20 ") || strings.Contains(text, "n06 ") {
		t.Error("the newest decisions should stay and the oldest go")
	}
	left := 20 - strings.Count(text, "- note ")
	if left == 0 || !strings.Contains(text, fmt.Sprintf("%d more did not fit; list them all with `mission memory`", left)) {
		t.Fatalf("%d were left out, and the text does not say so", left)
	}
}

type brokenBus struct{ bus.Memory }

func (brokenBus) Notes(context.Context, bus.NoteFilter) ([]bus.Note, error) {
	return nil, errors.New("bus is down")
}

func TestNotesThatCannotBeReadAreNotSilentlyMissing(t *testing.T) {
	k := &Keeper{Notes: brokenBus{}, User: func() string { return "ana" }}
	if got := k.Recall(context.Background(), "ana", "Battlefront"); !strings.Contains(got.Text, "could not be read") || got.Changed.IsZero() {
		t.Fatalf("recalled %+v", got)
	}
	if got := k.Crew(mission.Record{Mission: mission.Mission{Repo: "dotfiles"}}); !strings.Contains(got, "could not be read") {
		t.Fatalf("crew text %q", got)
	}
}
