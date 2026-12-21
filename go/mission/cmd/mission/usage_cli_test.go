package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/httpbus"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/missionstest"
	"mission.local/prototype/internal/ports/usage"
)

const fakeUsagePi = `#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = "--session" ] && s="$2"; shift; done
mkdir -p "$(dirname "$s")"
cat > "$s" <<JSONL
{"type":"session","id":"sess-1","timestamp":"2026-12-21T09:00:00Z"}
{"type":"message","timestamp":"2026-12-21T09:00:01Z","message":{"role":"user","content":"plan?"}}
{"type":"message","timestamp":"2026-12-21T09:00:31Z","message":{"role":"assistant","model":"model-a","usage":{"input":1000000,"output":100000,"cacheRead":0,"cacheWrite":0,"cost":{"total":9}}}}
{"type":"message","timestamp":"2026-12-21T09:01:00Z","message":{"role":"user","content":"and then?"}}
{"type":"message","timestamp":"2026-12-21T09:03:00Z","message":{"role":"assistant","model":"model-a","usage":{"input":10,"output":20,"cacheRead":300,"cacheWrite":40,"cost":{"total":0.01}}}}
JSONL
echo pong
`

const fakeUsageRunner = `#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = "--session-id" ] && s="$2"; shift; done
box=$(mktemp -d)
slug=$(printf '%s' "$PWD" | tr '/.' '--')
mkdir -p "$box/.claude/projects/$slug"
cat > "$box/.claude/projects/$slug/$s.jsonl" <<JSONL
{"type":"user","sessionId":"$s","timestamp":"2026-12-21T09:00:00Z","message":{"role":"user","content":"triage"}}
{"type":"assistant","sessionId":"$s","timestamp":"2026-12-21T09:00:05Z","message":{"id":"m1","model":"model-c","content":[{"type":"thinking"}],"usage":{"input_tokens":5,"output_tokens":10,"cache_read_input_tokens":700,"cache_creation_input_tokens":80}}}
{"type":"assistant","sessionId":"$s","timestamp":"2026-12-21T09:00:06Z","message":{"id":"m1","model":"model-c","content":[{"type":"text"}],"usage":{"input_tokens":5,"output_tokens":30,"cache_read_input_tokens":700,"cache_creation_input_tokens":80}}}
JSONL
tar czf "$MISSION_DISPATCH_STATE_OUT" -C "$box" .claude
echo pong from the cloud
`

type usageEnv struct {
	t     *testing.T
	store *sqlitebus.Store
	path  string
}

func newUsageEnv(t *testing.T, fakes map[string]string) *usageEnv {
	t.Helper()
	bin := t.TempDir()
	for name, script := range fakes {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755))
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("MISSION_STATE", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MISSION_DISPATCH_CONFIG", "MISSION_DISPATCH_HARNESS", "MISSION_DISPATCH_MODEL", "MISSION_DISPATCH_CWD", "MISSION_DISPATCH_RUNNER", "MISSION_BUS_TOKEN"} {
		t.Setenv(k, "")
	}
	rates := filepath.Join(t.TempDir(), "rates.yaml")
	must(t, os.WriteFile(rates, []byte("models:\n  model-a: {input: 2, output: 10}\n  model-c: {input: 1, output: 1, cache_read: 1, cache_write: 1}\n"), 0o600))
	t.Setenv("MISSION_RATES", rates)
	e := &usageEnv{t: t, path: filepath.Join(t.TempDir(), "bus.db")}
	t.Setenv("MISSION_BUS", e.path)
	var err error
	e.store, err = openSQLite(context.Background(), e.path)
	must(t, err)
	t.Cleanup(func() { e.store.Close() })
	return e
}

func (e *usageEnv) report(argv ...string) (int, usageReport, string) {
	e.t.Helper()
	var code int
	out := captureStdout(e.t, func() { code = execute(append([]string{"--json", "usage"}, argv...)) })
	var env struct {
		Data usageReport `json:"data"`
	}
	json.Unmarshal([]byte(out), &env)
	return code, env.Data, out
}

func (e *usageEnv) tagAndDispatch(actor string) int64 {
	e.t.Helper()
	ctx := context.Background()
	must(e.t, e.store.RegisterActor(ctx, "aviral/"+actor, ""))
	_, err := e.store.DispatchFloor(ctx)
	must(e.t, err)
	m := busOK(e.t, "aviral", "post", "general", "@"+actor+" go", "--as", "").Data.Message
	if code, jobs, out := dispatchOnce(e.t); code != 0 || len(jobs) != 1 || jobs[0].State != "done" {
		e.t.Fatalf("dispatch --once exit %d\n%s", code, out)
	}
	return m.ID
}

func TestJourneyDispatchRecordsEachTurnOfALocalSession(t *testing.T) {
	e := newUsageEnv(t, map[string]string{"pi": fakeUsagePi})
	thread := e.tagAndDispatch("researcher")
	code, r, out := e.report("--since", "all")
	if code != 0 || len(r.Turns) != 2 {
		t.Fatalf("two turns, exit %d:\n%s", code, out)
	}
	first, second := r.Turns[0], r.Turns[1]
	for _, got := range r.Turns {
		if got.Actor != "aviral/researcher" || got.Thread != thread || got.Harness != "pi" || got.Machine == "" || got.Machine == "cloud" {
			t.Fatalf("each turn carries who, which thread and this machine: %+v", got)
		}
	}
	if first.Key != "pi/sess-1/0" || first.Prompt != "plan?" || first.Input != 1_000_000 || first.Output != 100_000 || first.Duration() != 30*time.Second {
		t.Fatalf("turn one: %+v", first)
	}
	if second.Key != "pi/sess-1/1" || second.Input != 10 || second.Output != 20 || second.CacheRead != 300 || second.CacheWrite != 40 {
		t.Fatalf("turn two: %+v", second)
	}
}

func TestJourneyACloudTurnIsReadFromTheStateTarball(t *testing.T) {
	e := newUsageEnv(t, map[string]string{"sandbox-run": fakeUsageRunner})
	t.Setenv("MISSION_DISPATCH_RUNNER", "sandbox-run")
	t.Setenv("MISSION_DISPATCH_HARNESS", "claude")
	e.tagAndDispatch("cody")
	code, r, out := e.report("--since", "all")
	if code != 0 || len(r.Turns) != 1 {
		t.Fatalf("one cloud turn, exit %d:\n%s", code, out)
	}
	got := r.Turns[0]
	if got.Machine != "cloud" || got.Harness != "claude" || got.Actor != "aviral/cody" || got.Prompt != "triage" {
		t.Fatalf("the turn is the sandbox's: %+v", got)
	}
	if got.Input != 5 || got.Output != 30 || got.CacheRead != 700 || got.CacheWrite != 80 {
		t.Fatalf("a message repeated per content block counts once: %+v", got)
	}
	if got.Basis != "rates" || math.Abs(got.USD-815e-6) > 1e-12 {
		t.Fatalf("priced from the rates file: %+v", got)
	}
}

func seedMission(t *testing.T, store missions.Missions, attempts []mission.Attempt) string {
	t.Helper()
	r := missionstest.HarnessSmoke()
	r.State.Attempts = attempts
	doc, err := missions.Encode(r)
	must(t, err)
	must(t, store.CreateMission(context.Background(), doc, nil))
	return r.Handle
}

func piSession(t *testing.T, dir, id string, prompts int) string {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, `{"type":"session","id":%q,"timestamp":"2026-12-21T09:00:00Z"}`+"\n", id)
	for i := range prompts {
		fmt.Fprintf(&b, `{"type":"message","timestamp":"2026-12-21T09:%02d:00Z","message":{"role":"user","content":"step %d"}}`+"\n", i*10, i)
		fmt.Fprintf(&b, `{"type":"message","timestamp":"2026-12-21T09:%02d:30Z","message":{"role":"assistant","model":"model-a","usage":{"input":100,"output":10,"cacheRead":1000,"cacheWrite":0,"cost":{"total":0.5}}}}`+"\n", i*10)
	}
	path := filepath.Join(dir, id+".jsonl")
	must(t, os.WriteFile(path, []byte(b.String()), 0o600))
	return path
}

func TestJourneyLedgerSyncRecordsCrewAttemptsAndGrowsTheRunningTurn(t *testing.T) {
	e := newUsageEnv(t, nil)
	dir := t.TempDir()
	done, live := piSession(t, dir, "done-1", 2), piSession(t, dir, "live-1", 1)
	handle := seedMission(t, e.store, []mission.Attempt{
		{ID: "run-1", Sequence: 1, Step: "S01", Agent: "aviral/trooper-1", Status: mission.AttemptSucceeded, Harness: "pi", SessionID: "done-1", SessionFile: done, Machine: "lab", Started: "2026-12-21T09:00:00Z", Updated: "2026-12-21T09:20:00Z"},
		{ID: "run-2", Sequence: 2, Step: "S02", Agent: "aviral/trooper-2", Status: mission.AttemptRunning, Harness: "pi", SessionID: "live-1", SessionFile: live, Machine: "lab", Started: "2026-12-21T09:00:00Z", Updated: "2026-12-21T09:20:00Z"},
		{ID: "run-3", Sequence: 3, Step: "S03", Agent: "aviral/trooper-3", Status: mission.AttemptFailed, Harness: "pi", SessionID: "gone", SessionFile: filepath.Join(dir, "gone.jsonl"), Machine: "lab", Started: "2026-12-21T09:00:00Z", Updated: "2026-12-21T09:20:00Z"},
	})
	sync := func() map[string]int {
		var code int
		out := captureStdout(t, func() { code = execute([]string{"--json", "usage", "sync"}) })
		var env struct {
			Data map[string]int `json:"data"`
		}
		must(t, json.Unmarshal([]byte(out), &env))
		if code != 0 {
			t.Fatalf("sync exit %d:\n%s", code, out)
		}
		return env.Data
	}
	if got := sync(); got["attempts"] != 2 || got["turns"] != 3 || got["missing"] != 1 {
		t.Fatalf("two attempts synced, one missing its file: %v", got)
	}
	_, r, out := e.report("--since", "all", "--mission", handle)
	if len(r.Turns) != 3 {
		t.Fatalf("three turns for the mission:\n%s", out)
	}
	var last usageRow
	for _, tr := range r.Turns {
		if tr.Attempt == "run-2" {
			last = tr
		} else if tr.Open {
			t.Fatalf("a finished attempt's turn is not open: %+v", tr)
		}
	}
	if last.Step != "S02" || !last.Open || last.Output != 10 {
		t.Fatalf("the running attempt's last turn is open: %+v", r.Turns)
	}
	f, err := os.OpenFile(live, os.O_APPEND|os.O_WRONLY, 0)
	must(t, err)
	fmt.Fprintln(f, `{"type":"message","timestamp":"2026-12-21T09:05:00Z","message":{"role":"assistant","model":"model-a","usage":{"input":1,"output":5,"cacheRead":0,"cacheWrite":0}}}`)
	f.Close()
	sync()
	_, r, _ = e.report("--since", "all", "--actor", "aviral/trooper-2")
	if len(r.Turns) != 1 || r.Turns[0].Key != last.Key || r.Turns[0].Output != 15 || r.Turns[0].Duration() != 5*time.Minute {
		t.Fatalf("the same turn grew in place: %+v", r.Turns)
	}
}

func TestJourneyPricingWindowsAndFilters(t *testing.T) {
	e := newUsageEnv(t, nil)
	now := time.Now().UTC().Truncate(time.Second)
	turn := func(actor, harness, session, model string, ago time.Duration, cost float64, mission string) usage.Turn {
		return usage.Turn{Key: usage.Key(harness, session, 0), Actor: actor, Harness: harness, Session: session, Model: model, Mission: mission,
			Started: now.Add(-ago), Ended: now.Add(-ago + time.Minute), Input: 1_000_000, HarnessCost: cost}
	}
	must(t, e.store.RecordUsage(context.Background(), []usage.Turn{
		turn("aviral/captain", "claude", "a", "model-a", time.Hour, 0, "dotfiles/clones"),
		turn("aviral/trooper-1", "pi", "b", "model-x", 3*24*time.Hour, 0.7, "dotfiles/clones"),
		turn("aviral/judge", "codex", "c", "model-y", 30*24*time.Hour, 0, "mohzi/soc2"),
	}))
	_, r, out := e.report()
	if len(r.Turns) != 1 || r.Turns[0].Basis != "rates" || r.Turns[0].USD != 2 {
		t.Fatalf("the default 24h window, priced from rates:\n%s", out)
	}
	_, r, _ = e.report("--since", "7d")
	if len(r.Turns) != 2 || r.Turns[0].Basis != "harness" || r.Turns[0].USD != 0.7 {
		t.Fatalf("7d adds the pi turn at pi's own cost: %+v", r.Turns)
	}
	_, r, _ = e.report("--since", "all")
	if len(r.Turns) != 3 || r.Turns[0].Basis != "none" || math.Abs(r.USD-2.7) > 1e-9 {
		t.Fatalf("all adds the unpriced codex turn without counting it as $0 spend: %+v", r)
	}
	human := humanLines(r, nil)
	if !strings.HasSuffix(human[1], " -") || strings.Contains(human[1], "$0.00") {
		t.Fatalf("an unpriced turn shows -, not $0.00: %q", human[1])
	}
	_, r, _ = e.report("--since", "all", "--actor", "aviral/judge")
	if len(r.Turns) != 1 || r.Turns[0].Actor != "aviral/judge" {
		t.Fatalf("--actor: %+v", r.Turns)
	}
	_, r, _ = e.report("--since", "all", "--mission", "dotfiles/clones", "--limit", "1")
	if len(r.Turns) != 1 || r.Turns[0].Actor != "aviral/captain" {
		t.Fatalf("--mission with --limit keeps the newest: %+v", r.Turns)
	}
	for _, bad := range [][]string{{"--since", "soon"}, {"--limit", "0"}, {"bogus"}} {
		if code, _, _ := e.report(bad...); code != 2 {
			t.Fatalf("%v is a usage error, exit %d", bad, code)
		}
	}
}

func TestJourneyTheRemoteBusLetsAnAgentRecordOnlyItsOwnUsage(t *testing.T) {
	e := newUsageEnv(t, nil)
	srv := httptest.NewServer(&httpbus.Handler{Backend: e.store, Tokens: map[string]string{httpbus.Admin: "admin", "aviral/trooper-1": "trooper-token"}})
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	mine, theirs := piSession(t, dir, "mine", 1), piSession(t, dir, "theirs", 1)
	seedMission(t, e.store, []mission.Attempt{
		{ID: "run-1", Sequence: 1, Step: "S01", Agent: "aviral/trooper-1", Status: mission.AttemptSucceeded, Harness: "pi", SessionID: "mine", SessionFile: mine, Machine: "lab", Started: "2026-12-21T09:00:00Z", Updated: "2026-12-21T09:20:00Z"},
		{ID: "run-2", Sequence: 2, Step: "S02", Agent: "aviral/trooper-2", Status: mission.AttemptSucceeded, Harness: "pi", SessionID: "theirs", SessionFile: theirs, Machine: "lab", Started: "2026-12-21T09:00:00Z", Updated: "2026-12-21T09:20:00Z"},
	})
	t.Setenv("MISSION_BUS", srv.URL)
	t.Setenv("MISSION_BUS_TOKEN", "trooper-token")
	var code int
	out := captureStdout(t, func() { code = execute([]string{"--json", "usage", "sync"}) })
	if code == 0 || !strings.Contains(out, "may not act as aviral/trooper-2") {
		t.Fatalf("syncing another agent's attempt through the agent's token is refused, exit %d:\n%s", code, out)
	}
	got, err := e.store.Usage(context.Background(), usage.Filter{Actor: "aviral/trooper-2"})
	must(t, err)
	if len(got) != 0 {
		t.Fatalf("nothing of the refused batch is stored: %+v", got)
	}
	if code, r, out := e.report("--since", "all", "--actor", "aviral/trooper-1"); code != 0 || len(r.Turns) != 1 {
		t.Fatalf("the agent recorded and reads its own turn, exit %d:\n%s", code, out)
	}
}
