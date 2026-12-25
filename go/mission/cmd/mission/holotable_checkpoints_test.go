package main

import (
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func (f *ledgerCLI) inProcess(t *testing.T) holotableCheckpoints {
	for _, entry := range f.env {
		k, v, _ := strings.Cut(entry, "=")
		t.Setenv(k, v)
	}
	return holotableCheckpoints{vault: f.vault}
}

func TestHolotableApprovesThroughTheAcceptUseCase(t *testing.T) {
	f := newLedgerCLI(t, 2, true)
	f.claim("S01")
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	if entries := s03Entries(t, f.ok("", "inbox", "--unread")); len(entries) != 1 || entries[0].Message.Labels["mission.checkpoint"] != "C01" || entries[0].Message.Re != 0 {
		t.Fatalf("the general's inbox holds one top-level checkpoint post: %+v", entries)
	}
	c := f.inProcess(t)
	_, e := c.Accept(f.handle, "C01", "ok", "ledger-test/"+ledgerCaptain)
	wantCode(t, e, "forbidden")
	result, e := c.Accept(f.handle, "C01", "Reviewed the evidence", "ledger-test")
	must(t, e)
	if result != "C01 approved: S02 is next" {
		t.Fatalf("result = %q", result)
	}
	if f.record().State.Checkpoints["C01"].Status != mission.CheckpointAccepted {
		t.Fatal("C01 was not accepted")
	}
	if entries := s03Entries(t, f.ok("", "inbox")); len(entries) != 0 {
		t.Fatalf("accepting must clear the general's inbox: %+v", entries)
	}
}

func TestHolotableSendsBackThroughTheRetryUseCase(t *testing.T) {
	t.Setenv(cliMode, "1")
	f := newLedgerCLI(t, 2, true)
	f.claim("S01")
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	c := f.inProcess(t)
	result, e := c.SendBack(f.handle, "C01", "Print a trailing newline", "ledger-test")
	must(t, e)
	if !strings.HasPrefix(result, "C01 sent back: S01 starts over as run ") {
		t.Fatalf("result = %q", result)
	}
	r := f.record()
	last := r.State.Attempts[len(r.State.Attempts)-1]
	if r.State.Checkpoints["C01"].Status != mission.CheckpointNotReached || last.Step != "S01" || last.RetryNote != "Print a trailing newline" {
		t.Fatalf("send back must retry S01 with the note: %+v %+v", r.State.Checkpoints, last)
	}
	if entries := s03Entries(t, f.ok("", "inbox")); len(entries) != 0 {
		t.Fatalf("sending back must clear the general's inbox: %+v", entries)
	}
	waitFor(t, "the retried run to exit", func() bool {
		return slices.ContainsFunc(f.messages(), func(m bus.Message) bool { return m.Labels["mission.event"] == "process-exit" })
	})
}
