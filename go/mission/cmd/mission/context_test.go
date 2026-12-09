package main

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

var attemptID = regexp.MustCompile(`attempt-[0-9a-f]{24}`)

func rendered(t *testing.T, v any) string {
	t.Helper()
	b, e := json.MarshalIndent(v, "", "  ")
	must(t, e)
	return string(b)
}

func emittedContext(v contextView) string { return v.Context + strings.Join(v.Driver, "\n") }

func emittedClaim(c mission.Claim) string {
	return c.Context + strings.Join(c.Driver, "\n") + c.Environment["MISSION_ATTEMPT"]
}

func named(text string) []string { return attemptID.FindAllString(text, -1) }

func reClaim(t *testing.T, s *App, h string) (mission.Claim, mission.Claim) {
	t.Helper()
	first := claimTest(t, s, h)
	_, e := s.finish(h, first.Attempt.ID, true, "owner tab closed")
	must(t, e)
	_, e = s.retry(h)
	must(t, e)
	second := claimTest(t, s, h)
	if second.Attempt.ID == first.Attempt.ID {
		t.Fatalf("the re-claim reused attempt %s", first.Attempt.ID)
	}
	return first, second
}

func TestContextNamesTheNewAttemptAfterReClaim(t *testing.T) {
	s, h := fixture(t)
	first := claimTest(t, s, h)
	_, e := s.finish(h, first.Attempt.ID, true, "owner tab closed")
	must(t, e)
	between := emittedContext(contextOf(ledger(t, s, h)))
	if ids := named(between); len(ids) != 0 {
		t.Fatalf("the idle ledger's context named %v", ids)
	}
	if !strings.Contains(between, "No active attempt") {
		t.Fatalf("the idle ledger's context does not say it lists no attempt:\n%s", between)
	}
	_, e = s.retry(h)
	must(t, e)
	second := claimTest(t, s, h)
	if second.Attempt.ID == first.Attempt.ID {
		t.Fatalf("the re-claim reused attempt %s", first.Attempt.ID)
	}
	after := emittedClaim(second)
	if !strings.Contains(after, second.Attempt.ID) {
		t.Fatalf("the emitted claim does not name the new attempt %s:\n%s", second.Attempt.ID, after)
	}
	if strings.Contains(after, first.Attempt.ID) {
		t.Fatalf("the emitted claim still names the previous attempt %s:\n%s", first.Attempt.ID, after)
	}
	live := emittedContext(contextOf(ledger(t, s, h)))
	if !strings.Contains(live, second.Attempt.ID) || strings.Contains(live, first.Attempt.ID) {
		t.Fatalf("`show` rendered the wrong attempt for %s:\n%s", h, live)
	}
	file, e := os.ReadFile(second.Environment["MISSION_BRIEF"])
	must(t, e)
	if !strings.Contains(string(file), second.Attempt.ID) {
		t.Fatalf("the emitted brief does not name the new attempt %s:\n%s", second.Attempt.ID, file)
	}
	if strings.Contains(string(file), first.Attempt.ID) {
		t.Fatalf("the emitted brief still names the previous attempt %s:\n%s", first.Attempt.ID, file)
	}
	if string(file) != second.Context {
		t.Fatalf("the brief file and the emitted context disagree:\n%s\n---\n%s", file, second.Context)
	}
	if got := second.Environment["MISSION_ATTEMPT"]; got != second.Attempt.ID {
		t.Fatalf("MISSION_ATTEMPT names %s, the ledger lists %s", got, second.Attempt.ID)
	}
}

func TestContextNeverNamesAnAttemptTheLedgerDoesNotList(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	lost := ledger(t, s, h)
	lost.State.Attempts = nil
	for _, text := range []string{
		emittedContext(contextOf(lost)),
		strings.Join(driverLines(lost), "\n"),
		stepContext(lost),
	} {
		if ids := named(text); len(ids) != 0 {
			t.Fatalf("context named an attempt the ledger does not list: %v\n%s", ids, text)
		}
		if !strings.Contains(text, "No active attempt") {
			t.Fatalf("context did not say the ledger lists no attempt:\n%s", text)
		}
	}
	older := ledger(t, s, h)
	older.State.Active = "attempt-000000000000000000000000"
	if ids := named(emittedContext(contextOf(older))); len(ids) != 0 {
		t.Fatalf("context named an unlisted attempt: %v", ids)
	}
	_, e := s.emitClaim(lost, c.Attempt)
	wantCode(t, e, "stale_attempt")
	if got := ledger(t, s, h).State.Active; got != c.Attempt.ID {
		t.Fatalf("a read changed the ledger's owner to %q", got)
	}
}

func TestBriefNamesTheLedgerAttempt(t *testing.T) {
	s, h := fixture(t)
	first, second := reClaim(t, s, h)
	read := func(c mission.Claim) string {
		t.Helper()
		b, e := os.ReadFile(c.Environment["MISSION_BRIEF"])
		must(t, e)
		return string(b)
	}
	one, two := read(first), read(second)
	if !strings.Contains(one, first.Attempt.ID) || !strings.Contains(two, second.Attempt.ID) {
		t.Fatalf("a brief did not name its own attempt:\n%s\n---\n%s", one, two)
	}
	if strings.Contains(two, first.Attempt.ID) {
		t.Fatalf("the re-claim's brief still names the previous attempt:\n%s", two)
	}
	for _, text := range []string{one, two} {
		if !strings.Contains(text, "# Assigned step: S01") {
			t.Fatalf("the brief lost its step:\n%s", text)
		}
		if !strings.Contains(text, "## Acceptance criteria") {
			t.Fatalf("the brief lost its acceptance criteria:\n%s", text)
		}
	}
}

func TestDriverLinesReadTheLedgerAttempt(t *testing.T) {
	s, h := fixture(t)
	idle := strings.Join(driverLines(ledger(t, s, h)), "\n")
	if ids := named(idle); len(ids) != 0 {
		t.Fatalf("the idle driver lines named %v", ids)
	}
	if !strings.Contains(idle, "Mission "+h+" is ready.") {
		t.Fatalf("the idle driver lines lost the mission status:\n%s", idle)
	}
	c := claimTest(t, s, h)
	live := strings.Join(driverLines(ledger(t, s, h)), "\n")
	if !strings.Contains(live, "Attempt "+c.Attempt.ID+" on step S01 is running.") {
		t.Fatalf("the driver lines did not name the listed attempt:\n%s", live)
	}
	if ids := named(live); len(ids) != 1 || ids[0] != c.Attempt.ID {
		t.Fatalf("the driver lines named %v, the ledger lists %s", ids, c.Attempt.ID)
	}
}
