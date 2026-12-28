package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"mission.local/prototype/internal/app/review"
	"mission.local/prototype/internal/ports/bus"
)

func TestDecisionBusRecordsAndRelaysHumanReply(t *testing.T) {
	s, h, _ := askFixture(t)
	dir, err := s.Store.Dir(h)
	must(t, err)
	vault := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	t.Setenv("MISSION_STATE", t.TempDir())
	args, err := parseArgs([]string{"holotable", "--state-dir", vault})
	must(t, err)
	v, err := askCmd(t, s, h, "S01", "--text", "Which branch?", "--to", "general", "--as", "commander")
	must(t, err)
	question := v.(review.AskReceipt).Message
	underlying, err := s.Bus()
	must(t, err)
	wrapped := decisionBus{Store: underlying, Args: args}
	before, err := s.ledger().Load(h)
	must(t, err)
	other, err := wrapped.Post(context.Background(), bus.PostInput{Author: "another-human", Re: question.ID, Text: "Unrequested opinion"})
	must(t, err)
	after, err := s.ledger().Load(h)
	must(t, err)
	if other.Message.Labels["kind"] == "answer" || !reflect.DeepEqual(before, after) {
		t.Fatal("an untagged human's plain reply recorded a decision")
	}
	in := bus.PostInput{Author: "ask-test", Re: question.ID, Text: "Use main"}
	first, err := wrapped.Post(context.Background(), in)
	must(t, err)
	replay, err := wrapped.Post(context.Background(), in)
	must(t, err)
	if !replay.Duplicate || replay.Message.ID != first.Message.ID {
		t.Fatalf("plain UI answer replay changed: %+v %+v", first, replay)
	}
	r, err := s.ledger().Load(h)
	must(t, err)
	decisions := 0
	for _, event := range r.State.Attempts[0].Events {
		if event.Type == "decision" && event.Actor == "ask-test" && event.Summary == in.Text {
			decisions++
		}
	}
	answers, err := underlying.Read(context.Background(), bus.ReadFilter{Thread: r.State.Steps["S01"].ThreadID, Labels: map[string]string{"kind": "answer"}})
	must(t, err)
	if decisions != 1 || len(answers) != 1 || answers[0].Text != in.Text {
		t.Fatalf("UI answer not recorded/relayed once: decisions=%d answers=%+v", decisions, answers)
	}
	chat, err := wrapped.Post(context.Background(), bus.PostInput{Author: "ask-test", Channel: "ordinary", Text: "No decision"})
	must(t, err)
	if chat.Message.Text != "No decision" || chat.Message.Channel != "ordinary" {
		t.Fatalf("ordinary UI chat changed: %+v", chat)
	}
}

func TestDecisionAnswerQuotedEscalationReply(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	f.claim("S01")
	var question review.AskReceipt
	must(t, json.Unmarshal(f.ok("commander", "ask", f.handle, "S01", "--text", "Which branch?", "--to", "general"), &question))
	var quote bus.PostResult
	must(t, json.Unmarshal(f.ok("judge-ledger-events-1", "reply", strconv.FormatInt(question.Message.ID, 10), "Additional context"), &quote))
	var answer bus.PostResult
	args := []string{"reply", strconv.FormatInt(quote.Message.ID, 10), "Use main", "--label", "kind=answer", "--idempotency-key", "quoted-answer"}
	must(t, json.Unmarshal(f.ok("", args...), &answer))
	f.ok("", args...)
	if answer.Message.ReplyTo != quote.Message.ID || answer.Message.Labels["mission.question"] != strconv.FormatInt(question.Message.ID, 10) {
		t.Fatalf("quoted reply lost its root decision: %+v", answer)
	}
	r := f.record()
	decisions := 0
	for _, event := range r.State.Attempts[0].Events {
		if event.Type == "decision" && event.Actor == "ledger-test" && event.Summary == "Use main" {
			decisions++
		}
	}
	answers := 0
	for _, message := range f.messages() {
		if message.Labels["kind"] == "answer" && message.Re == f.rootID("S01") && message.Text == "Use main" {
			answers++
		}
	}
	if decisions != 1 || answers != 1 {
		t.Fatalf("quoted answer must record and relay once: decisions=%d answers=%d", decisions, answers)
	}
}

func TestDecisionAnswerReplayAndValidation(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	var question review.AskReceipt
	ask := []string{"ask", f.handle, "S01", "--text", "Which branch?", "--idempotency-key", "question"}
	must(t, json.Unmarshal(f.ok(ledgerTrooper, ask...), &question))
	var replay review.AskReceipt
	must(t, json.Unmarshal(f.ok(ledgerTrooper, ask...), &replay))
	if !reflect.DeepEqual(question, replay) {
		t.Fatalf("ask replay changed: %+v %+v", question, replay)
	}
	target := strconv.FormatInt(question.Message.ID, 10)
	before, messages := f.record(), f.messages()
	for _, extra := range [][]string{{"--label", "step=S02"}, {"--label", "run=missing"}} {
		args := append([]string{"reply", target, "Wrong answer", "--label", "kind=answer"}, extra...)
		if _, code := f.call(ledgerCaptain, args...); code == 0 {
			t.Fatalf("accepted invalid answer: %v", args)
		}
	}
	if _, code := f.call(ledgerCaptain, "reply", strconv.FormatInt(f.rootID("S01"), 10), "Not a question", "--label", "kind=answer"); code == 0 {
		t.Fatal("accepted answer to non-decision")
	}
	if !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("invalid answer mutated the ledger or bus")
	}
	args := []string{"reply", target, "Use main", "--label", "kind=answer", "--idempotency-key", "answer"}
	var first, duplicate bus.PostResult
	must(t, json.Unmarshal(f.ok(ledgerCaptain, args...), &first))
	before, messages = f.record(), f.messages()
	must(t, json.Unmarshal(f.ok(ledgerCaptain, args...), &duplicate))
	if !duplicate.Duplicate || first.Message.ID != duplicate.Message.ID || !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("answer replay changed the ledger or bus")
	}
	if first.Message.Re != question.Message.Re || first.Message.Labels["run"] != claim.Attempt.ID || first.Message.Labels["kind"] != "answer" {
		t.Fatalf("answer lost routing: %+v", first)
	}
	args[2] = "Use another branch"
	if _, code := f.call(ledgerCaptain, args...); code == 0 {
		t.Fatal("accepted changed answer with same idempotency key")
	}
	if !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("conflicting answer changed the ledger or bus")
	}
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	args[2] = "Use main"
	f.ok(ledgerCaptain, args...)
	if _, code := f.call(ledgerCaptain, "reply", target, "A late answer", "--label", "kind=answer"); code == 0 {
		t.Fatal("accepted new answer after run completion")
	}
}

func TestDecisionAnswerClosedMissionAndBusKeyCollision(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	f.claim("S01")
	var question review.AskReceipt
	must(t, json.Unmarshal(f.ok(ledgerTrooper, "ask", f.handle, "S01", "--text", "Which branch?"), &question))
	target := strconv.FormatInt(question.Message.ID, 10)
	f.ok(ledgerCaptain, "reply", target, "Ordinary chat", "--idempotency-key", "used")
	before := f.record()
	if _, code := f.call(ledgerCaptain, "reply", target, "Use main", "--label", "kind=answer", "--idempotency-key", "used"); code == 0 {
		t.Fatal("answer reused ordinary chat's key")
	}
	if !reflect.DeepEqual(before, f.record()) {
		t.Fatal("bus key collision committed a decision")
	}
	f.ok("", "cancel", f.handle, "--note", "Canceled")
	if _, code := f.call(ledgerCaptain, "reply", target, "Late decision", "--label", "kind=answer"); code == 0 {
		t.Fatal("closed mission accepted a decision")
	}
}

func TestDecisionAnswerPickMustFitTheOptions(t *testing.T) {
	s, h, _ := askFixture(t)
	t.Setenv("MISSION_STATE", t.TempDir())
	args, err := parseArgs([]string{"holotable"})
	must(t, err)
	v, err := askCmd(t, s, h, "S01", "--text", "Which branch?", "--option", "main", "--option", "dev", "--as", "commander", "--to", "general")
	must(t, err)
	question := v.(review.AskReceipt).Message
	underlying, err := s.Bus()
	must(t, err)
	dir, err := s.Store.Dir(h)
	must(t, err)
	args.Flags["state-dir"] = []string{filepath.Dir(filepath.Dir(filepath.Dir(dir)))}
	wrapped := decisionBus{Store: underlying, Args: args}
	for _, pick := range []string{"3", "1,2"} {
		in := bus.PostInput{Author: "ask-test", Re: question.ID, Text: "Pick " + pick, Labels: map[string]string{"kind": "answer", bus.LabelPick: pick}, Reserved: true}
		if _, err := wrapped.Post(context.Background(), in); err == nil {
			t.Fatalf("accepted pick %s on a single-select of two", pick)
		}
	}
	in := bus.PostInput{Author: "ask-test", Re: question.ID, Text: "2. dev", Labels: map[string]string{"kind": "answer", bus.LabelPick: "2"}, Reserved: true}
	got, err := wrapped.Post(context.Background(), in)
	must(t, err)
	if got.Message.Labels[bus.LabelPick] != "2" || got.Message.Labels["mission.question"] != strconv.FormatInt(question.ID, 10) {
		t.Fatalf("answer = %+v", got.Message)
	}
}
