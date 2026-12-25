package verify

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/domain/mission"
)

func TestContextNamesTheNewAttemptAfterReClaim(t *testing.T) {
	s, h := fixture(t)
	first := claimTest(t, s, h)
	_, e := s.Finish(h, first.Attempt.ID, true, "owner tab closed")
	must(t, e)
	between := emittedContext(claims.ContextOf(load(t, s, h), ""))
	if ids := named(between); len(ids) != 0 {
		t.Fatalf("the idle ledger's context named %v", ids)
	}
	if !strings.Contains(between, "No active attempt") {
		t.Fatalf("the idle ledger's context does not say it lists no attempt:\n%s", between)
	}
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
	live := emittedContext(claims.ContextOf(load(t, s, h), ""))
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

func reClaim(t *testing.T, s *testApp, h string) (mission.Claim, mission.Claim) {
	t.Helper()
	first := claimTest(t, s, h)
	_, e := s.Finish(h, first.Attempt.ID, true, "owner tab closed")
	must(t, e)
	second := claimTest(t, s, h)
	if second.Attempt.ID == first.Attempt.ID {
		t.Fatalf("the re-claim reused attempt %s", first.Attempt.ID)
	}
	return first, second
}

var attemptID = regexp.MustCompile(`attempt-[0-9a-f]{24}`)

func emittedContext(v claims.ContextView) string { return v.Context + strings.Join(v.Driver, "\n") }

func emittedClaim(c mission.Claim) string {
	return c.Context + strings.Join(c.Driver, "\n") + c.Environment["MISSION_ATTEMPT"]
}

func named(text string) []string { return attemptID.FindAllString(text, -1) }
