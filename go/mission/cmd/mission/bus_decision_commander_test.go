package main

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"mission.local/prototype/internal/app/missions"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestDecisionCommanderAnswerAndStaleRun(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	var question missions.AskReceipt
	must(t, json.Unmarshal(f.ok(ledgerCaptain, "ask", f.handle, "S01", "--text", "Which branch?", "--to", "commander"), &question))
	target := strconv.FormatInt(question.Message.ID, 10)
	var answer bus.PostResult
	args := []string{"reply", target, "Use main", "--label", "kind=answer", "--idempotency-key", "commander-answer"}
	must(t, json.Unmarshal(f.ok("commander", args...), &answer))
	if answer.Message.Re != question.Message.Re || answer.Message.Author != "ledger-test/commander" || answer.Message.Labels["kind"] != "answer" {
		t.Fatalf("commander answer lost routing: %+v", answer)
	}
	r := f.record()
	a, err := mission.FindAttempt(&r.State, claim.Attempt.ID)
	must(t, err)
	decisions := 0
	for _, event := range a.Events {
		if event.Type == "decision" && event.Actor == "ledger-test/commander" && event.Summary == "Use main" {
			decisions++
		}
	}
	if decisions != 1 {
		t.Fatalf("commander answer needs one decision, got %d", decisions)
	}
	f.ok(ledgerTrooper, "fail", f.handle, "S01", "--brief", f.brief, "--note", "Retry needed")
	retry := f.claim("S01")
	if retry.Attempt.ID == claim.Attempt.ID {
		t.Fatal("retry did not replace original run")
	}
	before, messages := f.record(), f.messages()
	if _, code := f.call("commander", "reply", target, "Late answer to old run", "--label", "kind=answer"); code == 0 {
		t.Fatal("answer to stale original run was accepted")
	}
	if !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("stale answer changed the current run or bus")
	}
	f.ok("commander", args...)
	if !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("original answer replay changed the replacement run or bus")
	}
}
