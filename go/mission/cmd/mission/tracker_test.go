package main

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/trackertest"
)

func TestSyncAfterWrite(t *testing.T) {
	c := stubCrew(t)
	c.inRex(t)
	s, _ := fixture(t)
	f := &trackertest.Fake{}
	s.Mirror = f
	ticket := mission.Ticket{Tracker: "fake", ID: "42", URL: "https://example.org/42", BlockHash: "sha256:block"}
	offline := true
	f.OnSync = func(r tracker.Record, event tracker.Event) (*mission.Ticket, error) {
		stored, err := s.Repo.Read(r.Handle)
		must(t, err)
		if !reflect.DeepEqual(tracker.Project(stored), r) {
			t.Fatalf("%s sent before vault commit: %+v", event.Kind, r)
		}
		if offline {
			return nil, errors.New("offline")
		}
		return &ticket, nil
	}
	h := "dotfiles/mirror"
	def := "---\ntitle: Ticket\ngoal: Test mirror\nlabels: {attempts: 2, sorties: 1}\nsteps:\n- title: Build\n  labels: {harness: pi, model: tiny}\ncheckpoints:\n- {id: C01, after: S01, kind: human, question: 'Proceed?'}\n---\nBrief\n"
	general(t, s, "define", h, "--file", testBrief(t, def))
	if q := load(t, s, h).State.Outbox; len(q) != 1 || q[0].Kind != "define" {
		t.Fatalf("unsent event lost: %+v", q)
	}
	offline = false
	general(t, s, "start", h)
	c.waitCalls(t, "pi", 1)
	if st := load(t, s, h).State; len(st.Outbox) != 0 || st.Ticket == nil || *st.Ticket != ticket {
		t.Fatalf("retry failed: %+v", st)
	}
	general(t, s, "stop", h)
	general(t, s, "resume", h)
	c.waitCalls(t, "pi", 2)
	stepClaim(t, s, h, "S01")
	stepCLI(t, s, stepActor, "complete", h, "S01", "--brief", testBrief(t, successBrief))
	general(t, s, "accept", h, "C01", "--note", "reviewed")
	var got []string
	for _, call := range f.Calls {
		e := call.Event
		switch e.Kind {
		case "update":
			continue
		case "claim":
			if e.Step != "S01" || e.Actor != stepActor || e.Harness != "pi" || e.Model != "tiny" || e.Machine == "" {
				t.Fatalf("incomplete claim: %+v", e)
			}
		case "step-completed":
			if e.Briefing != successBrief || len(e.Results) != 1 || e.Results[0].Duration <= 0 || len(e.Evidence) == 0 {
				t.Fatalf("incomplete result: %+v", e)
			}
		case "checkpoint-decided":
			if e.Checkpoint != "C01" || e.Note != "reviewed" || e.Decision != "accept" || e.EvidenceHash == "" {
				t.Fatalf("incomplete decision: %+v", e)
			}
		}
		got = append(got, e.Kind)
	}
	want := []string{"define", "define", "start", "stop", "resume", "claim", "step-completed", "checkpoint-decided", "succeeded"}
	if !slices.Equal(got, want) {
		t.Fatalf("events %v, want %v", got, want)
	}
	f.Calls = nil
	_, err := s.update(h, func(*mission.Record) error { return mission.ErrNoWrite })
	must(t, err)
	_, err = s.update(h, func(*mission.Record) error { return errors.New("refused") })
	if err == nil || len(f.Calls) != 0 {
		t.Fatalf("projected uncommitted changes: %+v", f.Calls)
	}
	_, err = s.cancel("dotfiles/test-mission", "done")
	must(t, err)
	if len(f.Calls) != 1 || f.Calls[0].Event.Kind != "canceled" {
		t.Fatalf("missing cancellation: %+v", f.Calls)
	}
}

func TestSyncAfterWriteFailureAndRetry(t *testing.T) {
	c, s, h := stepFixture(t, 1, false, "cmd:echo diagnostic; exit 1")
	f := &trackertest.Fake{}
	s.Mirror = f
	a := stepClaim(t, s, h, "S01")
	tip := stepCommit(t, a.Cwd, "test.txt", "change")
	f.Calls = nil
	_, err := generalCLI(t, s, "complete", h, "S01", "--brief", testBrief(t, successBrief), "--as", stepActor)
	wantCode(t, err, "checks_failed")
	if len(f.Calls) != 0 {
		t.Fatal("complete mirrored unverified changes")
	}
	stepCLI(t, s, stepActor, "fail", h, "S01", "--brief", testBrief(t, failureBrief))
	if len(f.Calls) != 1 {
		t.Fatalf("expected one failure: %+v", f.Calls)
	}
	e := f.Calls[0].Event
	if e.Kind != "step-failed" || e.Briefing != failureBrief || !strings.Contains(e.Excerpt, "diagnostic") || e.Commit != tip || len(e.Results) != 2 || e.Results[1].Verdict != "failed" {
		t.Fatalf("incomplete failure: %+v", e)
	}
	stepCLI(t, s, "commander", "retry", h, "S01", "--note", "try again")
	c.waitCalls(t, "pi", 2)
	if !slices.ContainsFunc(f.Calls, func(call trackertest.Call) bool { return call.Event.Kind == "retry" }) {
		t.Fatalf("missing retry: %+v", f.Calls)
	}
}

func TestSyncAfterWriteFinalFailure(t *testing.T) {
	s, h := fixture(t, mission.Labels{"attempts": "1", "sorties": "1"})
	claimTest(t, s, h)
	f := &trackertest.Fake{}
	s.Mirror = f
	b := parseBriefing(failureBrief)
	_, err := s.fail(h, "S01", "", "", &b)
	must(t, err)
	if len(f.Calls) != 2 || f.Calls[0].Event.Kind != "step-failed" || f.Calls[1].Event.Kind != "failed" || f.Calls[1].Event.Briefing != failureBrief {
		t.Fatalf("missing failure briefing: %+v", f.Calls)
	}
}
