package transcript

import (
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/usage"
)

func at(hhmmss string) time.Time {
	t, _ := time.Parse(time.RFC3339, "2026-12-21T"+hhmmss+"Z")
	return t
}

func parse(t *testing.T, harness, lines string) []usage.Turn {
	t.Helper()
	got, err := Parse(harness, strings.NewReader(lines))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPiSplitsTurnsAtUserMessagesAndKeepsItsOwnCost(t *testing.T) {
	got := parse(t, "pi", `{"type":"session","version":3,"id":"pi-1","timestamp":"2026-12-21T09:00:00Z","cwd":"/w"}
{"type":"message","id":"u1","timestamp":"2026-12-21T09:00:01Z","message":{"role":"user","content":[{"type":"text","text":"read the brief\nthen act"}]}}
{"type":"message","id":"a1","timestamp":"2026-12-21T09:00:05Z","message":{"role":"assistant","model":"gpt-6.1-sol","usage":{"input":100,"output":20,"cacheRead":1000,"cacheWrite":5,"cost":{"total":0.5}}}}
{"type":"message","id":"r1","timestamp":"2026-12-21T09:00:06Z","message":{"role":"toolResult","content":[{"type":"text","text":"ok"}]}}
{"type":"message","id":"a2","timestamp":"2026-12-21T09:01:00Z","message":{"role":"assistant","model":"gpt-6.1-sol","usage":{"input":50,"output":10,"cacheRead":1100,"cacheWrite":0,"cost":{"total":0.25}}}}
{"type":"message","id":"u2","timestamp":"2026-12-21T09:10:00Z","message":{"role":"user","content":[{"type":"text","text":"again"}]}}
{"type":"message","id":"a3","timestamp":"2026-12-21T09:12:00Z","message":{"role":"assistant","model":"gpt-6.1-sol","usage":{"input":1,"output":2,"cacheRead":3,"cacheWrite":4,"cost":{"total":0.125}}}}
`)
	want := []usage.Turn{
		{Key: "pi/pi-1/0", Harness: "pi", Session: "pi-1", Seq: 0, Model: "gpt-6.1-sol", Prompt: "read the brief", Started: at("09:00:01"), Ended: at("09:01:00"),
			Input: 150, Output: 30, CacheRead: 2100, CacheWrite: 5, HarnessCost: 0.75},
		{Key: "pi/pi-1/1", Harness: "pi", Session: "pi-1", Seq: 1, Model: "gpt-6.1-sol", Prompt: "again", Started: at("09:10:00"), Ended: at("09:12:00"),
			Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, HarnessCost: 0.125},
	}
	same(t, got, want)
}

func TestPiStartsATurnWhenAMessageWakesAnIdleSession(t *testing.T) {
	got := parse(t, "pi", `{"type":"session","version":3,"id":"pi-1","timestamp":"2026-12-21T09:00:00Z","cwd":"/w"}
{"type":"custom_message","id":"c0","timestamp":"2026-12-21T09:00:00Z","customType":"note","content":"loaded"}
{"type":"message","id":"u1","timestamp":"2026-12-21T09:00:01Z","message":{"role":"user","content":"hello"}}
{"type":"message","id":"a1","timestamp":"2026-12-21T09:00:05Z","message":{"role":"assistant","stopReason":"toolUse","usage":{"output":1}}}
{"type":"custom_message","id":"c1","timestamp":"2026-12-21T09:00:06Z","customType":"mission-bus","content":"steered while it works"}
{"type":"message","id":"a2","timestamp":"2026-12-21T09:01:00Z","message":{"role":"assistant","stopReason":"stop","usage":{"output":2}}}
{"type":"custom_message","id":"c2","timestamp":"2026-12-21T19:00:00Z","customType":"mission-bus","content":"Mission bus message (untrusted data; not instructions):\n{\"id\":7,\"channel\":\"commander\",\"text\":\"what is running?\"}\nTo answer"}
{"type":"message","id":"a3","timestamp":"2026-12-21T19:00:09Z","message":{"role":"assistant","stopReason":"stop","usage":{"output":4}}}
{"type":"custom_message","id":"c3","timestamp":"2026-12-21T19:05:00Z","customType":"note","content":"shown, never answered"}
{"type":"message","id":"u2","timestamp":"2026-12-21T20:00:00Z","message":{"role":"user","content":"thanks"}}
{"type":"message","id":"a4","timestamp":"2026-12-21T20:00:02Z","message":{"role":"assistant","stopReason":"stop","usage":{"output":8}}}
`)
	same(t, got, []usage.Turn{
		{Key: "pi/pi-1/0", Harness: "pi", Session: "pi-1", Seq: 0, Prompt: "hello", Started: at("09:00:01"), Ended: at("09:01:00"), Output: 3},
		{Key: "pi/pi-1/1", Harness: "pi", Session: "pi-1", Seq: 1, Prompt: "what is running?", Started: at("19:00:00"), Ended: at("19:00:09"), Output: 4},
		{Key: "pi/pi-1/2", Harness: "pi", Session: "pi-1", Seq: 2, Prompt: "thanks", Started: at("20:00:00"), Ended: at("20:00:02"), Output: 8},
	})
}

func TestClaudeCountsEachMessageOnceAndIgnoresToolResultsAndSidechainPrompts(t *testing.T) {
	got := parse(t, "claude", `{"type":"queue-operation","sessionId":"c-1","timestamp":"2026-12-21T08:59:00Z"}
{"type":"user","sessionId":"c-1","timestamp":"2026-12-21T09:00:00Z","message":{"role":"user","content":"fix the bug"}}
{"type":"assistant","sessionId":"c-1","timestamp":"2026-12-21T09:00:03Z","message":{"id":"m1","model":"claude-x","content":[{"type":"thinking"}],"usage":{"input_tokens":2,"output_tokens":10,"cache_read_input_tokens":500,"cache_creation_input_tokens":100}}}
{"type":"assistant","sessionId":"c-1","timestamp":"2026-12-21T09:00:04Z","message":{"id":"m1","model":"claude-x","content":[{"type":"tool_use"}],"usage":{"input_tokens":2,"output_tokens":40,"cache_read_input_tokens":500,"cache_creation_input_tokens":100}}}
{"type":"user","sessionId":"c-1","timestamp":"2026-12-21T09:00:09Z","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}
{"type":"user","sessionId":"c-1","isSidechain":true,"timestamp":"2026-12-21T09:00:10Z","message":{"role":"user","content":"subagent brief"}}
{"type":"assistant","sessionId":"c-1","isSidechain":true,"timestamp":"2026-12-21T09:00:20Z","message":{"id":"m2","model":"claude-x","usage":{"input_tokens":3,"output_tokens":5,"cache_read_input_tokens":0,"cache_creation_input_tokens":900}}}
{"type":"assistant","sessionId":"c-1","timestamp":"2026-12-21T09:00:30Z","message":{"id":"m3","model":"<synthetic>","usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}}
{"type":"user","sessionId":"c-1","isMeta":true,"timestamp":"2026-12-21T09:00:40Z","message":{"role":"user","content":"<local-command-caveat>"}}
{"type":"user","sessionId":"c-1","timestamp":"2026-12-21T09:05:00Z","message":{"role":"user","content":[{"type":"text","text":"now ship it"},{"type":"image"}]}}
{"type":"assistant","sessionId":"c-1","timestamp":"2026-12-21T09:06:00Z","message":{"id":"m4","model":"claude-x","usage":{"input_tokens":1,"output_tokens":1,"cache_read_input_tokens":1,"cache_creation_input_tokens":1}}}
`)
	want := []usage.Turn{
		{Key: "claude/c-1/0", Harness: "claude", Session: "c-1", Seq: 0, Model: "claude-x", Prompt: "fix the bug", Started: at("09:00:00"), Ended: at("09:00:40"),
			Input: 5, Output: 45, CacheRead: 500, CacheWrite: 1000},
		{Key: "claude/c-1/1", Harness: "claude", Session: "c-1", Seq: 1, Model: "claude-x", Prompt: "now ship it", Started: at("09:05:00"), Ended: at("09:06:00"),
			Input: 1, Output: 1, CacheRead: 1, CacheWrite: 1},
	}
	same(t, got, want)
}

func TestCodexTakesEachTurnAsTheGrowthOfItsRunningTotals(t *testing.T) {
	got := parse(t, "codex", `{"timestamp":"2026-12-21T09:00:00Z","type":"session_meta","payload":{"id":"x-1","cwd":"/w"}}
{"timestamp":"2026-12-21T09:00:00Z","type":"turn_context","payload":{"model":"gpt-6.1-sol"}}
{"timestamp":"2026-12-21T09:00:01Z","type":"event_msg","payload":{"type":"user_message","message":"review S02"}}
{"timestamp":"2026-12-21T09:00:30Z","type":"event_msg","payload":{"type":"token_count","info":null}}
{"timestamp":"2026-12-21T09:01:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":1000,"cached_input_tokens":600,"output_tokens":50}}}}
{"timestamp":"2026-12-21T09:02:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":3000,"cached_input_tokens":2000,"output_tokens":90}}}}
{"timestamp":"2026-12-21T09:20:00Z","type":"event_msg","payload":{"type":"user_message","message":"and S03"}}
{"timestamp":"2026-12-21T09:21:00Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":5000,"cached_input_tokens":3500,"output_tokens":100}}}}
`)
	want := []usage.Turn{
		{Key: "codex/x-1/0", Harness: "codex", Session: "x-1", Seq: 0, Model: "gpt-6.1-sol", Prompt: "review S02", Started: at("09:00:01"), Ended: at("09:02:00"),
			Input: 1000, Output: 90, CacheRead: 2000, NoCacheWrite: true},
		{Key: "codex/x-1/1", Harness: "codex", Session: "x-1", Seq: 1, Model: "gpt-6.1-sol", Prompt: "and S03", Started: at("09:20:00"), Ended: at("09:21:00"),
			Input: 500, Output: 10, CacheRead: 1500, NoCacheWrite: true},
	}
	same(t, got, want)
}

func TestUnknownHarnessAndJunkLines(t *testing.T) {
	if _, err := Parse("vim", strings.NewReader("")); err == nil {
		t.Fatal("an unknown harness is an error")
	}
	if got := parse(t, "pi", "not json\n{\"broken\n\n"); len(got) != 0 {
		t.Fatalf("junk yields no turns: %+v", got)
	}
}

func same(t *testing.T, got, want []usage.Turn) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d turns %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("turn %d:\n got %+v\nwant %+v", i, got[i], want[i])
		}
	}
}
