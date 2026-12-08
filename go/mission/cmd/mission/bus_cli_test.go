package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type busEnvelope struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Data struct {
		Actor     string        `json:"actor"`
		Next      string        `json:"next"`
		Message   bus.Message   `json:"message"`
		Duplicate bool          `json:"duplicate"`
		Messages  []bus.Message `json:"messages"`
		Channels  []bus.Channel `json:"channels"`
		Actors    []bus.Actor   `json:"actors"`
		Channel   string        `json:"channel"`
	} `json:"data"`
}

// busRun runs one CLI invocation as $USER and decodes its JSON envelope.
func busRun(t *testing.T, user string, argv ...string) busEnvelope {
	t.Helper()
	t.Setenv("USER", user)
	var code int
	out := captureStdout(t, func() { code = execute(argv) })
	var env busEnvelope
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("mission %v: %v\n%s", argv, err, out)
	}
	if env.OK != (code == 0) {
		t.Fatalf("mission %v: ok=%v but exit %d", argv, env.OK, code)
	}
	if env.Data.Next == "" {
		t.Fatalf("mission %v: no data.next\n%s", argv, out)
	}
	return env
}

func busOK(t *testing.T, user string, argv ...string) busEnvelope {
	t.Helper()
	env := busRun(t, user, argv...)
	if !env.OK {
		t.Fatalf("mission %v: %s: %s", argv, env.Error.Code, env.Error.Message)
	}
	return env
}

// TestBusThreeActorConversation drives two channels, one thread with three
// replies, and a subtree read through the CLI, then reads it back.
func TestBusThreeActorConversation(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	const ana, bo = "ana", "bo"
	id := func(m bus.Message) string { return strconv.FormatInt(m.ID, 10) }

	if got := busOK(t, ana, "whoami", "--as", "captain").Data.Actor; got != "ana/captain" {
		t.Fatalf("whoami = %q", got)
	}
	t.Setenv("MISSION_ACTOR", "worker")
	if got := busOK(t, ana, "whoami").Data.Actor; got != "ana/worker" {
		t.Fatalf("whoami from MISSION_ACTOR = %q", got)
	}
	t.Setenv("MISSION_ACTOR", "")
	if got := busOK(t, bo, "whoami").Data.Actor; got != "bo" {
		t.Fatalf("whoami without profile = %q", got)
	}

	// The worker and the judge appear by posting; there is no registration.
	hello := busOK(t, ana, "--as", "worker", "post", "m/demo/plan", "worker online").Data.Message
	watch := busOK(t, bo, "--as", "judge", "post", "m/demo/review", "judge online").Data.Message
	created := busOK(t, ana, "--as", "captain", "channels", "create", "m/demo/ops", "--private")
	if created.Data.Channel != "m/demo/ops" || created.Data.Next != "mission --as 'captain' read 'm/demo/ops'" {
		t.Fatalf("channels create = %+v", created.Data)
	}

	// An unknown mention is rejected with suggestions and stores nothing.
	bad := busRun(t, ana, "--as", "captain", "post", "m/demo/plan", "hi @wrker")
	if bad.OK || bad.Error.Code != "unknown_mention" || !strings.Contains(bad.Error.Message, "closest: @ana/worker") ||
		!strings.Contains(bad.Error.Message, "backticks") {
		t.Fatalf("unknown mention = %+v", bad)
	}

	root := busOK(t, ana, "--as", "captain", "post", "m/demo/plan", "kickoff @worker @bo/judge, see `@nobody`",
		"--label", "kind=ask", "--idempotency-key", "kickoff").Data.Message
	r1 := busOK(t, ana, "--as", "worker", "reply", id(root), "on it @captain", "--label", "status=wip").Data.Message
	r2post := busOK(t, bo, "--as", "judge", "post", id(root), "watching @ana/worker")
	r2 := r2post.Data.Message
	r3 := busOK(t, ana, "--as", "captain", "reply", id(r1), "thanks").Data.Message
	if r2post.Data.Next != "mission --as 'judge' read "+id(root)+" --after "+id(r2) {
		t.Fatalf("post next = %q", r2post.Data.Next)
	}

	// A retry with the same key is a duplicate; a changed payload conflicts.
	dup := busOK(t, ana, "--as", "captain", "post", "m/demo/plan", "kickoff @worker @bo/judge, see `@nobody`",
		"--label", "kind=ask", "--idempotency-key", "kickoff")
	if !dup.Data.Duplicate || dup.Data.Message.ID != root.ID {
		t.Fatalf("duplicate = %+v", dup.Data)
	}
	conflict := busRun(t, ana, "--as", "captain", "post", "m/demo/plan", "changed", "--idempotency-key", "kickoff")
	if conflict.OK || conflict.Error.Code != "idempotency_conflict" || !strings.Contains(conflict.Error.Message, "message "+id(root)) {
		t.Fatalf("conflict = %+v", conflict)
	}

	type row struct {
		id       int64
		channel  string
		re       int64
		replyTo  int64
		author   string
		labels   map[string]string
		mentions []string
	}
	want := []row{
		{hello.ID, "m/demo/plan", 0, 0, "ana/worker", nil, nil},
		{watch.ID, "m/demo/review", 0, 0, "bo/judge", nil, nil},
		{root.ID, "m/demo/plan", 0, 0, "ana/captain", map[string]string{"kind": "ask"}, []string{"ana/worker", "bo/judge"}},
		{r1.ID, "m/demo/plan", root.ID, root.ID, "ana/worker", map[string]string{"status": "wip"}, []string{"ana/captain"}},
		{r2.ID, "m/demo/plan", root.ID, 0, "bo/judge", nil, []string{"ana/worker"}},
		{r3.ID, "m/demo/plan", root.ID, r1.ID, "ana/captain", nil, nil},
	}
	check := func(label string, got []bus.Message, want []row) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %d messages, want %d: %+v", label, len(got), len(want), got)
		}
		for i, w := range want {
			g := got[i]
			if g.ID != w.id || g.Channel != w.channel || g.Re != w.re || g.ReplyTo != w.replyTo || g.Author != w.author ||
				len(g.Labels) != len(w.labels) || !slices.Equal(g.Mentions, w.mentions) {
				t.Fatalf("%s[%d] = %+v, want %+v", label, i, g, w)
			}
			for k, v := range w.labels {
				if g.Labels[k] != v {
					t.Fatalf("%s[%d] labels = %v, want %v", label, i, g.Labels, w.labels)
				}
			}
		}
	}

	// Subtree read: both channels, in id order, and a next that continues it.
	sub := busOK(t, bo, "read", "m/demo/")
	check("subtree", sub.Data.Messages, want)
	if sub.Data.Next != "mission read 'm/demo/' --after "+id(r3) {
		t.Fatalf("subtree next = %q", sub.Data.Next)
	}
	if len(busOK(t, bo, "read", "m/dem/").Data.Messages) != 0 {
		t.Fatal("prefix matched a neighbouring path")
	}

	// Thread reads from the root or any reply, and via --re.
	check("thread", busOK(t, bo, "read", id(r2)).Data.Messages, want[2:])
	check("--re", busOK(t, bo, "read", "--re", id(root)).Data.Messages, want[2:])
	check("channel", busOK(t, bo, "read", "m/demo/review").Data.Messages, want[1:2])
	check("--by", busOK(t, bo, "read", "--by", "ana/captain").Data.Messages, []row{want[2], want[5]})
	check("--label k", busOK(t, bo, "read", "--label", "status").Data.Messages, want[3:4])
	check("--label k=v", busOK(t, bo, "read", "--label", "kind=ask").Data.Messages, want[2:3])
	check("--text", busOK(t, bo, "read", "--text", "online").Data.Messages, want[:2])
	check("--before", busOK(t, bo, "read", "--before", id(r1), "--limit", "2").Data.Messages, want[1:3])

	// Paging with --limit follows next until the read is empty.
	var paged []bus.Message
	argv := []string{"read", "m/demo/", "--limit", "4"}
	for range 3 {
		page := busOK(t, bo, argv...)
		if len(page.Data.Messages) == 0 {
			break
		}
		paged = append(paged, page.Data.Messages...)
		argv = strings.Fields(strings.ReplaceAll(strings.TrimPrefix(page.Data.Next, "mission "), "'", ""))
	}
	check("paged", paged, want)

	// Unread counts are per caller; --mark advances the caller's positions.
	unread := func(user string, as string) map[string]int64 {
		got := map[string]int64{}
		for _, c := range busOK(t, user, "--as", as, "channels", "m/demo").Data.Channels {
			got[c.Path] = c.Unread
		}
		return got
	}
	// The judge's own posts (r2 and the review channel) are never unread to them.
	if got := unread(bo, "judge"); got["m/demo/plan"] != 4 || got["m/demo/review"] != 0 || len(got) != 2 {
		t.Fatalf("unread before mark = %v (private ops must stay hidden)", got)
	}
	busOK(t, bo, "--as", "judge", "read", "m/demo/plan", "--limit", "2", "--mark")
	if got := unread(bo, "judge"); got["m/demo/plan"] != 2 || got["m/demo/review"] != 0 {
		t.Fatalf("unread after partial mark = %v", got)
	}
	if got := unread(ana, "captain"); got["m/demo/plan"] != 3 {
		t.Fatalf("another actor's unread = %v", got)
	}
	busOK(t, bo, "--as", "judge", "read", "m/demo/", "--mark")
	if got := unread(bo, "judge"); got["m/demo/plan"] != 0 || got["m/demo/review"] != 0 {
		t.Fatalf("unread after full mark = %v", got)
	}

	actors := busOK(t, bo, "actors").Data.Actors
	var actorIDs []string
	for _, a := range actors {
		actorIDs = append(actorIDs, a.ID)
	}
	if !slices.Equal(actorIDs, []string{"ana/captain", "ana/worker", "bo/judge"}) {
		t.Fatalf("actors = %v", actorIDs)
	}
}

func TestBusUsageErrors(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	for _, argv := range [][]string{
		{"post", "c"},
		{"reply", "c", "x"},
		{"read", "a", "b"},
		{"read", "--limit", "0"},
		{"read", "1", "--re", "1"},
		{"post", "c", "x", "--label", "k"},
		{"post", "c", "x", "--label", "mission.step=S01"},
		{"channels", "--private"},
		{"whoami", "--as", "a/b"},
		{"read", "c", "--last", "2", "--after", "1"},
		{"read", "c", "--last", "2", "--limit", "3"},
		{"read", "c", "--last", "0"},
		{"tail", "c", "--limit", "3"},
		{"wait", "c", "--before", "3"},
		{"inbox", "--through", "3"},
		{"inbox", "follows", "--unread"},
		{"inbox", "mark", "3", "--limit", "1"},
		{"whoami", "--vault", "/nonexistent"},
	} {
		if env := busRun(t, "ana", argv...); env.OK || env.Error.Code == "" {
			t.Errorf("mission %v accepted: %+v", argv, env)
		}
	}
	if env := busRun(t, "ana", "reply", "42", "x"); env.Error.Code != "not_found" {
		t.Fatalf("reply to missing = %+v", env)
	}
	out := captureStdout(t, func() { execute([]string{"read", "--help"}) })
	if !strings.Contains(out, "mission read [CHANNEL|CHANNEL/|ID]") {
		t.Fatalf("read --help = %s", out)
	}
}

// TestBusReadMarkNeverMarksUnshown reproduces the S02 review case: a thread
// read with --mark must not mark newer roots of the same channel read, and a
// filtered read advances only through the messages it showed.
func TestBusReadMarkNeverMarksUnshown(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	id := func(m bus.Message) string { return strconv.FormatInt(m.ID, 10) }
	unread := func() int64 {
		for _, c := range busOK(t, "bo", "channels", "c").Data.Channels {
			if c.Path == "c" {
				return c.Unread
			}
		}
		t.Fatal("channel c missing")
		return 0
	}
	position := func() int64 {
		chans := busOK(t, "bo", "channels", "c").Data.Channels
		return chans[0].LastID - chans[0].Unread // valid while ids are contiguous
	}
	m1 := busOK(t, "ana", "post", "c", "one").Data.Message
	m2 := busOK(t, "ana", "post", "c", "two").Data.Message
	root := busOK(t, "ana", "post", "c", "thread root").Data.Message
	r1 := busOK(t, "ana", "reply", id(root), "reply one").Data.Message
	r2 := busOK(t, "ana", "reply", id(root), "reply two").Data.Message
	n6 := busOK(t, "ana", "post", "c", "new root six").Data.Message
	busOK(t, "ana", "post", "c", "new root seven")
	r3 := busOK(t, "ana", "reply", id(root), "reply after the new roots").Data.Message
	if r1.ID != 4 || r2.ID != 5 || n6.ID != 6 || r3.ID != 8 {
		t.Fatalf("ids = %d %d %d %d", r1.ID, r2.ID, n6.ID, r3.ID)
	}
	// The thread read shows 3, 4, 5, 8. Messages 1 and 2 come before the
	// thread and 6, 7 between its replies, so nothing is marked.
	busOK(t, "bo", "read", id(root), "--mark")
	if got := unread(); got != 8 {
		t.Fatalf("thread read marked unshown messages: unread %d", got)
	}
	// A channel page through 2, then the thread: 3, 4, 5 are now contiguous.
	busOK(t, "bo", "read", "c", "--limit", "2", "--mark")
	if got := position(); got != m2.ID {
		t.Fatalf("position after page = %d", got)
	}
	busOK(t, "bo", "read", id(root), "--mark")
	if got := position(); got != r2.ID {
		t.Fatalf("position after thread = %d, want %d (6 and 7 stay unread)", got, r2.ID)
	}
	if got := unread(); got != 3 {
		t.Fatalf("unread = %d, want 6, 7, 8", got)
	}
	// A filtered read that skips 6 cannot pass it; an --after read that skips
	// past the position cannot either.
	busOK(t, "bo", "read", "c", "--text", "seven", "--mark")
	busOK(t, "bo", "read", "c", "--after", id(n6), "--mark")
	if got := position(); got != r2.ID {
		t.Fatalf("position after skipping reads = %d", got)
	}
	busOK(t, "bo", "read", "c", "--after", id(m1), "--mark")
	if got := unread(); got != 0 {
		t.Fatalf("full read left %d unread", got)
	}
}

// TestBusReadLast reads the newest N matches in ascending order, and its next
// command continues forward from the head that read covered.
func TestBusReadLast(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	var ids []int64
	for i := range 5 {
		ids = append(ids, busOK(t, "ana", "post", "c", "m"+strconv.Itoa(i)).Data.Message.ID)
	}
	busOK(t, "ana", "post", "other", "elsewhere")
	env := busOK(t, "ana", "read", "c", "--last", "2")
	var got []int64
	for _, m := range env.Data.Messages {
		got = append(got, m.ID)
	}
	if !slices.Equal(got, ids[3:]) {
		t.Fatalf("read --last 2 = %v, want %v", got, ids[3:])
	}
	if !strings.HasSuffix(env.Data.Next, " read 'c' --after "+strconv.FormatInt(ids[4]+1, 10)) {
		t.Fatalf("next = %q", env.Data.Next)
	}
	if n := len(busOK(t, "ana", "read", "c", "--last", "9").Data.Messages); n != 5 {
		t.Fatalf("read --last 9 returned %d messages, want all 5", n)
	}
	if n := len(busOK(t, "ana", "read", "empty", "--last", "3").Data.Messages); n != 0 {
		t.Fatalf("read --last on an empty channel returned %d messages", n)
	}
}
