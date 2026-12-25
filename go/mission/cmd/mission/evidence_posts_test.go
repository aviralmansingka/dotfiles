package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

func TestEvidencePosts(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	paths := []string{filepath.Join(f.logs, "first file.txt"), filepath.Join(f.logs, "second.txt")}
	for i, path := range paths {
		must(t, os.WriteFile(path, []byte(fmt.Sprintf("evidence %d", i)), 0o600))
	}
	stub := `#!/bin/sh
set -eu
mission post "$MISSION_TEST_THREAD" "Two evidence files" --label kind=progress --evidence "$MISSION_TEST_FIRST" --evidence "$MISSION_TEST_SECOND" > "$MISSION_STUB_LOG/evidence.json"
mission complete "$MISSION_HANDLE" "$MISSION_STEP" --brief "$MISSION_TEST_BRIEF" > "$MISSION_STUB_LOG/complete.json"
`
	must(t, os.WriteFile(filepath.Join(f.bin, "mission-stub"), []byte(stub), 0o755))
	claim := f.claim("S01")
	f.setenv("MISSION_RUN", claim.Attempt.ID)
	f.setenv("MISSION_TEST_THREAD", strconv.FormatInt(f.rootID("S01"), 10))
	f.setenv("MISSION_TEST_FIRST", paths[0])
	f.setenv("MISSION_TEST_SECOND", paths[1])
	f.setenv("MISSION_TEST_BRIEF", f.brief)
	f.call(ledgerCaptain, "run", f.handle, "S01", "--here", "--headless", "--harness", "ledger-stub")
	var post struct {
		OK   bool `json:"ok"`
		Data struct {
			Message bus.Message `json:"message"`
		} `json:"data"`
	}
	must(t, json.Unmarshal([]byte(fileText(t, filepath.Join(f.logs, "evidence.json"))), &post))
	if !post.OK {
		t.Fatalf("stub trooper evidence post failed: %s", fileText(t, filepath.Join(f.logs, "evidence.json")))
	}
	r := f.record()
	if len(r.State.Attempts) != 1 || r.State.Attempts[0].Status != "succeeded" {
		t.Fatalf("complete must reuse posted evidence: %+v", r.State.Attempts)
	}
	var record struct {
		State struct {
			Attempts []struct {
				Evidence []mission.Evidence `json:"evidence"`
			} `json:"attempts"`
		} `json:"state"`
	}
	must(t, json.Unmarshal(f.ok(ledgerCaptain, "steps", f.handle, "--record"), &record))
	if len(record.State.Attempts[0].Evidence) != 2 {
		t.Fatalf("run must list both evidence files: %+v", record.State.Attempts[0])
	}
	for i, path := range paths {
		want := mission.Evidence{Path: path, Hash: mission.Digest([]byte(fmt.Sprintf("evidence %d", i)))}
		if got := record.State.Attempts[0].Evidence[i]; got != want {
			t.Errorf("evidence %d = %+v, want %+v", i, got, want)
		}
		if post.Data.Message.Labels[fmt.Sprintf("evidence.%d.path", i+1)] != want.Path || post.Data.Message.Labels[fmt.Sprintf("evidence.%d.sha256", i+1)] != want.Hash {
			t.Errorf("evidence labels missing: %+v", post.Data.Message.Labels)
		}
		must(t, os.Remove(path))
		var kept evidenceFile
		must(t, json.Unmarshal(f.ok(ledgerCaptain, "evidence", want.Hash), &kept))
		if got := fileText(t, kept.Path); got != fmt.Sprintf("evidence %d", i) {
			t.Errorf("the bus kept %q for %s", got, path)
		}
	}
	if post.Data.Message.Re != f.rootID("S01") {
		t.Fatal("evidence post must be in the step thread")
	}
	count := 0
	for _, ev := range r.State.Attempts[0].Events {
		if ev.Type == "evidence" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("want one evidence event per file, got %d", count)
	}
	artifact := fileText(t, filepath.Join(f.vault, "missions", f.handle, r.State.Attempts[0].Artifact))
	for _, path := range paths {
		if !strings.Contains(artifact, path) {
			t.Errorf("completion briefing lost earlier evidence %s: %s", path, artifact)
		}
	}
}

func TestVerdictPosts(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	stub := `#!/bin/sh
set -eu
mission --as judge-ledger-events-1 reply "$MISSION_TEST_THREAD" "The acceptance check failed" --label kind=verdict --label verdict=fail > "$MISSION_STUB_LOG/verdict.json"
`
	must(t, os.WriteFile(filepath.Join(f.bin, "mission-stub"), []byte(stub), 0o755))
	claim := f.claim("S01")
	f.setenv("MISSION_RUN", claim.Attempt.ID)
	root := f.rootID("S01")
	f.setenv("MISSION_TEST_THREAD", strconv.FormatInt(root, 10))
	f.ok(ledgerCaptain, "run", f.handle, "S01", "--here", "--headless", "--harness", "ledger-stub")
	var verdict bus.Message
	for _, m := range f.messages() {
		if m.Labels["kind"] == "verdict" {
			verdict = m
		}
	}
	if verdict.Re != root || verdict.Author != "ledger-test/judge-ledger-events-1" || verdict.Labels["verdict"] != "fail" {
		t.Fatalf("judge verdict missing from step thread: %+v", verdict)
	}
	var record struct {
		State struct {
			Attempts []struct {
				Events []struct {
					Type    string `json:"type"`
					Verdict string `json:"verdict"`
					Summary string `json:"summary"`
				} `json:"events"`
			} `json:"attempts"`
		} `json:"state"`
	}
	must(t, json.Unmarshal(f.ok(ledgerCaptain, "steps", f.handle, "--record"), &record))
	if len(record.State.Attempts) != 1 {
		t.Fatalf("want one judge run, got %+v", record.State.Attempts)
	}
	for _, event := range record.State.Attempts[0].Events {
		if event.Type == "verdict" && event.Verdict == "fail" && event.Summary == verdict.Text {
			return
		}
	}
	t.Fatalf("judge verdict missing from run: %+v", record.State.Attempts[0])
}

func TestEvidencePostReplayAndValidation(t *testing.T) {
	t.Parallel()
	for _, verb := range []string{"post", "reply"} {
		t.Run(verb, func(t *testing.T) {
			f := newLedgerCLI(t, 1, false)
			claim := f.claim("S01")
			f.setenv("MISSION_RUN", claim.Attempt.ID)
			root := strconv.FormatInt(f.rootID("S01"), 10)
			target := root
			if verb == "post" {
				target = "m/" + f.handle
			}
			path := filepath.Join(f.root, "evidence.txt")
			must(t, os.WriteFile(path, []byte("original evidence"), 0o600))
			args := []string{verb, target, "Evidence ready", "--evidence", "evidence.txt", "--idempotency-key", "evidence-key"}
			var first, replay bus.PostResult
			must(t, json.Unmarshal(f.ok(ledgerTrooper, args...), &first))
			before, messages := f.record(), f.messages()
			must(t, json.Unmarshal(f.ok(ledgerTrooper, args...), &replay))
			if first.Message.ID != replay.Message.ID || !replay.Duplicate || !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
				t.Fatal("replay changed the post or ledger")
			}
			resolved, err := filepath.EvalSymlinks(path)
			must(t, err)
			if first.Message.Labels["run"] != claim.Attempt.ID || first.Message.Labels["step"] != "S01" || first.Message.Labels["evidence.1.path"] != resolved {
				t.Fatalf("post must bind canonical evidence and run: %+v", first)
			}
			for _, tc := range []struct {
				name  string
				extra []string
			}{
				{"missing", []string{"--evidence", "missing.txt"}},
				{"directory", []string{"--evidence", f.root}},
				{"empty", []string{"--evidence", ""}},
				{"partial", []string{"--evidence", path, "--evidence", "missing.txt"}},
				{"wrong-step", []string{"--evidence", path, "--label", "step=S02"}},
				{"wrong-run", []string{"--evidence", path, "--label", "run=missing"}},
				{"forged-label", []string{"--evidence", path, "--label", "evidence.1.sha256=forged"}},
				{"invalid-kind", []string{"--label", "kind=progress", "--label", "verdict=pass"}},
				{"invalid-verdict", []string{"--label", "kind=verdict", "--label", "verdict=maybe"}},
				{"missing-verdict", []string{"--label", "kind=verdict"}},
				{"empty-verdict", []string{"--label", "verdict="}},
				{"reserved-label", []string{"--evidence", path, "--label", "mission.event=completed"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					_, code := f.call(ledgerTrooper, append([]string{verb, target, "Invalid post"}, tc.extra...)...)
					if code == 0 || !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
						t.Fatal("invalid input must change neither ledger nor bus")
					}
				})
			}
			conflict := append(append([]string{}, args...), "--label", "extra=changed")
			if _, code := f.call(ledgerTrooper, conflict...); code == 0 || !reflect.DeepEqual(before, f.record()) {
				t.Fatal("idempotency must cover labels")
			}
			must(t, os.WriteFile(path, []byte("changed evidence"), 0o600))
			if _, code := f.call(ledgerTrooper, args...); code == 0 || !reflect.DeepEqual(before, f.record()) {
				t.Fatal("idempotency must cover evidence hashes")
			}
			result, code := f.call(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
			if code == 0 || result.Error.Code != "evidence_changed" || f.record().State.Active != claim.Attempt.ID {
				t.Fatalf("completion must refuse changed evidence and keep the claim: %+v", result)
			}
			must(t, os.WriteFile(path, []byte("original evidence"), 0o600))
			f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
			before, messages = f.record(), f.messages()
			must(t, json.Unmarshal(f.ok(ledgerTrooper, args...), &replay))
			if !replay.Duplicate || !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
				t.Fatal("replay after completion must not change the run")
			}
		})
	}
}

func TestVerdictPostReplayAndRunBinding(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 2, false)
	first := f.claim("S01")
	root := f.rootID("S01")
	f.setenv("MISSION_RUN", first.Attempt.ID)
	args := []string{"reply", strconv.FormatInt(root, 10), "Judge passed", "--label", "kind=verdict", "--label", "verdict=pass", "--idempotency-key", "judge-key"}
	f.ok("judge-ledger-events-1", args...)
	before := f.record()
	var replay bus.PostResult
	must(t, json.Unmarshal(f.ok("judge-ledger-events-1", args...), &replay))
	if !replay.Duplicate || !reflect.DeepEqual(before, f.record()) {
		t.Fatal("verdict replay must not append another event")
	}
	last := before.State.Attempts[0].Events[len(before.State.Attempts[0].Events)-1]
	if last.Type != "verdict" || last.Verdict != "pass" || last.Actor != "ledger-test/judge-ledger-events-1" {
		t.Fatalf("run must preserve verdict and author: %+v", last)
	}
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	second := f.claim("S02")
	f.setenv("MISSION_RUN", second.Attempt.ID)
	before, messages := f.record(), f.messages()
	if _, code := f.call("judge-ledger-events-1", "reply", strconv.FormatInt(root, 10), "Wrong run", "--label", "kind=verdict", "--label", "verdict=fail"); code == 0 || !reflect.DeepEqual(before, f.record()) || !reflect.DeepEqual(messages, f.messages()) {
		t.Fatal("a reply to an old step thread must not attach to a new run")
	}
	f.setenv("MISSION_RUN", first.Attempt.ID)
	if _, code := f.call(ledgerTrooper, "post", "m/"+f.handle, "Stale run", "--label", "kind=verdict", "--label", "verdict=fail"); code == 0 || !reflect.DeepEqual(before, f.record()) {
		t.Fatal("an ended run must not accept a fresh verdict")
	}
	f.setenv("MISSION_RUN", second.Attempt.ID)
	f.ok("judge-ledger-events-2", "post", "m/"+f.handle, "Second verdict", "--label", "kind=verdict", "--label", "verdict=fail")
	r := f.record()
	if !reflect.DeepEqual(r.State.Attempts[0], before.State.Attempts[0]) {
		t.Fatal("posting on S02 changed S01")
	}
	last = r.State.Attempts[1].Events[len(r.State.Attempts[1].Events)-1]
	if last.Type != "verdict" || last.Verdict != "fail" {
		t.Fatalf("verdict missing from S02 run: %+v", last)
	}
}

func TestProgressReplyBriefing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		label, want string
	}{{"", "5m"}, {"90s", "1m30s"}} {
		t.Run(tc.want, func(t *testing.T) {
			f := newLedgerCLI(t, 1, false)
			if tc.label != "" {
				r := f.record()
				r.Mission.Labels["update_every"] = tc.label
				body, err := statefs.Markdown(r.Mission, r.Mission.Body)
				must(t, err)
				path := filepath.Join(f.root, "cadence.md")
				must(t, os.WriteFile(path, body, 0o600))
				f.ok("general", "define", f.handle, "--file", path)
			}
			claim := f.claim("S01")
			for _, text := range []string{claim.Context, fileText(t, claim.Environment["MISSION_BRIEF"])} {
				for _, want := range []string{"progress reply in your step thread every " + tc.want, "mission reply", "--label kind=progress", "m/" + f.handle, "--label step=S01", "--evidence PATH"} {
					if !strings.Contains(text, want) {
						t.Errorf("briefing missing %q: %s", want, text)
					}
				}
			}
		})
	}
}

type failFirstMissionPost struct {
	bus.Store
	failed bool
}

func (s *failFirstMissionPost) Post(ctx context.Context, in bus.PostInput) (bus.PostResult, error) {
	if !s.failed {
		s.failed = true
		return bus.PostResult{}, errors.New("injected post failure")
	}
	return s.Store.Post(ctx, in)
}

func TestEvidencePostRecoversGeneratedKey(t *testing.T) {
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "MISSION_") {
			t.Setenv(key, "")
		}
	}
	t.Setenv("USER", "ledger-test")
	t.Setenv("MISSION_STATE", f.vault)
	t.Setenv("MISSION_BUS", filepath.Join(filepath.Dir(f.bin), "bus.db"))
	t.Setenv("MISSION_RUN", claim.Attempt.ID)
	ctx := context.Background()
	store, err := openSQLite(ctx, os.Getenv("MISSION_BUS"))
	must(t, err)
	t.Cleanup(func() { must(t, store.Close()) })
	failing := &failFirstMissionPost{Store: store}
	path := filepath.Join(f.logs, "evidence.txt")
	must(t, os.WriteFile(path, []byte("retry evidence"), 0o600))
	argv := []string{"reply", strconv.FormatInt(f.rootID("S01"), 10), "Evidence ready", "--evidence", path}
	args, err := parseArgs(argv)
	must(t, err)
	out := busResponse{}
	err = runBus(ctx, failing, args, "ledger-test/"+ledgerTrooper, "mission", out)
	if err == nil {
		t.Fatal("the injected post failure must reach the caller")
	}
	var output bytes.Buffer
	emitTo(&output, out, err, false)
	var response struct {
		OK   bool `json:"ok"`
		Data struct {
			Key string `json:"idempotency_key"`
		} `json:"data"`
	}
	must(t, json.Unmarshal(output.Bytes(), &response))
	if response.OK || response.Data.Key == "" {
		t.Fatalf("failed post must expose the generated retry key: %s", output.String())
	}
	before := f.record()
	if len(before.State.Attempts[0].Evidence) != 1 {
		t.Fatal("ledger evidence must survive the failed bus write")
	}
	args, err = parseArgs(append(argv, "--idempotency-key", response.Data.Key))
	must(t, err)
	out = busResponse{}
	must(t, runBus(ctx, failing, args, "ledger-test/"+ledgerTrooper, "mission", out))
	posted := out["message"].(bus.Message)
	if posted.IdempotencyKey != response.Data.Key || !reflect.DeepEqual(before, f.record()) {
		t.Fatal("retry must post with the recovered key without duplicating ledger events")
	}
	must(t, runBus(ctx, failing, args, "ledger-test/"+ledgerTrooper, "mission", out))
	if out["duplicate"] != true || !reflect.DeepEqual(before, f.record()) {
		t.Fatal("recovered post must remain idempotent")
	}
}

func TestEvidencePostMentionReplay(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	claim := f.claim("S01")
	f.setenv("MISSION_RUN", claim.Attempt.ID)
	ctx := context.Background()
	store, err := openSQLite(ctx, filepath.Join(filepath.Dir(f.bin), "bus.db"))
	must(t, err)
	t.Cleanup(func() { must(t, store.Close()) })
	_, err = store.Post(ctx, bus.PostInput{Channel: "chat/judges", Author: "judge", Text: "Bare judge"})
	must(t, err)
	path := filepath.Join(f.logs, "evidence.txt")
	must(t, os.WriteFile(path, []byte("mention evidence"), 0o600))
	args := []string{"reply", strconv.FormatInt(f.rootID("S01"), 10), "Ready for @judge", "--evidence", path, "--idempotency-key", "mention-key"}
	var first, replay bus.PostResult
	must(t, json.Unmarshal(f.ok(ledgerTrooper, args...), &first))
	before := f.record()
	_, err = store.Post(ctx, bus.PostInput{Channel: "chat/judges", Author: "ledger-test/judge", Text: "Profile judge"})
	must(t, err)
	actors, err := store.Actors(ctx)
	must(t, err)
	mentions, err := bus.ResolveMentions("", first.Message.Author, first.Message.Text, actors)
	must(t, err)
	if !reflect.DeepEqual(first.Message.Mentions, []string{"judge"}) || !reflect.DeepEqual(mentions, []string{"ledger-test/judge"}) {
		t.Fatalf("fixture must change mention resolution: first=%v now=%v", first.Message.Mentions, mentions)
	}
	must(t, json.Unmarshal(f.ok(ledgerTrooper, args...), &replay))
	if !replay.Duplicate || !reflect.DeepEqual(first.Message, replay.Message) || !reflect.DeepEqual(before, f.record()) {
		t.Fatal("derived mention changes must not change an exact replay")
	}
}

func TestOrdinaryChatDoesNotOpenVault(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	blocked := filepath.Join(f.root, "not-a-vault")
	must(t, os.WriteFile(blocked, []byte("blocked"), 0o600))
	f.setenv("MISSION_STATE", filepath.Join(blocked, "vault"))
	var post bus.PostResult
	must(t, json.Unmarshal(f.ok(ledgerTrooper, "post", "chat/testing", "Ordinary chat"), &post))
	f.ok(ledgerTrooper, "reply", strconv.FormatInt(post.Message.ID, 10), "Ordinary reply")
}
