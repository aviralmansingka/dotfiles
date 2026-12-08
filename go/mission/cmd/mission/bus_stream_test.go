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

// helperArgv makes the test binary act as the mission CLI: a child started by
// missionProcess runs execute on the JSON argv in this variable and exits.
const helperArgv = "MISSION_TEST_HELPER_ARGV"

// cliMode makes the test binary act as the mission CLI on its own argv, so a
// shell script can run it as `mission` (see TestSkillCommsLoopRuns).
const cliMode = "MISSION_TEST_AS_CLI"

func TestMain(m *testing.M) {
	if os.Getenv(cliMode) == "1" {
		os.Exit(execute(os.Args[1:]))
	}
	if raw := os.Getenv(helperArgv); raw != "" {
		var argv []string
		if err := json.Unmarshal([]byte(raw), &argv); err != nil {
			panic(err)
		}
		os.Exit(execute(argv))
	}
	if os.Getenv("MISSION_BUS") == "" {
		dir, err := os.MkdirTemp("", "mission-bus-")
		if err != nil {
			panic(err)
		}
		os.Setenv("MISSION_BUS", filepath.Join(dir, "bus.db"))
		code := m.Run()
		os.RemoveAll(dir)
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// missionProcess starts the mission CLI in a separate process as $USER=user,
// sharing this test's $MISSION_BUS.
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

// busCode runs one in-process CLI invocation and returns its exit code too.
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

// TestBusWaitWakesOnPostFromAnotherProcess blocks `mission wait` in a child
// process, posts from this one, and expects the child to print the matching
// message within a second, with a next command whose cursor skips it.
func TestBusWaitWakesOnPostFromAnotherProcess(t *testing.T) {
	newBus(t)
	busOK(t, "ana", "--as", "captain", "post", "m/demo/plan", "before the wait")
	cmd, stdout := missionProcess(t, "ana", "--as", "worker", "wait", "m/demo/plan", "--timeout", "20s")
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(stdout)
		done <- b
	}()
	time.Sleep(700 * time.Millisecond) // let the child reach Wait
	// A post that does not match must not end the wait.
	busOK(t, "ana", "--as", "captain", "post", "m/demo/other", "elsewhere")
	select {
	case b := <-done:
		t.Fatalf("wait ended on a non-matching post: %s", b)
	case <-time.After(300 * time.Millisecond):
	}
	posted := time.Now()
	m := busOK(t, "ana", "--as", "captain", "post", "m/demo/plan", "wake up").Data.Message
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
	want := "mission --as 'worker' wait 'm/demo/plan' --after " + idStr(m.ID) + " --timeout '20s'"
	if env.Data.Message.ID != m.ID || env.Data.Message.Text != "wake up" || env.Data.Next != want {
		t.Fatalf("wait = %+v, next %q", env.Data.Message, env.Data.Next)
	}
	// The next command's cursor is past the message, so it waits for a new one.
	argv := strings.Fields(strings.ReplaceAll(strings.TrimPrefix(env.Data.Next, "mission "), "'", ""))
	argv[len(argv)-1] = "200ms"
	if env, code := busCode(t, "ana", argv...); code != 1 || env.Error.Code != "timeout" {
		t.Fatalf("next wait did not skip the message: exit %d %+v", code, env)
	}
	later := busOK(t, "ana", "--as", "captain", "post", "m/demo/plan", "after").Data.Message
	if got := streamOK(t, "ana", argv...).Data.Message.ID; got != later.ID {
		t.Fatalf("next wait = %d, want %d", got, later.ID)
	}
}

// TestBusWaitTimeoutExitsOne checks the timeout path and its continuation.
func TestBusWaitTimeoutExitsOne(t *testing.T) {
	newBus(t)
	m := busOK(t, "ana", "post", "c", "old").Data.Message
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
	// An existing match after the cursor returns at once; filters apply.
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

// TestBusInboxReasonsAndFollows routes a mention, a followed-thread reply, and
// a followed-channel post to the right inboxes with the right reasons.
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
	// Everyone appears by posting.
	for _, as := range []string{"captain", "worker", "judge", "scout"} {
		busOK(t, "ana", "--as", as, "post", "lobby", as+" online")
	}
	// The scout follows the channel; the judge follows the thread.
	if f := streamOK(t, "ana", "--as", "scout", "inbox", "follow", "m/plan"); f.Data.Next != "mission --as 'scout' inbox follows" {
		t.Fatalf("follow next = %q", f.Data.Next)
	}
	root := busOK(t, "ana", "--as", "captain", "post", "m/plan", "kickoff @worker").Data.Message
	streamOK(t, "ana", "--as", "judge", "inbox", "follow", idStr(root.ID))
	reply := busOK(t, "ana", "--as", "worker", "reply", idStr(root.ID), "on it").Data.Message
	// A reply that mentions a thread follower stays a mention for them.
	ping := busOK(t, "ana", "--as", "worker", "reply", idStr(root.ID), "@judge please check").Data.Message

	same("worker", reasons("ana", "worker"), map[int64]string{root.ID: bus.ReasonMention})
	// The captain posted the root, so they follow the thread.
	same("captain", reasons("ana", "captain"), map[int64]string{reply.ID: bus.ReasonThread, ping.ID: bus.ReasonThread})
	same("judge", reasons("ana", "judge"), map[int64]string{reply.ID: bus.ReasonThread, ping.ID: bus.ReasonMention})
	same("scout", reasons("ana", "scout"), map[int64]string{
		root.ID: bus.ReasonChannel, reply.ID: bus.ReasonChannel, ping.ID: bus.ReasonChannel})
	same("judge --reason thread", reasons("ana", "judge", "--reason", "thread"), map[int64]string{reply.ID: bus.ReasonThread})
	same("scout --after --limit", reasons("ana", "scout", "--after", idStr(root.ID), "--limit", "1"),
		map[int64]string{reply.ID: bus.ReasonChannel})
	page := streamOK(t, "ana", "--as", "scout", "inbox", "--unread", "--limit", "1")
	if page.Data.Next != "mission --as 'scout' inbox --unread --limit '1' --after "+idStr(root.ID) {
		t.Fatalf("inbox next = %q", page.Data.Next)
	}

	follows := streamOK(t, "ana", "--as", "judge", "inbox", "follows").Data.Follows
	// The judge follows the root it asked for and the thread of its own lobby post.
	if len(follows) != 2 || follows[0].Thread >= root.ID || follows[1].Thread != root.ID {
		t.Fatalf("judge follows = %+v", follows)
	}
	// Unfollowing the channel stops channel fan-out.
	streamOK(t, "ana", "--as", "scout", "inbox", "unfollow", "m/plan")
	quiet := busOK(t, "ana", "--as", "captain", "post", "m/plan", "quiet").Data.Message
	if got := reasons("ana", "scout"); got[quiet.ID] != "" {
		t.Fatalf("unfollowed channel still delivered: %v", got)
	}

	// inbox --wait blocks for a new entry; an empty wait reports timed_out.
	empty := streamOK(t, "ana", "--as", "scout", "inbox", "--after", idStr(quiet.ID), "--wait", "100ms")
	if !empty.Data.TimedOut || len(empty.Data.Entries) != 0 {
		t.Fatalf("empty inbox wait = %+v", empty.Data)
	}
	_, stdout := missionProcess(t, "ana", "--as", "worker", "inbox", "--unread", "--after", idStr(quiet.ID), "--wait", "20s")
	done := make(chan []byte, 1)
	go func() {
		b, _ := io.ReadAll(stdout)
		done <- b
	}()
	time.Sleep(500 * time.Millisecond)
	again := busOK(t, "ana", "--as", "judge", "post", "lobby", "@worker ping").Data.Message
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

// TestBusInboxMark covers mark ID, mark ID --unread, and mark --through ID.
func TestBusInboxMark(t *testing.T) {
	newBus(t)
	busOK(t, "ana", "--as", "judge", "post", "c", "judge online")
	var ids []int64
	for i := range 4 {
		ids = append(ids, busOK(t, "ana", "post", "c", "@judge hi "+idStr(int64(i))).Data.Message.ID)
	}
	unread := func() []int64 {
		t.Helper()
		var got []int64
		for _, e := range streamOK(t, "ana", "--as", "judge", "inbox", "--unread").Data.Entries {
			got = append(got, e.Message.ID)
		}
		return got
	}
	if got := unread(); len(got) != 4 {
		t.Fatalf("unread = %v", got)
	}
	mark := streamOK(t, "ana", "--as", "judge", "inbox", "mark", idStr(ids[1]))
	if mark.Data.Changed != 1 || mark.Data.Next != "mission --as 'judge' inbox --unread" {
		t.Fatalf("mark = %+v", mark.Data)
	}
	if got := unread(); len(got) != 3 || got[0] != ids[0] || got[1] != ids[2] {
		t.Fatalf("unread after mark = %v", got)
	}
	if again := streamOK(t, "ana", "--as", "judge", "inbox", "mark", idStr(ids[1])); again.Data.Changed != 0 {
		t.Fatalf("repeat mark changed %d", again.Data.Changed)
	}
	if un := streamOK(t, "ana", "--as", "judge", "inbox", "mark", idStr(ids[1]), "--unread"); un.Data.Changed != 1 {
		t.Fatalf("mark --unread changed %d", un.Data.Changed)
	}
	if got := unread(); len(got) != 4 {
		t.Fatalf("unread after mark --unread = %v", got)
	}
	through := streamOK(t, "ana", "--as", "judge", "inbox", "mark", "--through", idStr(ids[2]))
	if through.Data.Changed != 3 {
		t.Fatalf("mark --through changed %d", through.Data.Changed)
	}
	if got := unread(); len(got) != 1 || got[0] != ids[3] {
		t.Fatalf("unread after --through = %v", got)
	}
	// Read entries stay listed without --unread, with read_at set.
	all := streamOK(t, "ana", "--as", "judge", "inbox").Data.Entries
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
		if env, code := busCode(t, "ana", append([]string{"--as", "judge"}, argv...)...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}

// TestBusTailLastThenFollows starts tail in a child process: it prints the
// newest N matches, then each new match as it arrives.
func TestBusTailLastThenFollows(t *testing.T) {
	newBus(t)
	var posted []int64
	for i := range 5 {
		posted = append(posted, busOK(t, "ana", "post", "m/plan", "line "+idStr(int64(i))).Data.Message.ID)
	}
	busOK(t, "ana", "post", "m/other", "not in the tail")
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
	busOK(t, "ana", "post", "m/other", "still not in the tail")
	live := busOK(t, "ana", "--as", "worker", "post", "m/plan", "live").Data.Message
	if m := decode(next(ch)); m.ID != live.ID || m.Author != "ana/worker" || m.Text != "live" {
		t.Fatalf("live tail line = %+v", m)
	}

	// Without --json each message is one human line; filters apply.
	_, text := missionProcess(t, "ana", "tail", "--by", "ana/worker", "--last", "5")
	tch := lines(text)
	if l := next(tch); !strings.HasPrefix(l, "#"+idStr(live.ID)+" m/plan ") || !strings.HasSuffix(l, " ana/worker: live") {
		t.Fatalf("text tail line = %q", l)
	}
	reply := busOK(t, "ana", "--as", "worker", "reply", idStr(posted[0]), "two\nlines", "--label", "k=v").Data.Message
	want := "#" + idStr(reply.ID) + " m/plan re #" + idStr(posted[0]) + " "
	if l := next(tch); !strings.HasPrefix(l, want) || !strings.HasSuffix(l, " ana/worker [k=v]: two") {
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
