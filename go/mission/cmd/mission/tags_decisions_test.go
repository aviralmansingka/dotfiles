package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/adapters/vaultfs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

type decisionReceipt struct {
	Message bus.Message `json:"message"`
	Next    string      `json:"next"`
}

func s03Entries(t *testing.T, data []byte) []bus.InboxEntry {
	t.Helper()
	var result struct {
		Entries []bus.InboxEntry `json:"entries"`
	}
	must(t, json.Unmarshal(data, &result))
	return result.Entries
}

func s03BusData(t *testing.T, user string, args ...string) json.RawMessage {
	t.Helper()
	t.Setenv("USER", user)
	var code int
	out := captureStdout(t, func() { code = execute(args) })
	var result ledgerEnvelope
	must(t, json.Unmarshal([]byte(out), &result))
	if code != 0 || !result.OK {
		t.Fatalf("mission %v: exit %d: %s", args, code, out)
	}
	return result.Data
}

func TestTagGeneral(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	busOK(t, "aviral", "channels", "create", "tags-test")
	ctx := context.Background()
	store, err := sqlitebus.OpenDefault(ctx)
	must(t, err)
	t.Cleanup(func() { store.Close() })
	post := func(author, text string, root int64) bus.Message {
		t.Helper()
		actors, err := store.Actors(ctx)
		must(t, err)
		mentions, err := bus.ResolveMentions(author, text, actors)
		must(t, err)
		result, err := store.Post(ctx, bus.PostInput{Channel: "tags-test", Re: root, Author: author, Text: text, Mentions: mentions})
		must(t, err)
		return result.Message
	}
	root := post("aviral/trooper-x-1", "Please review @aviral", 0)
	if !slices.Equal(root.Mentions, []string{"aviral"}) {
		t.Fatalf("bare general mention resolved to %v", root.Mentions)
	}
	entries := s03Entries(t, s03BusData(t, "aviral", "tags"))
	if len(entries) != 1 || entries[0].Message.ID != root.ID || entries[0].Reason != "mention" {
		t.Fatalf("tagged root must appear unread with reason mention: %+v", entries)
	}
	reply := post("aviral/trooper-x-1", "The evidence is ready.", root.ID)
	entries = s03Entries(t, s03BusData(t, "aviral", "tags"))
	var ids []int64
	for _, entry := range entries {
		ids = append(ids, entry.Message.ID)
	}
	if !slices.Equal(ids, []int64{root.ID, reply.ID}) {
		t.Fatalf("tag must follow the thread: got %v", ids)
	}
	legacy := s03Entries(t, s03BusData(t, "aviral", "inbox", "--unread", "--reason", "thread"))
	if len(legacy) != 1 || legacy[0].Message.ID != reply.ID {
		t.Fatalf("inbox --reason thread lost its reply: %+v", legacy)
	}
	if entries := s03Entries(t, s03BusData(t, "aviral", "inbox", "--unread")); len(entries) != 0 {
		t.Fatalf("ordinary tags must not enter the general inbox: %+v", entries)
	}
	busOK(t, "aviral", "inbox", "mark", strconv.FormatInt(root.ID, 10))
	busOK(t, "aviral", "inbox", "mark", strconv.FormatInt(reply.ID, 10))
	if entries := s03Entries(t, s03BusData(t, "aviral", "tags")); len(entries) != 0 {
		t.Fatalf("read tags remain unread: %+v", entries)
	}
	post("aviral/aviral", "Profile online", 0)
	profile := post("aviral/trooper-x-1", "Review @aviral again", 0)
	if !slices.Equal(profile.Mentions, []string{"aviral/aviral"}) {
		t.Fatalf("known profile must win over the human fallback: %+v", profile)
	}
}

func TestDecisionClimbs(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	root := f.rootID("S01")
	f.ok("", "channels", "create", "commander")
	f.ok("commander", "channels", "create", "commander")
	const question = "Which storage should the step use?"
	const optionA = "SQLite; cost: one day"
	const optionB = "Files; cost: three days"
	ask := func(actor, to string) decisionReceipt {
		t.Helper()
		args := []string{"ask", f.handle, "S01", "--text", question, "--option", optionA, "--option", optionB, "--recommend", optionA}
		if to != "" {
			args = append(args, "--to", to)
		}
		var receipt decisionReceipt
		must(t, json.Unmarshal(f.ok(actor, args...), &receipt))
		if receipt.Message.ID == 0 || receipt.Message.Labels["kind"] != "decision" || !strings.Contains(receipt.Next, " wait ") {
			t.Fatalf("ask must return its decision post and a ready wait command: %+v", receipt)
		}
		return receipt
	}
	first := ask(ledgerTrooper, "")
	if first.Message.Re != root || !slices.Contains(first.Message.Mentions, "ledger-test/"+ledgerCaptain) {
		t.Fatalf("trooper ask must tag its captain in the step thread: %+v", first)
	}
	second := ask(ledgerCaptain, "commander")
	if second.Message.Re != root || !slices.Contains(second.Message.Mentions, "ledger-test/commander") {
		t.Fatalf("captain escalation must tag commander in the same thread: %+v", second)
	}
	third := ask("commander", "general")
	if third.Message.Re != 0 || third.Message.Channel != "commander" || !slices.Contains(third.Message.Mentions, "ledger-test") {
		t.Fatalf("general escalation must be a commander root tagging the human: %+v", third)
	}
	for _, text := range []string{question, optionA, optionB, "Recommendation", strconv.FormatInt(root, 10)} {
		if !strings.Contains(third.Message.Text, text) {
			t.Errorf("general escalation lacks %q: %s", text, third.Message.Text)
		}
	}
	inbox := s03Entries(t, f.ok("", "inbox", "--unread"))
	if len(inbox) != 1 || inbox[0].Reason != "decision" || inbox[0].Message.ID != third.Message.ID {
		t.Fatalf("general inbox must receive the decision: %+v", inbox)
	}
	f.ok("commander", "reply", strconv.FormatInt(root, 10), "Can the captain confirm the cost?")
	timeout, code := f.call(ledgerTrooper, "wait", "--re", strconv.FormatInt(root, 10), "--after", strconv.FormatInt(first.Message.ID, 10), "--label", "step=S01", "--label", "kind=answer", "--timeout", "30ms")
	if code == 0 || timeout.Error.Code != "timeout" {
		t.Fatalf("a question must not unblock the trooper: %+v", timeout)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wait := exec.CommandContext(ctx, "/bin/sh", "-c", first.Next+" --timeout 5s")
	wait.Dir, wait.Env = f.root, f.env
	var stdout, stderr bytes.Buffer
	wait.Stdout, wait.Stderr = &stdout, &stderr
	must(t, wait.Start())
	const answer = "Use SQLite. The one-day cost is approved."
	generalReply := []string{"reply", strconv.FormatInt(third.Message.ID, 10), answer, "--idempotency-key", "general-choice"}
	f.ok("", generalReply...)
	if err := wait.Wait(); err != nil {
		t.Fatalf("trooper wait did not unblock: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	var woke busEnvelope
	must(t, json.Unmarshal(stdout.Bytes(), &woke))
	if !woke.OK || woke.Data.Message.Re != root || woke.Data.Message.Labels["kind"] != "answer" || !strings.Contains(woke.Data.Message.Text, answer) {
		t.Fatalf("trooper did not receive the answer in its step thread: %+v", woke)
	}
	f.ok("", generalReply...)
	r := f.record()
	a, err := mission.FindAttempt(&r.State, claim.Attempt.ID)
	must(t, err)
	decisions := 0
	for _, event := range a.Events {
		if event.Type == "decision" && event.Actor == "ledger-test" && strings.Contains(event.Summary, answer) {
			decisions++
		}
	}
	if decisions != 1 {
		t.Fatalf("run needs exactly one recorded general answer, got %d: %+v", decisions, a.Events)
	}
	files, err := filepath.Glob(filepath.Join(f.vault, "6_missions", f.handle, "asks", "*.json"))
	must(t, err)
	if len(files) != 0 {
		t.Fatalf("new asks must not write legacy files: %v", files)
	}
}

func TestGeneralInbox(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, true)
	f.ok("", "inbox", "follow", "general-noise")
	var mention, reply struct {
		Message bus.Message `json:"message"`
	}
	must(t, json.Unmarshal(f.ok(ledgerTrooper, "post", "general-noise", "Please review @ledger-test"), &mention))
	must(t, json.Unmarshal(f.ok(ledgerTrooper, "reply", strconv.FormatInt(mention.Message.ID, 10), "More detail"), &reply))
	f.ok(ledgerTrooper, "post", "general-noise", "Channel update")
	failedHandle := "dotfiles/failed-mission"
	definition, err := vaultfs.Markdown(mission.Mission{Title: "Failed mission", Goal: "Notify the general once", Kind: "research", Labels: mission.Labels{"attempts": "1", "sorties": "1"}, Steps: []mission.Step{{ID: "S01", Title: "Fail"}}}, "")
	must(t, err)
	path := filepath.Join(f.root, "failed-definition.md")
	must(t, os.WriteFile(path, definition, 0o600))
	f.ok("general", "define", failedHandle, "--file", path)
	f.ok("general", "start", failedHandle)
	f.ok("trooper-failed-mission-1", "claim", failedHandle, "S01", "--agent", "trooper-failed-mission-1")
	f.ok("trooper-failed-mission-1", "fail", failedHandle, "S01", "--brief", f.brief, "--note", "The mission failed")
	var failed mission.Record
	must(t, json.Unmarshal(f.ok("general", "steps", failedHandle, "--record"), &failed))
	if failed.State.Status != mission.StatusFailed {
		t.Fatalf("expected a failed mission, got %s", failed.State.Status)
	}
	f.claim("S01")
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	if f.record().State.Pending != "C01" {
		t.Fatal("the checkpoint must wait for the general")
	}
	inbox := s03Entries(t, f.ok("", "inbox", "--unread"))
	reasons := map[string]int{}
	for _, entry := range inbox {
		reasons[entry.Reason]++
		reserved := false
		for key := range entry.Message.Labels {
			reserved = reserved || strings.HasPrefix(key, bus.ReservedLabelPrefix)
		}
		if !reserved {
			t.Errorf("general inbox entry lacks its reserved ledger label: %+v", entry)
		}
	}
	if len(inbox) != 2 || reasons["failure"] != 1 || reasons["checkpoint"] != 1 {
		t.Fatalf("general inbox must hold only failure and checkpoint: %+v", inbox)
	}
	for _, reason := range []string{"decision", "failure", "checkpoint"} {
		must(t, bus.ValidReason(reason))
		f.ok("", "inbox", "--reason", reason)
	}
	tags := s03Entries(t, f.ok("", "tags"))
	for _, id := range []int64{mention.Message.ID, reply.Message.ID} {
		if !slices.ContainsFunc(tags, func(entry bus.InboxEntry) bool { return entry.Message.ID == id }) {
			t.Errorf("ordinary unread message %d is missing from tags: %+v", id, tags)
		}
	}
	var channels struct {
		Channels []bus.Channel `json:"channels"`
	}
	must(t, json.Unmarshal(f.ok("", "channels", "general-noise"), &channels))
	if len(channels.Channels) != 1 || channels.Channels[0].Unread != 3 {
		t.Fatalf("mentions, replies and channel posts must count as unread: %+v", channels.Channels)
	}
	f.ok(ledgerCaptain, "inbox", "follow", "general-noise")
	f.ok(ledgerTrooper, "post", "general-noise", "Agent update @"+ledgerCaptain)
	if entries := s03Entries(t, f.ok(ledgerCaptain, "inbox", "--unread", "--reason", "mention")); len(entries) != 1 {
		t.Fatalf("agent inbox must retain ordinary mentions: %+v", entries)
	}
}

func TestAsksImport(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	root := f.rootID("S01")
	dir := filepath.Join(f.vault, "6_missions", f.handle)
	must(t, os.MkdirAll(filepath.Join(dir, "asks"), 0o700))
	legacy := map[string]string{"id": "ask-before-bus", "handle": f.handle, "step": "S01", "attempt": claim.Attempt.ID, "kind": "question", "text": "Which legacy option?", "at": "2026-11-05T19:20:00Z"}
	data, err := json.Marshal(legacy)
	must(t, err)
	path := filepath.Join(dir, "asks", "20261105T192000.000000000Z-ask-before-bus.json")
	must(t, os.WriteFile(path, data, 0o600))
	f.ok(ledgerCaptain, "ask", "--list", f.handle)
	var imported []bus.Message
	for _, message := range f.messages() {
		if message.Labels["kind"] == "decision" && strings.Contains(message.Text, legacy["text"]) {
			imported = append(imported, message)
		}
	}
	if len(imported) != 1 || imported[0].Re != root {
		t.Fatalf("legacy ask must import into the step thread once: %+v", imported)
	}
	before := f.messages()
	f.ok(ledgerCaptain, "ask", "--list", f.handle)
	if after := f.messages(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("second import posted messages: before %d, after %d", len(before), len(after))
	}
	marker, err := os.Stat(filepath.Join(dir, ".asks-imported"))
	if err != nil || !marker.Mode().IsRegular() {
		t.Fatalf("import must leave a mission marker: %v", err)
	}
}
