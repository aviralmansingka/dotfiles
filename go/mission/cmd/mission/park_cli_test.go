package main

import (
	"context"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/verify"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func setRunning(t *testing.T, s *app, h string) {
	t.Helper()
	_, e := s.Store.Update(h, "test", func(r *mission.Record) error {
		r.State.Status = mission.StatusRunning
		if r.State.Sortie == 0 {
			r.State.Sortie = 1
			r.State.Sorties = []mission.Sortie{{Number: 1, How: mission.SortieStart, Branch: mission.MissionBranch(r.Mission.Slug)}}
		}
		return nil
	})
	must(t, e)
}

func addTargetMission(t *testing.T, s *app, slug string) string {
	t.Helper()
	r, e := s.ledger().Create(mission.Mission{Repo: "dotfiles", Slug: slug, Title: slug, Goal: "target", Kind: "research", Steps: []mission.Step{{Title: "Inspect", Output: "result.md"}}})
	must(t, e)
	setRunning(t, s, r.Handle)
	return r.Handle
}

func TestParkCommandsWriteOneEventAndListTarget(t *testing.T) {
	s, h := fixture(t)
	target := addTargetMission(t, s, "other-mission")
	setRunning(t, s, h)
	v, e := generalCLI(t, s, "park", h, "--on", target, "--note", "wait for the merge", "--as", "captain-test-mission")
	must(t, e)
	if _, ok := v.(interface{}); !ok {
		t.Fatal("park returned nothing")
	}
	r, e := s.ledger().Load(h)
	must(t, e)
	if r.State.Status != mission.StatusParked || r.State.Parked == nil || r.State.Parked.Target != target || r.State.Parked.Note != "wait for the merge" || r.State.Parked.Actor != "captain-test-mission" || r.State.Parked.At == "" {
		t.Fatalf("parked: %+v", r.State)
	}
	b, e := s.Bus()
	must(t, e)
	msgs, e := b.Read(context.Background(), bus.ReadFilter{Channel: "m/" + h, Limit: 100})
	must(t, e)
	var parked []bus.Message
	for _, m := range msgs {
		if m.Labels["mission.event"] == "parked" {
			parked = append(parked, m)
		}
	}
	if len(parked) != 1 || len(parked[0].Mentions) != 0 || !strings.Contains(parked[0].Text, target) || parked[0].Labels["kind"] != "event" {
		t.Fatalf("park event: %+v", parked)
	}
	list := strings.Join(humanLines(general(t, s, "list"), nil), "\n")
	if !strings.Contains(list, "parked · waits for "+target) {
		t.Fatalf("mission list does not show the parked target:\n%s", list)
	}
	_, e = generalCLI(t, s, "unpark", h, "--note", "go on", "--as", "captain-test-mission")
	must(t, e)
	r, e = s.ledger().Load(h)
	must(t, e)
	if r.State.Status != mission.StatusRunning || r.State.Parked != nil {
		t.Fatalf("unparked: %+v", r.State)
	}
	msgs, e = b.Read(context.Background(), bus.ReadFilter{Channel: "m/" + h, Limit: 100})
	must(t, e)
	var unparked []bus.Message
	for _, m := range msgs {
		if m.Labels["mission.event"] == "unparked" {
			unparked = append(unparked, m)
		}
	}
	if len(unparked) != 1 || len(unparked[0].Mentions) != 0 || unparked[0].Labels["kind"] != "event" {
		t.Fatalf("unpark event: %+v", unparked)
	}
}

func TestParkRefusesSelfUnknownAndReverseTargets(t *testing.T) {
	s, h := fixture(t)
	setRunning(t, s, h)
	_, e := generalCLI(t, s, "park", h, "--on", h, "--note", "self", "--as", "general")
	wantCode(t, e, "invalid_target")
	if !strings.Contains(e.Error(), "itself") {
		t.Fatalf("self refusal: %v", e)
	}
	_, e = generalCLI(t, s, "park", h, "--on", "dotfiles/unknown-mission", "--note", "unknown", "--as", "general")
	if e == nil {
		t.Fatal("parked on an unknown mission")
	}
	target := addTargetMission(t, s, "other-mission")
	_, e = generalCLI(t, s, "park", h, "--on", target, "--note", "wait", "--as", "general")
	must(t, e)
	_, e = generalCLI(t, s, "park", target, "--on", h, "--note", "reverse", "--as", "general")
	wantCode(t, e, "invalid_target")
	if !strings.Contains(e.Error(), "parked on") {
		t.Fatalf("reverse refusal: %v", e)
	}
	_, e = generalCLI(t, s, "park", target, "--on", "#12", "--note", "no github repo", "--as", "general")
	wantCode(t, e, "invalid_target")
	_, e = generalCLI(t, s, "unpark", h, "--note", "no", "--as", "commander")
	wantCode(t, e, "forbidden")
}

func TestParkCommandsRefuseClaimCompleteFailAndRetry(t *testing.T) {
	s, h := fixture(t)
	target := addTargetMission(t, s, "other-mission")
	c := claimTest(t, s, h)
	_, e := s.reports().Progress(h, c.Attempt.ID, "worker", mission.Progress{ID: "p1", Status: mission.ProgressBlocked, Summary: "blocked", Blocker: "waits"}, nil)
	must(t, e)
	_, e = generalCLI(t, s, "park", h, "--on", target, "--note", "wait", "--as", "general")
	must(t, e)
	_, e = s.claims().Claim(h, "", claims.RunSpec{Actor: "worker"})
	wantCode(t, e, "mission_parked")
	_, e = s.verifier().Complete(h, "S01", verify.CompleteReq{Run: c.Attempt.ID})
	wantCode(t, e, "mission_parked")
	_, e = s.verifier().Fail(h, "S01", c.Attempt.ID, "late failure", nil)
	wantCode(t, e, "mission_parked")
	_, e = s.runs().Retry(h, "S01", "general", "retry late")
	wantCode(t, e, "mission_parked")
}

func TestTrackerShowsParkedState(t *testing.T) {
	s, gh, h := trackedFixture(t)
	setRunning(t, s, h)
	_, e := generalCLI(t, s, "park", h, "--on", "#1122", "--note", "wait for the merge", "--as", "general")
	must(t, e)
	tk := *load(t, s, h).State.Ticket
	top := issueFor(t, gh, tk, "")
	found := false
	for _, label := range top.Labels {
		if label == "state:parked" {
			found = true
		}
	}
	if !found {
		t.Fatalf("mission issue labels %v", top.Labels)
	}
	if notes := strings.Join(gh.Notes(tk, ""), "\n"); !strings.Contains(notes, "**parked**") {
		t.Fatalf("status note %q", notes)
	}
}
