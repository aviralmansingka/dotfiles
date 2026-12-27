package main

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
)

func longLabelBrief() string {
	return "---\ntitle: Long model\ngoal: Keep a long model name\nkind: research\nlabels: {captain_model: " +
		strings.Repeat("c", 45) + ", attempts: 2}\nsteps:\n- title: Build\n  labels: {harness: pi, model: " +
		strings.Repeat("m", 45) + ", judge_model: " + strings.Repeat("j", 45) +
		"}\ncheckpoints:\n- {id: C01, after: S01, kind: human, question: 'Proceed?'}\n---\nBrief\n"
}

func TestALongModelRoundTripsAndReachesGitHub(t *testing.T) {
	s, gh := liveFixture(t)
	t.Setenv("MISSION_TRACKER_ACTORS", "aviralmansingka=general")
	h := "dotfiles/long-model"
	general(t, s, "define", h, "--file", testBrief(t, longLabelBrief()))
	r := load(t, s, h)
	if r.State.Ticket == nil || r.State.Ticket.Conflict != nil || len(r.State.Outbox) != 0 {
		t.Fatalf("define left ticket %+v and outbox %+v: push %v", r.State.Ticket, r.State.Outbox, s.push(h))
	}
	tk := *r.State.Ticket
	for _, it := range gh.Issues() {
		for _, l := range it.Labels {
			if utf8.RuneCountInString(l) > 50 {
				t.Fatalf("issue #%d took the overlong label %q", it.Number, l)
			}
		}
	}
	repos, e := s.Store.Repos()
	must(t, e)
	specs, e := specsFor(repos[0])
	must(t, e)
	snap, e := specs.Fetch(t.Context(), tk, time.Time{})
	must(t, e)
	if got := snap.Spec.Mission; got.Labels["captain_model"] != strings.Repeat("c", 45) ||
		got.Steps[0].Labels["model"] != strings.Repeat("m", 45) || got.Steps[0].Labels["judge_model"] != strings.Repeat("j", 45) {
		t.Fatalf("fetched mission labels %+v step %+v", got.Labels, got.Steps[0].Labels)
	}
	syncOnce(t, s)
	syncOnce(t, s)
	r = load(t, s, h)
	if r.State.Ticket.Conflict != nil || len(r.State.Outbox) != 0 || r.Mission.Steps[0].Labels["model"] != strings.Repeat("m", 45) {
		t.Fatalf("sync left conflict %+v, outbox %+v, model %q", r.State.Ticket.Conflict, r.State.Outbox, r.Mission.Steps[0].Labels["model"])
	}
	must(t, gh.Edit(tk, "S01", "", "Edited on GitHub.\n\n## Checks\n- `nonempty-artifact`\n"))
	syncOnce(t, s)
	syncOnce(t, s)
	r = load(t, s, h)
	if r.State.Ticket.Conflict != nil || r.Mission.Steps[0].Instructions != "Edited on GitHub." || r.Mission.Steps[0].Labels["model"] != strings.Repeat("m", 45) {
		t.Fatalf("an edit left conflict %+v, step %+v", r.State.Ticket.Conflict, r.Mission.Steps[0])
	}
	syncOnce(t, s)
	syncOnce(t, s)
	if again := load(t, s, h); again.State.Ticket.Conflict != nil || again.Mission.Steps[0].Labels["model"] != strings.Repeat("m", 45) {
		t.Fatalf("another sync left conflict %+v, model %q", again.State.Ticket.Conflict, again.Mission.Steps[0].Labels["model"])
	}
	tk = *load(t, s, h).State.Ticket
	claimTest(t, s, h)
	syncOnce(t, s)
	top, step := issueFor(t, gh, tk, ""), issueFor(t, gh, tk, "S01")
	if !slices.Contains(top.Labels, "state:running") || !slices.Contains(step.Labels, "state:running") {
		t.Fatalf("state labels: mission %v, step %v", top.Labels, step.Labels)
	}
	if notes := gh.Notes(tk, ""); len(notes) == 0 || !strings.Contains(notes[0], "**running**") {
		t.Fatalf("status notes %q", notes)
	}
	if _, e := generalCLI(t, s, "cancel", h, "--note", "stop"); e != nil {
		t.Fatal(e)
	}
	syncOnce(t, s)
	top = issueFor(t, gh, tk, "")
	if top.State != "closed" || top.StateReason != missions.NotPlanned || !slices.Contains(top.Labels, "state:canceled") {
		t.Fatalf("closing left %+v", top)
	}
	if notes := gh.Notes(tk, ""); len(notes) == 0 || !strings.Contains(notes[0], "**canceled**") {
		t.Fatalf("closing notes %q", notes)
	}
	if got := load(t, s, h).State.Status; got != mission.StatusCanceled {
		t.Fatalf("bus status %s", got)
	}
}
