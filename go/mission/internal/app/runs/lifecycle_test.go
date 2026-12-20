package runs

import (
	"testing"

	"mission.local/prototype/internal/app/claims"
	"mission.local/prototype/internal/app/ledger"
)

func TestRunWrapperSuccessAndMissingArtifact(t *testing.T) {
	s, h := fixture(t)
	r, e := runAgent(s.Runs, h, "worker", "", []string{"/bin/sh", "-c", `printf 'actual process output\n'; printf '%s' ` + ledger.ShellQuote(successBrief) + ` > "$MISSION_ARTIFACT"`})
	must(t, e)
	a := r.State.Attempts[0]
	if !a.ProcessExited || a.PID == 0 || a.Status != "succeeded" || r.State.Pending != "C01" {
		t.Fatalf("wrong state: %+v", a)
	}
	s2, h2 := fixture(t)
	_, e = runAgent(s2.Runs, h2, "worker", "", []string{"/bin/sh", "-c", "exit 0"})
	wantCode(t, e, "missing_artifact")
	r, e = s2.Load(h2)
	must(t, e)
	if r.State.Active != "" || !r.State.Attempts[0].ProcessExited || r.State.Attempts[0].Status != claims.ClaimReleased || r.State.Steps["S01"].Status != "pending" {
		t.Fatalf("an exit without completing must keep exit facts and release the claim: %+v", r.State.Attempts[0])
	}
}
