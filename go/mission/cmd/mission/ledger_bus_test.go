package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/statefs"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/bus"
)

const ledgerSlug = "ledger-events"
const ledgerCaptain = "captain-" + ledgerSlug
const ledgerTrooper = "trooper-" + ledgerSlug + "-1"

const ledgerHarness = `
func init() {
	Harnesses = append(Harnesses, Harness{
		Name: "ledger-stub", Binary: "mission-stub",
		Interactive: []string{"mission-stub", "{brief_file}"},
		Headless: []string{"mission-stub", "{brief_file}"},
	})
}
`

const ledgerStub = `#!/bin/sh
set -eu
log="$MISSION_STUB_LOG/${0##*/}"
printf '%s\n' "$@" > "$log.argv"
env > "$log.env"
mission whoami > "$log.result"
if [ "${MISSION_STUB_ACTION:-}" = complete ]; then
	mission complete "$MISSION_HANDLE" "$MISSION_STEP" --brief "$MISSION_STUB_BRIEF"
fi
`

type ledgerCLI struct {
	t                   *testing.T
	bin, vault, root    string
	logs, handle, brief string
	env                 []string
}

type ledgerEnvelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

var ledgerBuild struct {
	once sync.Once
	dir  string
	path string
	err  error
}

func ledgerBinary(t *testing.T) string {
	t.Helper()
	ledgerBuild.once.Do(func() {
		ledgerBuild.path, ledgerBuild.err = buildLedgerBinary(ledgerBuild.dir)
	})
	if ledgerBuild.err != nil {
		t.Fatal(ledgerBuild.err)
	}
	return ledgerBuild.path
}

func buildLedgerBinary(dir string) (string, error) {
	cwd, e := os.Getwd()
	if e != nil {
		return "", e
	}
	harnessSource := filepath.Join(cwd, "..", "..", "internal", "app", "harness", "harness.go")
	source, e := os.ReadFile(harnessSource)
	if e != nil {
		return "", e
	}
	overlaySource := filepath.Join(dir, "harness.go")
	if e := os.WriteFile(overlaySource, append(source, []byte(ledgerHarness)...), 0o600); e != nil {
		return "", e
	}
	overlay, e := json.Marshal(map[string]any{"Replace": map[string]string{harnessSource: overlaySource}})
	if e != nil {
		return "", e
	}
	overlayPath := filepath.Join(dir, "overlay.json")
	if e := os.WriteFile(overlayPath, overlay, 0o600); e != nil {
		return "", e
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out := filepath.Join(dir, "mission")
	build := exec.CommandContext(ctx, "go", "build", "-overlay", overlayPath, "-o", out, ".")
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "MISSION_") {
			build.Env = append(build.Env, entry)
		}
	}
	if log, e := build.CombinedOutput(); e != nil {
		return "", fmt.Errorf("build mission: %v\n%s", e, log)
	}
	return out, nil
}

func newLedgerCLI(t *testing.T, steps int, gated bool, checks ...string) *ledgerCLI {
	t.Helper()
	dir := t.TempDir()
	f := &ledgerCLI{t: t, bin: filepath.Join(dir, "bin"), vault: filepath.Join(dir, "vault"), root: filepath.Join(dir, "repo"), logs: filepath.Join(dir, "logs"), handle: "dotfiles/" + ledgerSlug, brief: filepath.Join(dir, "result.md")}
	for _, p := range []string{f.bin, f.vault, f.root, f.logs} {
		must(t, os.MkdirAll(p, 0o700))
	}
	for _, key := range []string{"TMPDIR", "LANG", "TZ", "SystemRoot"} {
		if value := os.Getenv(key); value != "" {
			f.env = append(f.env, key+"="+value)
		}
	}
	f.env = append(f.env, "HOME="+dir, "USER=ledger-test", "SHELL=/bin/sh", "PATH="+f.bin+":"+os.Getenv("PATH"), "MISSION_STATE="+f.vault, "MISSION_BUS="+filepath.Join(dir, "bus.db"), "MISSION_STUB_LOG="+f.logs, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	must(t, os.Symlink(ledgerBinary(t), filepath.Join(f.bin, "mission")))
	for _, name := range []string{"mission-stub", "pi"} {
		must(t, os.WriteFile(filepath.Join(f.bin, name), []byte(ledgerStub), 0o755))
	}
	for _, name := range []string{"rex", "tmux", "nvim", "claude", "codex", "agy"} {
		must(t, os.WriteFile(filepath.Join(f.bin, name), []byte("#!/bin/sh\nexit 99\n"), 0o755))
	}
	must(t, os.WriteFile(f.brief, []byte(failureBrief), 0o600))
	f.ok("general", "repo", "add", "dotfiles", "--checkout", f.root, "--tracker", "none")
	m := mission.Mission{Title: "Ledger events", Goal: "Project ledger changes without changing their result", Kind: "research", Labels: mission.Labels{"attempts": "3", "sorties": "1"}}
	for i := range steps {
		m.Steps = append(m.Steps, mission.Step{ID: fmt.Sprintf("S%02d", i+1), Title: fmt.Sprintf("Step %d", i+1), Labels: mission.Labels{"harness": "pi"}, Checks: checks})
	}
	if gated {
		m.Checkpoints = []mission.Checkpoint{{ID: "C01", After: "S01", Kind: "human", Question: "Accept the evidence?"}}
	}
	definition, e := statefs.Markdown(m, "")
	must(t, e)
	file := filepath.Join(dir, "definition.md")
	must(t, os.WriteFile(file, definition, 0o600))
	f.ok("general", "define", f.handle, "--file", file)
	f.ok("general", "start", f.handle)
	waitFor(t, "the stub captain", func() bool {
		b, _ := os.ReadFile(filepath.Join(f.logs, "pi.result"))
		return json.Valid(b)
	})
	return f
}

func (f *ledgerCLI) busPath() string {
	for _, entry := range f.env {
		if v, ok := strings.CutPrefix(entry, "MISSION_BUS="); ok {
			return v
		}
	}
	f.t.Fatal("no MISSION_BUS in the ledger CLI environment")
	return ""
}

func (f *ledgerCLI) update(fn func(*mission.Record) error) {
	f.t.Helper()
	b, e := openSQLite(context.Background(), f.busPath())
	must(f.t, e)
	defer b.Close()
	st, e := storeOn(f.vault, b)
	must(f.t, e)
	_, e = st.Update(f.handle, "fixture", fn)
	must(f.t, e)
}

func (f *ledgerCLI) setenv(key, value string) {
	for i, entry := range f.env {
		if strings.HasPrefix(entry, key+"=") {
			f.env[i] = key + "=" + value
			return
		}
	}
	f.env = append(f.env, key+"="+value)
}

func (f *ledgerCLI) call(actor string, argv ...string) (ledgerEnvelope, int) {
	f.t.Helper()
	return f.exec(append([]string{"--as", actor}, argv...)...)
}

func (f *ledgerCLI) exec(argv ...string) (ledgerEnvelope, int) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := append([]string{"--json"}, argv...)
	cmd := exec.CommandContext(ctx, filepath.Join(f.bin, "mission"), args...)
	cmd.Dir, cmd.Env = f.root, f.env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, e := cmd.Output()
	code := 0
	if e != nil {
		exit, ok := e.(*exec.ExitError)
		if !ok {
			f.t.Fatalf("mission %v: %v\n%s", args, e, stderr.String())
		}
		code = exit.ExitCode()
	}
	var result ledgerEnvelope
	if e := json.Unmarshal(out, &result); e != nil || result.OK != (code == 0) {
		f.t.Fatalf("mission %v: exit %d, decode %v\n%s\n%s", args, code, e, out, stderr.String())
	}
	return result, code
}

func (f *ledgerCLI) ok(actor string, argv ...string) json.RawMessage {
	f.t.Helper()
	r, code := f.call(actor, argv...)
	if code != 0 {
		f.t.Fatalf("mission %v: exit %d: %s: %s", argv, code, r.Error.Code, r.Error.Message)
	}
	return r.Data
}

func (f *ledgerCLI) record() mission.Record {
	f.t.Helper()
	var r mission.Record
	must(f.t, json.Unmarshal(f.ok(ledgerCaptain, "steps", f.handle, "--record"), &r))
	return r
}

func (f *ledgerCLI) messages() []bus.Message {
	f.t.Helper()
	var data struct {
		Messages []bus.Message `json:"messages"`
	}
	must(f.t, json.Unmarshal(f.ok(ledgerCaptain, "read", "m/"+f.handle, "--limit", "1000"), &data))
	return data.Messages
}

func (f *ledgerCLI) rootID(step string) int64 {
	f.t.Helper()
	var roots []bus.Message
	for _, m := range f.messages() {
		if m.Re == 0 && m.Labels["step"] == step {
			roots = append(roots, m)
		}
	}
	if len(roots) != 1 || roots[0].Author != "ledger-test/"+ledgerCaptain {
		f.t.Fatalf("want one captain-authored root for %s, got %+v", step, roots)
	}
	return roots[0].ID
}

func (f *ledgerCLI) claim(step string, extra ...string) mission.Claim {
	f.t.Helper()
	args := append([]string{"claim", f.handle, step, "--agent", ledgerTrooper}, extra...)
	var c mission.Claim
	must(f.t, json.Unmarshal(f.ok(ledgerTrooper, args...), &c))
	return c
}

func TestStepThreadFromCaptain(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	first := f.claim("S01")
	root := f.rootID("S01")
	var state struct {
		State struct {
			Steps map[string]struct {
				ThreadID int64 `json:"thread_id"`
			} `json:"steps"`
		} `json:"state"`
	}
	must(t, json.Unmarshal(f.ok(ledgerCaptain, "steps", f.handle, "--record"), &state))
	if state.State.Steps["S01"].ThreadID != root {
		t.Fatalf("ledger thread_id = %d, want %d", state.State.Steps["S01"].ThreadID, root)
	}
	var reply struct {
		Message bus.Message `json:"message"`
	}
	must(t, json.Unmarshal(f.ok("", "reply", strconv.FormatInt(root, 10), "Please check the evidence."), &reply))
	if reply.Message.Author != "ledger-test" || len(reply.Message.Mentions) != 0 {
		t.Fatalf("the human reply must have no mention: %+v", reply.Message)
	}
	hears := func(actor string) bool {
		var inbox struct {
			Entries []bus.InboxEntry `json:"entries"`
		}
		must(t, json.Unmarshal(f.ok(actor, "inbox", "--unread"), &inbox))
		return slices.ContainsFunc(inbox.Entries, func(e bus.InboxEntry) bool {
			return e.Message.ID == reply.Message.ID && e.Reason == bus.ReasonThread
		})
	}
	if !hears(ledgerTrooper) || hears(ledgerCaptain) {
		t.Fatalf("an untagged reply must reach the trooper and not the captain: trooper %v, captain %v", hears(ledgerTrooper), hears(ledgerCaptain))
	}
	second := f.claim("S01", "--take")
	if second.Attempt.ID == first.Attempt.ID || f.rootID("S01") != root {
		t.Fatal("a second claim must use a new run and the stored step thread")
	}
	forged, code := f.call(ledgerTrooper, "post", "m/"+f.handle, "forged", "--label", "mission.event=completed")
	if code == 0 || forged.Error.Code != "reserved_label" {
		t.Fatalf("an agent forged mission.event: %+v", forged)
	}
	f.ok(ledgerTrooper, "fail", f.handle, "S01", "--brief", f.brief, "--note", "Retry this step")
	f.setenv("MISSION_STUB_ACTION", "complete")
	f.setenv("MISSION_STUB_BRIEF", f.brief)
	f.ok(ledgerCaptain, "retry", f.handle, "S01", "--note", "Check again")
	waitFor(t, "retry completion", func() bool {
		r := f.record()
		if r.State.Status != mission.StatusSucceeded || !r.State.Attempts[len(r.State.Attempts)-1].ProcessExited {
			return false
		}
		for _, m := range f.messages() {
			if m.Re == root && m.Labels["mission.event"] == "process-exit" {
				return true
			}
		}
		return false
	})
	must(t, json.Unmarshal(f.ok(ledgerCaptain, "steps", f.handle, "--record"), &state))
	if f.rootID("S01") != root || state.State.Steps["S01"].ThreadID != root {
		t.Fatal("failure and retry must keep the stored thread")
	}
	seen := map[string]bool{}
	for _, m := range f.messages() {
		if m.Re == root {
			seen[m.Labels["mission.event"]] = true
		}
	}
	if !seen["failed"] || !seen["retried"] || !seen["completed"] {
		t.Fatalf("failure, retry and completion must reply in the step thread: %v", seen)
	}
}

func TestEventsInThreads(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, true, `cmd:test "$LEDGER_CHECK" = pass`)
	claim := f.claim("S01")
	root := f.rootID("S01")
	failed, code := f.call(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	if code == 0 || failed.Error.Code != "checks_failed" || f.record().State.Active != claim.Attempt.ID {
		t.Fatalf("failed checks must keep the claim: %+v", failed)
	}
	for _, m := range f.messages() {
		if event := m.Labels["mission.event"]; event == "completed" || event == "succeeded" {
			t.Fatalf("failed completion posted a success event: %+v", m)
		}
	}
	f.setenv("LEDGER_CHECK", "pass")
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	if f.record().State.Pending != "C01" || f.rootID("S01") != root {
		t.Fatal("checkpoint must use the step thread")
	}
	beforeAccept := f.messages()
	f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
	if !reflect.DeepEqual(f.messages(), beforeAccept) {
		t.Fatal("replayed completion must not post duplicate events")
	}
	f.ok("general", "accept", f.handle, "C01", "--note", "Reviewed the evidence")
	messages := f.messages()
	f.ok("general", "accept", f.handle, "C01", "--note", "Reviewed the evidence")
	if !reflect.DeepEqual(f.messages(), messages) || f.rootID("S01") != root {
		t.Fatal("replayed completion and acceptance must not post duplicate events or roots")
	}
	seen := map[string]int{}
	for _, m := range messages {
		event := m.Labels["mission.event"]
		if m.ID == root {
			continue
		}
		if m.Labels["kind"] == "checkpoint" {
			if m.Re != 0 || m.Labels["mission.checkpoint"] != "C01" || !strings.HasPrefix(m.Text, "**C01 accepted by ledger-test/general: Reviewed the evidence**") {
				t.Fatalf("the checkpoint post must be a resolved channel root: %+v", m)
			}
			seen["notice"]++
			continue
		}
		if _, present := m.Labels["step"]; !present || m.Labels["kind"] != "event" || event == "" || m.Author != "ledger-test/"+ledgerCaptain {
			t.Fatalf("event labels or author missing: %+v", m)
		}
		if event == "started" || event == "succeeded" {
			if m.Re != 0 || m.Labels["step"] != "" {
				t.Fatalf("mission event must be a channel root without a step: %+v", m)
			}
		} else if m.Re != root || m.Labels["step"] != "S01" {
			t.Fatalf("step event must reply in its thread: %+v", m)
		}
		seen[event]++
	}
	for name, count := range map[string]int{"claimed": 1, "checks-completed": 2, "completed": 1, "briefing-recorded": 2, "started": 1, "succeeded": 1, "notice": 1} {
		if seen[name] != count {
			t.Errorf("%s: want %d events, got %d: %v", name, count, seen[name], seen)
		}
	}
}

func TestBusOutageRefusesLedgerWrites(t *testing.T) {
	t.Parallel()
	f := newLedgerCLI(t, 1, false)
	before := f.record()
	bus := f.busPath()
	blocked := filepath.Join(f.vault, "not-a-directory")
	must(t, os.WriteFile(blocked, []byte("blocked"), 0o600))
	f.setenv("MISSION_BUS", filepath.Join(blocked, "bus.db"))
	if result, code := f.call(ledgerTrooper, "claim", f.handle, "S01", "--agent", ledgerTrooper); code == 0 || result.Error.Code == "" {
		t.Fatalf("a claim without the bus reported %d: %+v", code, result)
	}
	f.setenv("MISSION_BUS", bus)
	if after := f.record(); after.State.Revision != before.State.Revision || len(after.State.Attempts) != len(before.State.Attempts) {
		t.Fatalf("a refused claim changed the ledger: %+v", after.State)
	}
	f.claim("S01")
}

func TestLedgerOutcomes(t *testing.T) {
	t.Parallel()
	var results []map[string]any
	for _, run := range []string{"first", "second"} {
		t.Run(run, func(t *testing.T) {
			f := newLedgerCLI(t, 2, true)
			first := f.claim("S01")
			f.ok(ledgerTrooper, "complete", f.handle, "S01", "--brief", f.brief)
			f.ok("general", "accept", f.handle, "C01", "--note", "Reviewed the evidence")
			f.claim("S02")
			f.ok(ledgerTrooper, "fail", f.handle, "S02", "--brief", f.brief, "--note", "Try again")
			r := f.record()
			if r.State.Status != mission.StatusRunning || r.State.Active != "" || r.State.Pending != "" || r.State.Steps["S01"].Status != "passed" || r.State.Steps["S02"].Status != "pending" || len(r.State.Attempts) != 2 || r.State.Attempts[0].Status != "succeeded" || r.State.Attempts[1].Status != "failed" {
				t.Fatalf("unexpected ledger outcomes: %+v", r.State)
			}
			review := r.State.Checkpoints["C01"]
			if review.Status != "accepted" || review.Attempt != first.Attempt.ID || review.Hash != r.State.Attempts[0].ArtifactHash || review.Actor != "ledger-test/general" || review.Note != "Reviewed the evidence" || len(r.State.Decisions) != 1 {
				t.Fatalf("review must bind the accepted evidence: %+v %+v", review, r.State.Decisions)
			}
			decision := r.State.Decisions[0]
			if decision.Attempt != first.Attempt.ID || decision.EvidenceHash != review.Hash || decision.Decision != "accept" {
				t.Fatalf("decision must cover the completed attempt: %+v", decision)
			}
			review.Attempt, decision.Attempt, decision.At = "run-1", "run-1", ""
			steps, runs := map[string]any{}, []any{}
			for id, ss := range r.State.Steps {
				steps[id] = []any{ss.Status, ss.Attempts, ss.Evidence}
			}
			for _, a := range r.State.Attempts {
				types, verifications := []string{}, []any{}
				for _, ev := range a.Events {
					types = append(types, ev.Type)
				}
				for _, v := range a.Verifications {
					if v.SubjectHash == "" {
						t.Fatal("verification must bind its subject")
					}
					for i := range v.Results {
						v.Results[i].At = ""
						for j := range v.Results[i].Evidence {
							evidence := &v.Results[i].Evidence[j]
							data, e := os.ReadFile(filepath.Join(f.vault, "missions", f.handle, evidence.Path))
							must(t, e)
							if mission.Digest(data) != evidence.Hash {
								t.Fatalf("verification evidence hash does not match %s", evidence.Path)
							}
							evidence.Hash = mission.Digest([]byte(strings.ReplaceAll(string(data), v.SubjectHash, "subject")))
							evidence.Path = strings.ReplaceAll(evidence.Path, v.ID, "verification")
						}
					}
					verifications = append(verifications, []any{v.DefinitionHash, v.Results})
				}
				runs = append(runs, []any{a.Step, a.Status, a.Agent, a.Briefing, a.Artifact, a.ArtifactHash, types, verifications})
			}
			results = append(results, map[string]any{"status": r.State.Status, "current": r.State.Current, "active": r.State.Active, "pending": r.State.Pending, "steps": steps, "runs": runs, "review": review, "decision": decision})
		})
	}
	if len(results) != 2 || !reflect.DeepEqual(results[0], results[1]) {
		t.Fatalf("two identical runs recorded different ledger outcomes: %+v", results)
	}
}

func TestRunSetsActor(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"explicit", "labels"} {
		t.Run(name, func(t *testing.T) {
			f := newLedgerCLI(t, 1, false)
			assertActor := func(binary, role string) {
				t.Helper()
				env := fileText(t, filepath.Join(f.logs, binary+".env"))
				if !strings.Contains("\n"+env, "\nMISSION_ACTOR="+role+"\n") {
					t.Fatalf("%s environment does not set MISSION_ACTOR=%s", binary, role)
				}
				var who busEnvelope
				must(t, json.Unmarshal([]byte(fileText(t, filepath.Join(f.logs, binary+".result"))), &who))
				if !who.OK || who.Data.Actor != "ledger-test/"+role {
					t.Fatalf("%s whoami = %+v", binary, who)
				}
			}
			assertActor("pi", ledgerCaptain)
			args, binary := []string{"run", f.handle, "S01", "--headless"}, "pi"
			if name == "explicit" {
				args, binary = append(args, "--harness", "ledger-stub"), "mission-stub"
			}
			f.ok(ledgerCaptain, args...)
			assertActor(binary, ledgerTrooper)
			r := f.record()
			if len(r.State.Attempts) != 1 || r.State.Attempts[0].Agent != ledgerTrooper {
				t.Fatalf("run role must match its harness environment: %+v", r.State.Attempts)
			}
			if argv := fileText(t, filepath.Join(f.logs, binary+".argv")); !strings.Contains(argv, "/artifacts/001/brief.md") {
				t.Fatalf("stub did not receive the run briefing: %s", argv)
			}
		})
	}
}
