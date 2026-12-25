package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

const helperArgv = "MISSION_TEST_HELPER_ARGV"

const cliMode = "MISSION_TEST_AS_CLI"

func TestMain(m *testing.M) {
	if os.Getenv(fakeRexMode) == "1" {
		os.Exit(fakeRexClient(os.Args[1:]))
	}
	if os.Getenv(cliMode) == "1" {
		if d, err := time.ParseDuration(os.Getenv(testBeat)); err == nil {
			beatInterval = d
		}
		os.Exit(execute(os.Args[1:]))
	}
	if raw := os.Getenv(helperArgv); raw != "" {
		var argv []string
		if err := json.Unmarshal([]byte(raw), &argv); err != nil {
			panic(err)
		}
		os.Exit(execute(argv))
	}
	dir, err := os.MkdirTemp("", "mission-bus-")
	if err != nil {
		panic(err)
	}
	for _, entry := range os.Environ() {
		if key, _, _ := strings.Cut(entry, "="); strings.HasPrefix(key, "MISSION_") && key != "MISSION_TEST_POSTGRES" && key != "MISSION_TEST_S3" {
			os.Unsetenv(key)
		}
	}
	if os.Getenv("USER") == "" {
		os.Setenv("USER", "mission-test")
	}
	ledgerBuild.dir = dir
	isolateHome(dir)
	os.Setenv("MISSION_BUS", filepath.Join(dir, "bus.db"))
	os.Setenv("MISSION_ACTOR", "")
	if os.Getenv("USER") == "" {
		os.Setenv("USER", "fixture") // containers often leave USER unset
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\necho 'no Rex server' >&2\nexit 4\n"), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho disabled\nexit 1\n"), 0o755); err != nil {
		panic(err)
	}
	os.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

func pathWithoutRex(t *testing.T) string {
	t.Helper()
	dirs := []string{}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if _, e := os.Stat(filepath.Join(dir, "rex")); e != nil {
			dirs = append(dirs, dir)
			continue
		}
		tools, e := os.ReadDir(dir)
		must(t, e)
		links := t.TempDir()
		for _, tool := range tools {
			if tool.Name() != "rex" {
				must(t, os.Symlink(filepath.Join(dir, tool.Name()), filepath.Join(links, tool.Name())))
			}
		}
		dirs = append(dirs, links)
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

func missionProcess(t *testing.T, user string, argv ...string) (*exec.Cmd, io.ReadCloser) {
	t.Helper()
	raw, err := json.Marshal(argv)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), helperArgv+"="+string(raw), "USER="+user, "MISSION_ACTOR=")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	return cmd, stdout
}

type streamEnvelope struct {
	OK    bool `json:"ok"`
	Error struct {
		Code string `json:"code"`
	} `json:"error"`
	Data struct {
		Next     string             `json:"next"`
		Message  bus.Message        `json:"message"`
		Entries  []bus.InboxEntry   `json:"entries"`
		Follows  []bus.FollowTarget `json:"follows"`
		Changed  int                `json:"changed"`
		TimedOut bool               `json:"timed_out"`
	} `json:"data"`
}

func busCode(t *testing.T, user string, argv ...string) (streamEnvelope, int) {
	t.Helper()
	t.Setenv("USER", user)
	var code int
	out := captureStdout(t, func() { code = execute(argv) })
	var env streamEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("mission %v: %v\n%s", argv, err, out)
	}
	if env.OK != (code == 0) || env.Data.Next == "" {
		t.Fatalf("mission %v: exit %d, envelope %s", argv, code, out)
	}
	return env, code
}

func streamOK(t *testing.T, user string, argv ...string) streamEnvelope {
	t.Helper()
	env, code := busCode(t, user, argv...)
	if code != 0 {
		t.Fatalf("mission %v: exit %d, %s", argv, code, env.Error.Code)
	}
	return env
}

func newBus(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
}

func idStr(id int64) string { return strconv.FormatInt(id, 10) }

func TestBusWaitWakesOnPostFromAnotherProcess(t *testing.T) {
	newBus(t)
	busOK(t, "ana", "--as", "captain-demo", "post", "m/demo/plan", "before the wait")
	cmd, stdout := missionProcess(t, "ana", "--as", "trooper-demo-1", "wait", "m/demo/plan", "--timeout", "20s")
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(stdout)
		done <- b
	}()
	time.Sleep(700 * time.Millisecond)
	busOK(t, "ana", "--as", "captain-demo", "post", "m/demo/other", "elsewhere")
	select {
	case b := <-done:
		t.Fatalf("wait ended on a non-matching post: %s", b)
	case <-time.After(300 * time.Millisecond):
	}
	posted := time.Now()
	m := busOK(t, "ana", "--as", "captain-demo", "post", "m/demo/plan", "wake up").Data.Message
	var out []byte
	select {
	case out = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("wait did not return")
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait exit: %v\n%s", err, out)
	}
	if elapsed := time.Since(posted); elapsed > time.Second {
		t.Fatalf("wait returned %v after the post", elapsed)
	}
	var env streamEnvelope
	if err := json.Unmarshal(out, &env); err != nil || !env.OK {
		t.Fatalf("wait output: %v\n%s", err, out)
	}
	want := "mission --as 'trooper-demo-1' wait 'm/demo/plan' --after " + idStr(m.ID) + " --timeout '20s'"
	if env.Data.Message.ID != m.ID || env.Data.Message.Text != "wake up" || env.Data.Next != want {
		t.Fatalf("wait = %+v, next %q", env.Data.Message, env.Data.Next)
	}
	argv := strings.Fields(strings.ReplaceAll(strings.TrimPrefix(env.Data.Next, "mission "), "'", ""))
	argv[len(argv)-1] = "200ms"
	if env, code := busCode(t, "ana", argv...); code != 1 || env.Error.Code != "timeout" {
		t.Fatalf("next wait did not skip the message: exit %d %+v", code, env)
	}
	later := busOK(t, "ana", "--as", "captain-demo", "post", "m/demo/plan", "after").Data.Message
	if got := streamOK(t, "ana", argv...).Data.Message.ID; got != later.ID {
		t.Fatalf("next wait = %d, want %d", got, later.ID)
	}
}

func TestBusWaitTimeoutExitsOne(t *testing.T) {
	newBus(t)
	m := busOK(t, "ana", "--as", "captain-demo", "post", "c", "old").Data.Message
	start := time.Now()
	env, code := busCode(t, "ana", "wait", "c", "--timeout", "150ms")
	if code != 1 || env.OK || env.Error.Code != "timeout" {
		t.Fatalf("timeout: exit %d %+v", code, env)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout took %v", time.Since(start))
	}
	if env.Data.Next != "mission wait 'c' --after "+idStr(m.ID)+" --timeout '150ms'" {
		t.Fatalf("timeout next = %q", env.Data.Next)
	}
	if got := streamOK(t, "ana", "wait", "c", "--after", "0").Data.Message.ID; got != m.ID {
		t.Fatalf("wait --after 0 = %d", got)
	}
	if _, code := busCode(t, "ana", "wait", "c", "--after", "0", "--by", "bo", "--timeout", "100ms"); code != 1 {
		t.Fatalf("--by filter ignored: exit %d", code)
	}
	for _, argv := range [][]string{
		{"wait", "--timeout", "soon"},
		{"wait", "--timeout", "-1s"},
		{"wait", "a", "b"},
	} {
		if env, code := busCode(t, "ana", argv...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}

func TestBusInboxReasonsAndFollows(t *testing.T) {
	newBus(t)
	reasons := func(user, as string, extra ...string) map[int64]string {
		t.Helper()
		got := map[int64]string{}
		for _, e := range streamOK(t, user, append([]string{"--as", as, "inbox"}, extra...)...).Data.Entries {
			got[e.Message.ID] = e.Reason
		}
		return got
	}
	same := func(label string, got, want map[int64]string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s = %v, want %v", label, got, want)
			}
		}
	}
	for _, as := range []string{"captain-demo", "trooper-demo-1", "judge-demo-1", "scout-demo-1"} {
		busOK(t, "ana", "--as", as, "post", "lobby", as+" online")
	}
	if f := streamOK(t, "ana", "--as", "scout-demo-1", "inbox", "follow", "m/plan"); f.Data.Next != "mission --as 'scout-demo-1' inbox follows" {
		t.Fatalf("follow next = %q", f.Data.Next)
	}
	root := busOK(t, "ana", "--as", "captain-demo", "post", "m/plan", "kickoff @trooper-demo-1").Data.Message
	streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "follow", idStr(root.ID))
	copied := busOK(t, "ana", "--as", "trooper-demo-1", "reply", idStr(root.ID), "copy").Data.Message
	reply := busOK(t, "ana", "--as", "", "reply", idStr(root.ID), "on it").Data.Message
	ping := busOK(t, "ana", "--as", "", "reply", idStr(root.ID), "@judge-demo-1 please check").Data.Message

	same("worker", reasons("ana", "trooper-demo-1"), map[int64]string{root.ID: bus.ReasonMention, reply.ID: bus.ReasonThread, ping.ID: bus.ReasonThread})
	same("captain", reasons("ana", "captain-demo"), map[int64]string{reply.ID: bus.ReasonThread, ping.ID: bus.ReasonThread})
	same("judge", reasons("ana", "judge-demo-1"), map[int64]string{reply.ID: bus.ReasonThread, ping.ID: bus.ReasonMention})
	same("scout", reasons("ana", "scout-demo-1"), map[int64]string{reply.ID: bus.ReasonChannel, ping.ID: bus.ReasonChannel})
	if got := reasons("ana", "captain-demo"); got[copied.ID] != "" {
		t.Fatalf("an agent reply woke another agent: %v", got)
	}
	same("judge --reason thread", reasons("ana", "judge-demo-1", "--reason", "thread"), map[int64]string{reply.ID: bus.ReasonThread})
	same("scout --after --limit", reasons("ana", "scout-demo-1", "--after", idStr(reply.ID), "--limit", "1"),
		map[int64]string{ping.ID: bus.ReasonChannel})
	page := streamOK(t, "ana", "--as", "scout-demo-1", "inbox", "--unread", "--limit", "1")
	if page.Data.Next != "mission --as 'scout-demo-1' inbox --unread --limit '1' --after "+idStr(reply.ID) {
		t.Fatalf("inbox next = %q", page.Data.Next)
	}

	follows := streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "follows").Data.Follows
	if len(follows) != 2 || follows[0].Thread >= root.ID || follows[1].Thread != root.ID {
		t.Fatalf("judge follows = %+v", follows)
	}
	streamOK(t, "ana", "--as", "scout-demo-1", "inbox", "unfollow", "m/plan")
	quiet := busOK(t, "ana", "--as", "", "post", "m/plan", "quiet").Data.Message
	if got := reasons("ana", "scout-demo-1"); got[quiet.ID] != "" {
		t.Fatalf("unfollowed channel still delivered: %v", got)
	}

	empty := streamOK(t, "ana", "--as", "scout-demo-1", "inbox", "--after", idStr(quiet.ID), "--wait", "100ms")
	if !empty.Data.TimedOut || len(empty.Data.Entries) != 0 {
		t.Fatalf("empty inbox wait = %+v", empty.Data)
	}
	_, stdout := missionProcess(t, "ana", "--as", "trooper-demo-1", "inbox", "--unread", "--after", idStr(quiet.ID), "--wait", "20s")
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(stdout)
		done <- b
	}()
	time.Sleep(500 * time.Millisecond)
	again := busOK(t, "ana", "--as", "judge-demo-1", "post", "lobby", "@trooper-demo-1 ping").Data.Message
	select {
	case b := <-done:
		var env streamEnvelope
		if err := json.Unmarshal(b, &env); err != nil || len(env.Data.Entries) != 1 || env.Data.Entries[0].Message.ID != again.ID ||
			env.Data.Entries[0].Reason != bus.ReasonMention {
			t.Fatalf("inbox --wait = %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("inbox --wait did not wake")
	}

	for _, argv := range [][]string{
		{"inbox", "--reason", "dm"},
		{"inbox", "follow"},
		{"inbox", "follow", "bad path/"},
		{"inbox", "follows", "x"},
		{"inbox", "bogus"},
		{"inbox", "--through", "1"},
	} {
		if env, code := busCode(t, "ana", argv...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
	if env, code := busCode(t, "ana", "inbox", "follow", "999"); code != 2 || env.Error.Code != "not_found" {
		t.Errorf("follow missing thread: exit %d %+v", code, env)
	}
}

func TestBusInboxMark(t *testing.T) {
	newBus(t)
	busOK(t, "ana", "--as", "judge-demo-1", "post", "c", "judge online")
	var ids []int64
	for i := range 4 {
		ids = append(ids, busOK(t, "ana", "--as", "captain-demo", "post", "c", "@judge-demo-1 hi "+idStr(int64(i))).Data.Message.ID)
	}
	unread := func() []int64 {
		t.Helper()
		var got []int64
		for _, e := range streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "--unread").Data.Entries {
			got = append(got, e.Message.ID)
		}
		return got
	}
	if got := unread(); len(got) != 4 {
		t.Fatalf("unread = %v", got)
	}
	mark := streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "mark", idStr(ids[1]))
	if mark.Data.Changed != 1 || mark.Data.Next != "mission --as 'judge-demo-1' inbox --unread" {
		t.Fatalf("mark = %+v", mark.Data)
	}
	if got := unread(); len(got) != 3 || got[0] != ids[0] || got[1] != ids[2] {
		t.Fatalf("unread after mark = %v", got)
	}
	if again := streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "mark", idStr(ids[1])); again.Data.Changed != 0 {
		t.Fatalf("repeat mark changed %d", again.Data.Changed)
	}
	if un := streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "mark", idStr(ids[1]), "--unread"); un.Data.Changed != 1 {
		t.Fatalf("mark --unread changed %d", un.Data.Changed)
	}
	if got := unread(); len(got) != 4 {
		t.Fatalf("unread after mark --unread = %v", got)
	}
	through := streamOK(t, "ana", "--as", "judge-demo-1", "inbox", "mark", "--through", idStr(ids[2]))
	if through.Data.Changed != 3 {
		t.Fatalf("mark --through changed %d", through.Data.Changed)
	}
	if got := unread(); len(got) != 1 || got[0] != ids[3] {
		t.Fatalf("unread after --through = %v", got)
	}
	all := streamOK(t, "ana", "--as", "judge-demo-1", "inbox").Data.Entries
	if len(all) != 4 || all[0].ReadAt == nil || all[3].ReadAt != nil {
		t.Fatalf("inbox = %+v", all)
	}
	for _, argv := range [][]string{
		{"inbox", "mark"},
		{"inbox", "mark", "x"},
		{"inbox", "mark", "1", "2"},
		{"inbox", "mark", "--through", "2", "--unread"},
		{"inbox", "mark", "1", "--through", "2"},
		{"inbox", "mark", "1", "--limit", "2"},
	} {
		if env, code := busCode(t, "ana", append([]string{"--as", "judge-demo-1"}, argv...)...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}

func TestBusTailLastThenFollows(t *testing.T) {
	newBus(t)
	var posted []int64
	for i := range 5 {
		posted = append(posted, busOK(t, "ana", "--as", "captain-demo", "post", "m/plan", "line "+idStr(int64(i))).Data.Message.ID)
	}
	busOK(t, "ana", "--as", "captain-demo", "post", "m/other", "not in the tail")
	lines := func(stdout io.Reader) <-chan string {
		ch := make(chan string, 16)
		go func() {
			sc := bufio.NewScanner(stdout)
			for sc.Scan() {
				ch <- sc.Text()
			}
			close(ch)
		}()
		return ch
	}
	next := func(ch <-chan string) string {
		t.Helper()
		select {
		case l, ok := <-ch:
			if !ok {
				t.Fatal("tail ended")
			}
			return l
		case <-time.After(5 * time.Second):
			t.Fatal("no tail line")
		}
		return ""
	}
	_, stdout := missionProcess(t, "ana", "tail", "m/plan", "--last", "3", "--json")
	ch := lines(stdout)
	decode := func(l string) bus.Message {
		t.Helper()
		var m bus.Message
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("tail line %q: %v", l, err)
		}
		return m
	}
	for _, want := range posted[2:] {
		if m := decode(next(ch)); m.ID != want {
			t.Fatalf("tail --last line = %d, want %d", m.ID, want)
		}
	}
	busOK(t, "ana", "--as", "captain-demo", "post", "m/other", "still not in the tail")
	live := busOK(t, "ana", "--as", "trooper-demo-1", "post", "m/plan", "live").Data.Message
	if m := decode(next(ch)); m.ID != live.ID || m.Author != "ana/trooper-demo-1" || m.Text != "live" {
		t.Fatalf("live tail line = %+v", m)
	}

	_, text := missionProcess(t, "ana", "tail", "--by", "ana/trooper-demo-1", "--last", "5")
	tch := lines(text)
	if l := next(tch); !strings.HasPrefix(l, "#"+idStr(live.ID)+" m/plan ") || !strings.HasSuffix(l, " ana/trooper-demo-1: live") {
		t.Fatalf("text tail line = %q", l)
	}
	reply := busOK(t, "ana", "--as", "trooper-demo-1", "reply", idStr(posted[0]), "two\nlines", "--label", "k=v").Data.Message
	want := "#" + idStr(reply.ID) + " m/plan re #" + idStr(posted[0]) + " "
	if l := next(tch); !strings.HasPrefix(l, want) || !strings.HasSuffix(l, " ana/trooper-demo-1 [k=v]: two") {
		t.Fatalf("text reply line = %q", l)
	}
	if l := next(tch); l != "    lines" {
		t.Fatalf("continuation line = %q", l)
	}

	for _, argv := range [][]string{
		{"tail", "--last", "0"},
		{"tail", "--last", "2", "--after", "1"},
		{"tail", "a", "b"},
	} {
		if env, code := busCode(t, "ana", argv...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}
