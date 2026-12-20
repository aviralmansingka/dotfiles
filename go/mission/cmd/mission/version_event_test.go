package main

import (
	"strings"
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

func stampBuild(t *testing.T, revision, at, rex string) {
	t.Helper()
	swapRevision, swapTime, swapRex := buildRevision, buildTime, rexVersionRead
	t.Cleanup(func() { buildRevision, buildTime, rexVersionRead = swapRevision, swapTime, swapRex })
	buildRevision, buildTime = revision, at
	rexVersionRead = func() string { return rex }
}

func versionEventsOf(t *testing.T, s *app, handle, attempt string) []mission.Event {
	t.Helper()
	r, e := s.ledger().Load(handle)
	must(t, e)
	a, e := mission.FindAttempt(&r.State, attempt)
	must(t, e)
	out := []mission.Event{}
	for _, ev := range a.Events {
		if ev.Type == "version" {
			out = append(out, ev)
		}
	}
	return out
}

func TestClaimRecordsOneVersionEvent(t *testing.T) {
	s, h := fixture(t)
	stampBuild(t, "deadbeefcafe", "2026-11-05T19:00:00+00:00", "0.9.3")
	c := claimTest(t, s, h)

	events := versionEventsOf(t, s, h, c.Attempt.ID)
	if len(events) != 1 {
		t.Fatalf("%d version events, want exactly 1", len(events))
	}
	ev := events[0]
	if ev.Tool != "mission" {
		t.Fatalf("version event tool = %q, want mission", ev.Tool)
	}
	if ev.ID == "" || ev.At == "" {
		t.Fatalf("version event has no identity: %+v", ev)
	}
	for _, want := range []string{
		"mission ",
		"rev deadbeefcafe",
		"time 2026-11-05T19:00:00+00:00",
		"on rex 0.9.3",
	} {
		if !strings.Contains(ev.Summary, want) {
			t.Fatalf("version event summary = %q, want it to contain %q", ev.Summary, want)
		}
	}
	if strings.ContainsAny(ev.Summary, "\n\r") {
		t.Fatalf("version event summary is not one line: %q", ev.Summary)
	}
}

func TestClaimStartsWithoutRex(t *testing.T) {
	s, h := fixture(t)
	t.Setenv("PATH", t.TempDir())
	revision, at := buildRevision, buildTime
	t.Cleanup(func() { buildRevision, buildTime = revision, at })
	buildRevision, buildTime = "deadbeefcafe", "2026-11-05T19:00:00+00:00"

	if got := rexVersion(); got != versionUnknown {
		t.Fatalf("rex version without a rex binary = %q, want %q", got, versionUnknown)
	}
	c, e := s.claims().Claim(h, "", claims.RunSpec{Actor: "scout", SessionID: "session-test"})
	if e != nil {
		t.Fatalf("a launch with no rex must start: %v", e)
	}
	events := versionEventsOf(t, s, h, c.Attempt.ID)
	if len(events) != 1 {
		t.Fatalf("%d version events, want exactly 1", len(events))
	}
	for _, want := range []string{"rev deadbeefcafe", "on rex unknown"} {
		if !strings.Contains(events[0].Summary, want) {
			t.Fatalf("version event summary = %q, want it to contain %q", events[0].Summary, want)
		}
	}
}

func TestVersionSummaryReadsUnknownForAnEmptyRex(t *testing.T) {
	stampBuild(t, "deadbeefcafe", "2026-11-05T19:00:00+00:00", "")
	got := versionSummary("  ")
	if !strings.HasSuffix(got, " on rex unknown") {
		t.Fatalf("summary = %q, want it to end with rex unknown", got)
	}
}

func TestFirstLineKeepsOneVersionLine(t *testing.T) {
	for name, tc := range map[string]struct{ out, want string }{
		"program name dropped": {"rex 0.9.3\n", "0.9.3"},
		"blank first line":     {"\n  \nrex 0.9.4\nmore\n", "0.9.4"},
		"bare version":         {"0.9.5", "0.9.5"},
		"program name only":    {"rex \n", versionUnknown},
		"empty":                {"", versionUnknown},
	} {
		if got := firstLine(tc.out); got != tc.want {
			t.Errorf("%s: firstLine = %q, want %q", name, got, tc.want)
		}
	}
}
