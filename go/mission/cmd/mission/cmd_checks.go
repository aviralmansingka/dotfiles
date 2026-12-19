package main

import (
	"mission.local/prototype/internal/domain/mission"
)

func cmdChecks(a Args, s *App) (any, error) { return mission.CheckCatalog(), nil }

func cmdVerify(a Args, s *App) (any, error) {
	h, id := handleArg(a), runArg(a)
	r, e := s.verify(h, id)
	if e != nil {
		return nil, e
	}
	attempt, _ := mission.FindAttempt(&r.State, id)
	last := attempt.Verifications[len(attempt.Verifications)-1]
	passed := mission.AllPassed(last, attemptDefinition(r, *attempt))
	v := map[string]any{"handle": h, "attempt": id, "passed": passed, "verification": last}
	if !passed {
		return v, mission.Problem("checks_failed", "required checks did not pass: %s", mission.VerificationSummary(last))
	}
	return v, nil
}
