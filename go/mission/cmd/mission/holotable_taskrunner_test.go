package main

import (
	"testing"

	"mission.local/prototype/internal/domain/mission"
)

func TestHolotableTaskKeysChangeTheLedger(t *testing.T) {
	f := newLedgerCLI(t, 2, false)
	f.inProcess(t)
	run := holotableTaskRunner{vault: f.vault}.Run
	const trooper = "ledger-test/" + ledgerTrooper

	wantCode(t, run("ledger-test", "claim", f.handle, "S01", "--agent", ""), "forbidden")
	must(t, run(trooper, "claim", f.handle, "S01", "--agent", ledgerTrooper))
	held := f.record().State.Active
	if held == "" {
		t.Fatal("claim left no active run")
	}
	wantCode(t, run(trooper, "claim", f.handle, "S01", "--agent", ledgerTrooper), "claim_held")
	must(t, run(trooper, "heartbeat", f.handle, "--attempt", held))
	report := []string{"progress", f.handle, "--attempt", held, "--actor", ledgerTrooper, "--event-id"}
	must(t, run(trooper, append(report, "e1", "--status", "needs-input", "--summary", "Blocked for a person", "--blocker", "Which port?")...))
	if s := f.record().State.Status; s != mission.StatusWaiting {
		t.Fatalf("blocked mission is %s", s)
	}
	must(t, run(trooper, append(report, "e2", "--status", "working", "--summary", "8080")...))
	if s := f.record().State.Status; s != mission.StatusRunning {
		t.Fatalf("unblocked mission is %s", s)
	}
	must(t, run(trooper, "release", f.handle, "S01", "--attempt", held, "--note", "--wrong host"))
	r := f.record()
	if last := r.State.Attempts[0]; r.State.Active != "" || last.Status != mission.AttemptReleased || last.Events[len(last.Events)-1].Summary != "--wrong host" {
		t.Fatalf("release left %+v", last)
	}
	wantCode(t, run(trooper, "cancel", f.handle, "--note", "no"), "forbidden")
	must(t, run("ledger-test", "cancel", f.handle, "--note", "Superseded"))
	if r := f.record(); r.State.Status != mission.StatusCanceled || r.State.CloseNote != "Superseded" {
		t.Fatalf("cancel left %s %q", r.State.Status, r.State.CloseNote)
	}
}
