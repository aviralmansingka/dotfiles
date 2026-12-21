package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestLedgerProjectionTakeoverAndLivePID(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	first := f.claim("S01")
	second := f.claim("S01", "--take")
	if second.Attempt.ID == first.Attempt.ID {
		t.Fatal("explicit takeover kept the old run")
	}
	f.update(func(r *mission.Record) error {
		r.State.Attempts[len(r.State.Attempts)-1].PID = os.Getpid()
		return nil
	})
	result, code := f.call(ledgerTrooper, "claim", f.handle, "S01", "--agent", ledgerTrooper, "--take")
	if code == 0 || result.Error.Code != "claim_held" {
		t.Fatalf("takeover bypassed live PID protection: %+v", result)
	}
}

func TestLedgerProjectionCustomRunActor(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"healthy"} {
		t.Run(mode, func(t *testing.T) {
			f := newLedgerCLI(t, 1, false)
			f.setenv("MISSION_STUB_ACTION", "complete")
			f.setenv("MISSION_STUB_BRIEF", f.brief)
			f.ok(ledgerCaptain, "run", f.handle, "S01", "--", "mission-stub")
			env := fileText(t, filepath.Join(f.logs, "mission-stub.env"))
			if !strings.Contains("\n"+env, "\nMISSION_ACTOR="+ledgerTrooper+"\n") || f.record().State.Attempts[0].Agent != ledgerTrooper {
				t.Fatal("custom command did not receive the recorded trooper identity")
			}
			if f.record().State.Status != mission.StatusSucceeded {
				t.Fatal("the custom run did not succeed")
			}
		})
	}
}
