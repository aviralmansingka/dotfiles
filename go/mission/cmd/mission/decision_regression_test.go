package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

func TestDecisionChainsIsolateWaitsAndPendingAsks(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	ask := func(actor, text, to string) askReceipt {
		t.Helper()
		args := []string{"ask", f.handle, "S01", "--text", text}
		if to != "" {
			args = append(args, "--to", to)
		}
		var result askReceipt
		must(t, json.Unmarshal(f.ok(actor, args...), &result))
		return result
	}
	first := ask(ledgerTrooper, "Question A", "")
	second := ask(ledgerTrooper, "Question B", "")
	chainA, chainB := first.Message.Labels["mission.decision"], second.Message.Labels["mission.decision"]
	if chainA == "" || chainB == "" || chainA == chainB {
		t.Fatal("independent questions must have separate decision chains")
	}
	before := f.messages()
	for _, target := range []string{"commander", "general"} {
		result, code := f.call(ledgerCaptain, "ask", f.handle, "S01", "--text", "Question A needs help", "--to", target)
		if code == 0 || result.Error.Code != "ambiguous_decision" || !reflect.DeepEqual(before, f.messages()) {
			t.Fatalf("ambiguous escalation must not select question B: %+v", result)
		}
	}
	for _, receipt := range []askReceipt{first, second} {
		if !strings.Contains(receipt.Next, "mission.decision="+receipt.Message.Labels["mission.decision"]) || !strings.Contains(receipt.Next, "run="+claim.Attempt.ID) {
			t.Fatalf("wait command omits decision chain or run: %s", receipt.Next)
		}
	}
	f.ok(ledgerCaptain, "reply", strconv.FormatInt(second.Message.ID, 10), "Answer B", "--label", "kind=answer")
	for i, receipt := range []askReceipt{first, second} {
		cmd := exec.Command("/bin/sh", "-c", receipt.Next+" --timeout 30ms")
		cmd.Dir, cmd.Env = f.root, f.env
		data, err := cmd.Output()
		var result ledgerEnvelope
		must(t, json.Unmarshal(data, &result))
		if i == 0 && (err == nil || result.Error.Code != "timeout") {
			t.Fatalf("answer B woke question A: %s, %v", data, err)
		}
		if i == 1 && err != nil {
			t.Fatalf("answer B did not wake question B: %s, %v", data, err)
		}
	}
	var list askListing
	must(t, json.Unmarshal(f.ok(ledgerCaptain, "ask", "--list", f.handle), &list))
	if len(list.Pending) != 1 || list.Pending[0].ID != first.Message.ID || len(list.Delivered) != 1 {
		t.Fatalf("answer B closed another decision chain: %+v", list)
	}
	escalated := ask(ledgerCaptain, "Question A needs the commander", "commander")
	general := ask("commander", "Question A needs the human", "general")
	if escalated.Message.Labels["mission.decision"] != chainA || general.Message.Labels["mission.decision"] != chainA {
		t.Fatal("the remaining decision must keep its chain through escalation")
	}
}

func TestDecisionReplayNormalizesMentionOrder(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	f.claim("S01")
	var question askReceipt
	must(t, json.Unmarshal(f.ok(ledgerTrooper, "ask", f.handle, "S01", "--text", "Which branch?", "--to", "commander"), &question))
	args := []string{"reply", strconv.FormatInt(question.Message.ID, 10), "Use main @" + ledgerTrooper + " @" + ledgerCaptain, "--label", "kind=answer", "--idempotency-key", "mention-order"}
	var first, replay bus.PostResult
	must(t, json.Unmarshal(f.ok("commander", args...), &first))
	before, messages := f.record(), f.messages()
	must(t, json.Unmarshal(f.ok("commander", args...), &replay))
	if !replay.Duplicate || replay.Message.ID != first.Message.ID || !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("mention order changed answer replay")
	}
}

func TestAskPartialImportKeepsOriginalRunOnRetry(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	original := f.claim("S01")
	dir := filepath.Join(f.vault, "6_missions", f.handle)
	must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
	data, err := json.Marshal(Ask{Handle: f.handle, Step: "S01", Text: "Legacy question without an attempt"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "asks", "a.json"), data, 0600))
	bad := filepath.Join(dir, "asks", "b.json")
	must(t, os.WriteFile(bad, []byte("{"), 0600))
	result, code := f.call(ledgerCaptain, "ask", "--list", f.handle)
	if code == 0 || result.Error.Code != "invalid_ask" {
		t.Fatalf("partial import did not fail at malformed file: %+v", result)
	}
	f.ok(ledgerTrooper, "fail", f.handle, "S01", "--brief", f.brief, "--note", "Retry needed")
	retry := f.claim("S01")
	if retry.Attempt.ID == original.Attempt.ID {
		t.Fatal("retry did not replace original run")
	}
	must(t, os.Remove(bad))
	f.ok(ledgerCaptain, "ask", "--list", f.handle)
	count := 0
	for _, message := range f.messages() {
		if message.Labels["kind"] == "decision" {
			count++
			if message.Labels["run"] != original.Attempt.ID {
				t.Fatalf("legacy import rebound to a later run: %+v", message)
			}
		}
	}
	if count != 1 {
		t.Fatalf("import retry posted %d decisions", count)
	}
	if _, err := os.Stat(filepath.Join(dir, ".asks-imported")); err != nil {
		t.Fatal(err)
	}
}

func TestAskDeliveredImportDoesNotNotifyCommander(t *testing.T) {
	s, h, claim := askFixture(t)
	dir, err := s.dir(h)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0700))
	data, err := json.Marshal(Ask{Handle: h, Step: "S01", Attempt: claim.Attempt.ID, Text: "Already delivered", DeliveredAt: "2026-12-11T03:00:00Z", DeliveredTo: "commander-session"})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, "asks", "old.json"), data, 0600))
	b, err := s.Bus()
	must(t, err)
	r, err := s.load(h)
	must(t, err)
	must(t, b.Follow(context.Background(), "ask-test/commander", bus.FollowTarget{Thread: r.State.Steps["S01"].ThreadID}))
	list, err := s.asks(h)
	must(t, err)
	if len(list.Delivered) != 1 || len(list.Pending) != 0 || len(list.Delivered[0].Mentions) != 0 {
		t.Fatalf("delivered import became a new ask: %+v", list)
	}
	entries, err := b.Inbox(context.Background(), bus.InboxQuery{Actor: "ask-test/commander", UnreadOnly: true})
	must(t, err)
	if len(entries) != 0 {
		t.Fatalf("delivered import notified commander again: %+v", entries)
	}
}
