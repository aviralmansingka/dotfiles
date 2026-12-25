package claims

import (
	"regexp"
	"strings"
	"testing"
)

var attemptID = regexp.MustCompile(`attempt-[0-9a-f]{24}`)

func emittedContext(v ContextView) string { return v.Context + strings.Join(v.Driver, "\n") }

func named(text string) []string { return attemptID.FindAllString(text, -1) }

func TestContextNeverNamesAnAttemptTheLedgerDoesNotList(t *testing.T) {
	s, h := fixture(t)
	c := claimTest(t, s, h)
	lost := load(t, s, h)
	lost.State.Attempts = nil
	for _, text := range []string{
		emittedContext(ContextOf(lost, "")),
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
	older := load(t, s, h)
	older.State.Active = "attempt-000000000000000000000000"
	if ids := named(emittedContext(ContextOf(older, ""))); len(ids) != 0 {
		t.Fatalf("context named an unlisted attempt: %v", ids)
	}
	_, e := s.EmitClaim(lost, c.Attempt)
	wantCode(t, e, "stale_attempt")
	if got := load(t, s, h).State.Active; got != c.Attempt.ID {
		t.Fatalf("a read changed the ledger's owner to %q", got)
	}
}

func TestDriverLinesReadTheLedgerAttempt(t *testing.T) {
	s, h := fixture(t)
	idle := strings.Join(driverLines(load(t, s, h)), "\n")
	if ids := named(idle); len(ids) != 0 {
		t.Fatalf("the idle driver lines named %v", ids)
	}
	if !strings.Contains(idle, "Mission "+h+" is ready.") {
		t.Fatalf("the idle driver lines lost the mission status:\n%s", idle)
	}
	c := claimTest(t, s, h)
	live := strings.Join(driverLines(load(t, s, h)), "\n")
	if !strings.Contains(live, "Attempt "+c.Attempt.ID+" on step S01 is running.") {
		t.Fatalf("the driver lines did not name the listed attempt:\n%s", live)
	}
	if ids := named(live); len(ids) != 1 || ids[0] != c.Attempt.ID {
		t.Fatalf("the driver lines named %v, the ledger lists %s", ids, c.Attempt.ID)
	}
}
