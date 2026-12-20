package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
)

func TestLedgerProjectionOutageTakeoverAndLivePID(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	first := f.claim("S01")
	blocked := filepath.Join(f.vault, "blocked")
	must(t, os.WriteFile(blocked, []byte("blocked"), 0o600))
	f.setenv("MISSION_BUS", filepath.Join(blocked, "bus.db"))
	second := f.claim("S01", "--take")
	if second.Attempt.ID == first.Attempt.ID {
		t.Fatal("bus outage blocked explicit takeover")
	}
	v, e := vaultfs.Open(f.vault)
	must(t, e)
	_, e = v.Update(f.handle, "fixture", func(r *mission.Record) error {
		r.State.Attempts[len(r.State.Attempts)-1].PID = os.Getpid()
		return nil
	})
	must(t, e)
	result, code := f.call(ledgerTrooper, "claim", f.handle, "S01", "--agent", ledgerTrooper, "--take")
	if code == 0 || result.Error.Code != "claim_held" {
		t.Fatalf("bus outage bypassed live PID protection: %+v", result)
	}
	if log := fileText(t, filepath.Join(f.vault, "6_missions", f.handle, "artifacts", "002", "session.log")); !strings.Contains(log, "bus:") {
		t.Fatal("heartbeat outage was not logged")
	}
}

func TestLedgerProjectionCustomRunActor(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"healthy", "outage"} {
		t.Run(mode, func(t *testing.T) {
			f := newLedgerCLI(t, 1, false)
			if mode == "outage" {
				blocked := filepath.Join(f.vault, "blocked")
				must(t, os.WriteFile(blocked, []byte("blocked"), 0o600))
				f.setenv("MISSION_BUS", filepath.Join(blocked, "bus.db"))
			}
			f.setenv("MISSION_STUB_ACTION", "complete")
			f.setenv("MISSION_STUB_BRIEF", f.brief)
			f.ok(ledgerCaptain, "run", f.handle, "S01", "--", "mission-stub")
			env := fileText(t, filepath.Join(f.logs, "mission-stub.env"))
			if !strings.Contains("\n"+env, "\nMISSION_ACTOR="+ledgerTrooper+"\n") || f.record().State.Attempts[0].Agent != ledgerTrooper {
				t.Fatal("custom command did not receive the recorded trooper identity")
			}
			if f.record().State.Status != mission.StatusSucceeded {
				t.Fatal("bus availability changed the custom run outcome")
			}
		})
	}
}
