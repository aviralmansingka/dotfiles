package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

const fakeDispatchPi = `#!/bin/sh
printf '%s\037' "$@" >> "$FAKE_LOG/argv"
echo "pong from $MISSION_DISPATCH_ACTOR"
`

func dispatchOnce(t *testing.T) (int, []bus.DispatchJob, string) {
	t.Helper()
	var code int
	out := captureStdout(t, func() { code = execute([]string{"--json", "dispatch", "--once"}) })
	var env struct {
		Data struct {
			Jobs []bus.DispatchJob `json:"jobs"`
		} `json:"data"`
	}
	must(t, json.Unmarshal([]byte(out), &env))
	return code, env.Data.Jobs, out
}

func TestDispatchColdTagReactsThenReplies(t *testing.T) {
	bin, logs := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(bin, "pi"), []byte(fakeDispatchPi), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FAKE_LOG", logs)
	t.Setenv("MISSION_ACTOR", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, k := range []string{"MISSION_DISPATCH_CONFIG", "MISSION_DISPATCH_HARNESS", "MISSION_DISPATCH_MODEL", "MISSION_DISPATCH_CWD", "MISSION_DISPATCH_RUNNER"} {
		t.Setenv(k, "")
	}
	busPath := filepath.Join(t.TempDir(), "bus.db")
	t.Setenv("MISSION_BUS", busPath)
	store, err := openSQLite(context.Background(), busPath)
	must(t, err)
	t.Cleanup(func() { store.Close() })
	must(t, store.RegisterActor(context.Background(), "aviral/captain-demo", ""))
	_, err = store.DispatchFloor(context.Background())
	must(t, err)

	m := busOK(t, "aviral", "post", "general", "@captain-demo what is the plan?", "--as", "").Data.Message
	code, jobs, out := dispatchOnce(t)
	if code != 0 || len(jobs) != 1 || jobs[0].State != "done" || !strings.Contains(out, `"state": "done"`) {
		t.Fatalf("dispatch --once exit %d\n%s", code, out)
	}
	thread, err := store.Read(context.Background(), bus.ReadFilter{Thread: m.ID})
	must(t, err)
	var replies []bus.Message
	for _, r := range thread {
		if r.ID != m.ID && bus.IsAgent(r.Author) {
			replies = append(replies, r)
		}
	}
	if len(replies) != 1 || replies[0].Author != "aviral/captain-demo" || replies[0].Re != m.ID || replies[0].ReplyTo != m.ID ||
		replies[0].Text != "pong from aviral/captain-demo" {
		t.Fatalf("replies = %+v", replies)
	}
	if !slices.Contains(thread[0].Reactions["eyes"], "aviral/captain-demo") {
		t.Fatalf("no 👀 from the agent: %+v", thread[0].Reactions)
	}
	changes, err := store.Changes(context.Background(), 0, 10000)
	must(t, err)
	react := slices.IndexFunc(changes, func(c bus.Change) bool { return c.Message == m.ID && c.Kind == "react" })
	reply := slices.IndexFunc(changes, func(c bus.Change) bool { return c.Message == replies[0].ID && c.Kind == "post" })
	if react < 0 || react > reply {
		t.Fatalf("👀 at change %d, reply at %d", react, reply)
	}
	raw, err := os.ReadFile(filepath.Join(logs, "argv"))
	must(t, err)
	argv := strings.Split(strings.TrimSuffix(string(raw), "\x1f"), "\x1f")
	session := ""
	if i := slices.Index(argv, "--session"); i >= 0 && i+1 < len(argv) {
		session = argv[i+1]
	}
	if argv[0] != "-p" || !strings.HasSuffix(session, ".jsonl") || !strings.HasPrefix(argv[len(argv)-1], "@") {
		t.Fatalf("pi argv = %q", argv)
	}
	unread, err := store.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral/captain-demo", UnreadOnly: true, Tags: true})
	must(t, err)
	if len(unread) != 0 {
		t.Fatalf("the mention stays unread: %+v", unread)
	}
	if code, again, out := dispatchOnce(t); code != 0 || len(again) != 0 {
		t.Fatalf("a second pass started %+v\n%s", again, out)
	}
}
