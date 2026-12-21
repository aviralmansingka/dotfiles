package main

import (
	"encoding/json"
	"fmt"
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
		Typers    []bus.Typer   `json:"typers"`
	} `json:"data"`
}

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

func TestBusThreeActorConversation(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	const ana, bo = "ana", "bo"
	id := func(m bus.Message) string { return strconv.FormatInt(m.ID, 10) }

	if got := busOK(t, ana, "whoami", "--as", "captain-demo").Data.Actor; got != "ana/captain-demo" {
		t.Fatalf("whoami = %q", got)
	}
	t.Setenv("MISSION_ACTOR", "trooper-demo-1")
	if got := busOK(t, ana, "whoami").Data.Actor; got != "ana/trooper-demo-1" {
		t.Fatalf("whoami from MISSION_ACTOR = %q", got)
	}
	t.Setenv("MISSION_ACTOR", "")
	if got := busOK(t, bo, "whoami").Data.Actor; got != "bo" {
		t.Fatalf("whoami without profile = %q", got)
	}

	hello := busOK(t, ana, "--as", "trooper-demo-1", "post", "m/demo/plan", "worker online").Data.Message
	watch := busOK(t, bo, "--as", "judge-demo-1", "post", "m/demo/review", "judge online").Data.Message
	created := busOK(t, ana, "--as", "captain-demo", "channels", "create", "m/demo/ops", "--private")
	if created.Data.Channel != "m/demo/ops" || created.Data.Next != "mission --as 'captain-demo' read 'm/demo/ops'" {
		t.Fatalf("channels create = %+v", created.Data)
	}

	bad := busRun(t, ana, "--as", "captain-demo", "post", "m/demo/plan", "hi @troper-demo-1")
	if bad.OK || bad.Error.Code != "unknown_mention" || !strings.Contains(bad.Error.Message, "closest: @ana/trooper-demo-1") ||
		!strings.Contains(bad.Error.Message, "backticks") {
		t.Fatalf("unknown mention = %+v", bad)
	}

	root := busOK(t, ana, "--as", "captain-demo", "post", "m/demo/plan", "kickoff @trooper-demo-1 @bo/judge-demo-1, see `@nobody`",
		"--label", "kind=ask", "--idempotency-key", "kickoff").Data.Message
	r1 := busOK(t, ana, "--as", "trooper-demo-1", "reply", id(root), "on it @captain-demo", "--label", "status=wip").Data.Message
	r2post := busOK(t, bo, "--as", "judge-demo-1", "post", id(root), "watching @ana/trooper-demo-1")
	r2 := r2post.Data.Message
	r3 := busOK(t, ana, "--as", "captain-demo", "reply", id(r1), "thanks").Data.Message
	if r2post.Data.Next != "mission --as 'judge-demo-1' read "+id(root)+" --after "+id(r2) {
		t.Fatalf("post next = %q", r2post.Data.Next)
	}

	dup := busOK(t, ana, "--as", "captain-demo", "post", "m/demo/plan", "kickoff @trooper-demo-1 @bo/judge-demo-1, see `@nobody`",
		"--label", "kind=ask", "--idempotency-key", "kickoff")
	if !dup.Data.Duplicate || dup.Data.Message.ID != root.ID {
		t.Fatalf("duplicate = %+v", dup.Data)
	}
	conflict := busRun(t, ana, "--as", "captain-demo", "post", "m/demo/plan", "changed", "--idempotency-key", "kickoff")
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
		{hello.ID, "m/demo/plan", 0, 0, "ana/trooper-demo-1", nil, nil},
		{watch.ID, "m/demo/review", 0, 0, "bo/judge-demo-1", nil, nil},
		{root.ID, "m/demo/plan", 0, 0, "ana/captain-demo", map[string]string{"kind": "ask"}, []string{"ana/trooper-demo-1", "bo/judge-demo-1"}},
		{r1.ID, "m/demo/plan", root.ID, root.ID, "ana/trooper-demo-1", map[string]string{"status": "wip"}, []string{"ana/captain-demo"}},
		{r2.ID, "m/demo/plan", root.ID, 0, "bo/judge-demo-1", nil, []string{"ana/trooper-demo-1"}},
		{r3.ID, "m/demo/plan", root.ID, r1.ID, "ana/captain-demo", nil, nil},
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

	sub := busOK(t, bo, "read", "m/demo/")
	check("subtree", sub.Data.Messages, want)
	if sub.Data.Next != "mission read 'm/demo/' --after "+id(r3) {
		t.Fatalf("subtree next = %q", sub.Data.Next)
	}
	if len(busOK(t, bo, "read", "m/dem/").Data.Messages) != 0 {
		t.Fatal("prefix matched a neighbouring path")
	}

	check("thread", busOK(t, bo, "read", id(r2)).Data.Messages, want[2:])
	check("--re", busOK(t, bo, "read", "--re", id(root)).Data.Messages, want[2:])
	check("channel", busOK(t, bo, "read", "m/demo/review").Data.Messages, want[1:2])
	check("--by", busOK(t, bo, "read", "--by", "ana/captain-demo").Data.Messages, []row{want[2], want[5]})
	check("--label k", busOK(t, bo, "read", "--label", "status").Data.Messages, want[3:4])
	check("--label k=v", busOK(t, bo, "read", "--label", "kind=ask").Data.Messages, want[2:3])
	check("--text", busOK(t, bo, "read", "--text", "online").Data.Messages, want[:2])
	check("--before", busOK(t, bo, "read", "--before", id(r1), "--limit", "2").Data.Messages, want[1:3])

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

	unread := func(user string, as string) map[string]int64 {
		got := map[string]int64{}
		for _, c := range busOK(t, user, "--as", as, "channels", "m/demo").Data.Channels {
			got[c.Path] = c.Unread
		}
		return got
	}
	if got := unread(bo, "judge-demo-1"); got["m/demo/plan"] != 4 || got["m/demo/review"] != 0 || len(got) != 2 {
		t.Fatalf("unread before mark = %v (private ops must stay hidden)", got)
	}
	busOK(t, bo, "--as", "judge-demo-1", "read", "m/demo/plan", "--limit", "2", "--mark")
	if got := unread(bo, "judge-demo-1"); got["m/demo/plan"] != 2 || got["m/demo/review"] != 0 {
		t.Fatalf("unread after partial mark = %v", got)
	}
	if got := unread(ana, "captain-demo"); got["m/demo/plan"] != 3 {
		t.Fatalf("another actor's unread = %v", got)
	}
	busOK(t, bo, "--as", "judge-demo-1", "read", "m/demo/", "--mark")
	if got := unread(bo, "judge-demo-1"); got["m/demo/plan"] != 0 || got["m/demo/review"] != 0 {
		t.Fatalf("unread after full mark = %v", got)
	}

	actors := busOK(t, bo, "actors").Data.Actors
	var actorIDs []string
	for _, a := range actors {
		actorIDs = append(actorIDs, a.ID)
	}
	if !slices.Equal(actorIDs, []string{"ana/captain-demo", "ana/trooper-demo-1", "bo/judge-demo-1"}) {
		t.Fatalf("actors = %v", actorIDs)
	}
}

func TestBusUsageErrors(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "trooper-demo-1")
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
		{"whoami", "--state-dir", "/nonexistent"},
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

func TestBusReadMarkNeverMarksUnshown(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "trooper-demo-1")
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
		return chans[0].LastID - chans[0].Unread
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
	busOK(t, "bo", "read", id(root), "--mark")
	if got := unread(); got != 8 {
		t.Fatalf("thread read marked unshown messages: unread %d", got)
	}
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

func TestBusReadLast(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "trooper-demo-1")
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

func TestBusEditAndDelete(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	root := busOK(t, "ana", "post", "general", "first draft").Data.Message
	id := strconv.FormatInt(root.ID, 10)
	reply := busOK(t, "bo", "reply", id, "noted").Data.Message

	edited := busOK(t, "ana", "edit", id, "final text")
	if m := edited.Data.Message; m.Revision != 1 || m.Text != "final text" || m.EditedAt == nil || edited.Data.Next != "mission read "+id {
		t.Fatalf("edit envelope = %+v", edited.Data)
	}
	if env := busRun(t, "ana", "edit", id, "stale", "--if-revision", "0"); env.OK || env.Error.Code != "revision_conflict" {
		t.Fatalf("stale edit = %+v", env)
	}
	if env := busRun(t, "bo", "edit", id, "mine now"); env.OK || env.Error.Code != "forbidden" {
		t.Fatalf("edit by bo = %+v", env)
	}
	if m := busOK(t, "ana", "edit", id, "v2", "--if-revision", "1").Data.Message; m.Revision != 2 {
		t.Fatalf("edit at revision 1 = %+v", m)
	}

	deleted := busOK(t, "ana", "delete", id).Data.Message
	if deleted.DeletedAt == nil || deleted.Text != "" {
		t.Fatalf("delete = %+v", deleted)
	}
	thread := busOK(t, "ana", "read", id).Data.Messages
	if len(thread) != 2 || thread[0].DeletedAt == nil || thread[1].ID != reply.ID || thread[1].Text != "noted" {
		t.Fatalf("thread after delete = %+v", thread)
	}
}

func TestBusReact(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	busOK(t, "ana", "post", "general", "one")
	busOK(t, "ana", "post", "general", "two")
	busOK(t, "ana", "post", "general", "three")
	if m := busOK(t, "bo", "react", "3", ":eyes:").Data.Message; fmt.Sprint(m.Reactions) != "map[eyes:[bo]]" {
		t.Fatalf("react = %+v", m)
	}
	if m := busOK(t, "ana", "read", "3").Data.Messages[0]; fmt.Sprint(m.Reactions) != "map[eyes:[bo]]" {
		t.Fatalf("stored reactions = %v", m.Reactions)
	}
	if m := busOK(t, "bo", "react", "3", "👀", "--remove").Data.Message; len(m.Reactions) != 0 {
		t.Fatalf("react --remove = %+v", m)
	}
	if env := busRun(t, "bo", "react", "3", "not emoji"); env.OK || env.Error.Code != "usage" {
		t.Fatalf("bad emoji = %+v", env)
	}
}

func TestBusTyping(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	busOK(t, "ana", "post", "general", "root")
	busOK(t, "bo", "typing", "general")
	env := busOK(t, "ana", "typing", "general")
	if len(env.Data.Typers) != 2 || env.Data.Typers[0].Actor != "ana" || env.Data.Typers[1].Actor != "bo" || env.Data.Next != "mission read 'general'" {
		t.Fatalf("typing = %+v", env.Data)
	}
	if env := busOK(t, "bo", "typing", "general", "--thread", "1"); len(env.Data.Typers) != 1 || env.Data.Typers[0].Thread != 1 || env.Data.Next != "mission read 1" {
		t.Fatalf("typing --thread = %+v", env.Data)
	}
	busOK(t, "bo", "post", "general", "sent")
	if env := busOK(t, "ana", "typing", "general"); len(env.Data.Typers) != 1 || env.Data.Typers[0].Actor != "ana" {
		t.Fatalf("typers after bo posts = %+v", env.Data.Typers)
	}
	for _, argv := range [][]string{{"typing"}, {"typing", "general", "--thread", "x"}, {"typing", "bad channel!"}, {"typing", "general", "--remove"}} {
		if env := busRun(t, "ana", argv...); env.OK || env.Error.Code != "usage" {
			t.Fatalf("mission %v = %+v", argv, env)
		}
	}
}

func TestBusActorsRegisterMakesACloneMentionable(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "captain-demo")
	if env := busRun(t, "ana", "post", "m/demo", "@captain-demo ping", "--as", ""); env.OK || !strings.Contains(env.Error.Message, "captain-demo") {
		t.Fatalf("unregistered clone mentionable: %+v", env)
	}
	if got := busOK(t, "ana", "actors", "register").Data.Actor; got != "ana/captain-demo" {
		t.Fatalf("registered %q", got)
	}
	if env := busRun(t, "ana", "actors", "register", "extra"); env.OK || env.Error.Code != "usage" {
		t.Fatalf("actors register with an argument: %+v", env)
	}
	m := busOK(t, "ana", "post", "m/demo", "@captain-demo ping", "--as", "").Data.Message
	if !slices.Equal(m.Mentions, []string{"ana/captain-demo"}) {
		t.Fatalf("mentions = %v", m.Mentions)
	}
}

func TestBusLabel(t *testing.T) {
	t.Setenv("MISSION_BUS", filepath.Join(t.TempDir(), "bus.db"))
	t.Setenv("MISSION_ACTOR", "")
	busOK(t, "ana", "post", "general", "ship it", "--label", "kind=ask")
	if m := busOK(t, "bo", "label", "1", "blocked").Data.Message; fmt.Sprint(m.Labels) != "map[blocked: kind:ask]" {
		t.Fatalf("label = %+v", m)
	}
	busOK(t, "ana", "label", "1", "kind=decision")
	if m := busOK(t, "ana", "read", "1").Data.Messages[0]; fmt.Sprint(m.Labels) != "map[blocked: kind:decision]" {
		t.Fatalf("stored labels = %v", m.Labels)
	}
	if m := busOK(t, "bo", "label", "1", "blocked", "--off").Data.Message; fmt.Sprint(m.Labels) != "map[kind:decision]" {
		t.Fatalf("label --off = %+v", m)
	}
	if env := busRun(t, "bo", "label", "1", "mission.step=S01"); env.OK || env.Error.Code != "reserved_label" {
		t.Fatalf("reserved label = %+v", env)
	}
	if env := busRun(t, "bo", "label", "1"); env.OK || env.Error.Code != "usage" {
		t.Fatalf("missing label = %+v", env)
	}
	busOK(t, "bo", "label", "1", "done")
	messages := busOK(t, "ana", "read", "1").Data.Messages
	lines := humanLines(busResponse{"messages": messages, "next": "mission read 1"}, nil)
	if len(lines) != 2 || !strings.Contains(lines[0], "[done kind=decision]: ship it") || lines[1] != "→ mission read 1" {
		t.Fatalf("human read = %q", lines)
	}
}
