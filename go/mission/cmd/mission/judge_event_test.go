package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
)

func judgeEventsOf(t *testing.T, s *missions.App, handle, attempt string) []mission.Event {
	t.Helper()
	r, e := s.Load(handle)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, attempt)
	must(t, e)
	out := []mission.Event{}
	for _, ev := range a.Events {
		if ev.Type == "judge" {
			out = append(out, ev)
		}
	}
	return out
}

func judgeProgress(t *testing.T, s *missions.App, argv ...string) (any, error) {
	t.Helper()
	a, e := parseArgs(argv)
	must(t, e)
	return cmdProgress(a, s)
}

func TestJudgeSessionRecorded(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	file := filepath.Join(t.TempDir(), "judge-session.jsonl")

	_, e := judgeProgress(t, s, "progress", h,
		"--attempt", c.Attempt.ID,
		"--actor", "judge-S03", "--event-id", "verdict-1", "--status", "ready",
		"--summary", "Verdict: passed; both halves hold", "--session-id", "pi-judge-1",
		"--session-file", file)
	must(t, e)

	events := judgeEventsOf(t, s, h, c.Attempt.ID)
	if len(events) != 1 {
		t.Fatalf("%d judge events, want exactly 1", len(events))
	}
	ev := events[0]
	if ev.SessionID != "pi-judge-1" {
		t.Fatalf("judge event session id = %q, want pi-judge-1", ev.SessionID)
	}
	if ev.SessionFile != file {
		t.Fatalf("judge event session file = %q, want %q", ev.SessionFile, file)
	}
	if ev.ID == "" || ev.At == "" {
		t.Fatalf("judge event has no identity: %+v", ev)
	}
	if ev.Summary != "verdict row verdict-1" {
		t.Fatalf("judge event summary = %q, want it to name the verdict row and keep the verdict out", ev.Summary)
	}

	r, e := s.Load(h)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, c.Attempt.ID)
	must(t, e)
	var row *mission.Progress
	for i := range a.Progress {
		if a.Progress[i].ID == "verdict-1" {
			row = &a.Progress[i]
		}
	}
	if row == nil {
		t.Fatal("no verdict progress row on the attempt")
	}
	if row.Status != "ready" || row.Summary != "Verdict: passed; both halves hold" {
		t.Fatalf("verdict row = %+v, want the status and summary the judge reported", row)
	}

	_, e = judgeProgress(t, s, "progress", h,
		"--attempt", c.Attempt.ID,
		"--actor", "judge-S03", "--event-id", "verdict-1", "--status", "ready",
		"--summary", "Verdict: passed; both halves hold", "--session-id", "pi-judge-1",
		"--session-file", file)
	must(t, e)
	if events = judgeEventsOf(t, s, h, c.Attempt.ID); len(events) != 1 {
		t.Fatalf("%d judge events after a replay, want exactly 1", len(events))
	}

	_, e = judgeProgress(t, s, "progress", h,
		"--attempt", c.Attempt.ID,
		"--actor", "scout-1", "--event-id", "report-1", "--status", "ready",
		"--summary", "Trooper finished", "--session-id", "pi-scout-1")
	must(t, e)
	if events = judgeEventsOf(t, s, h, c.Attempt.ID); len(events) != 1 {
		t.Fatalf("%d judge events after a trooper report, want exactly 1", len(events))
	}

	_, err := judgeProgress(t, s, "progress", h,
		"--attempt", c.Attempt.ID,
		"--actor", "judge-S03", "--event-id", "verdict-2", "--status", "ready",
		"--summary", "Verdict: passed")
	wantCode(t, err, "usage")
	if events = judgeEventsOf(t, s, h, c.Attempt.ID); len(events) != 1 {
		t.Fatalf("%d judge events after a refused call, want exactly 1", len(events))
	}
	r, e = s.Load(h)
	must(t, e)
	a, e = mission.FindAttempt(&r.State, c.Attempt.ID)
	must(t, e)
	for _, p := range a.Progress {
		if p.ID == "verdict-2" {
			t.Fatal("a refused judge call recorded its progress row")
		}
	}

	b, m := json.MarshalIndent(map[string]any{"judge_event": events[0], "verdict_row": *row, "refused": err.Error()}, "", "  ")
	must(t, m)
	t.Logf("judge record:\n%s", b)
}
