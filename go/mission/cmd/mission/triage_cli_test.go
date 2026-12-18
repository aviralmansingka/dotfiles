package main

import (
	"encoding/json"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func TestBusInboxSnoozeAndDone(t *testing.T) {
	newBus(t)
	busOK(t, "ana", "--as", "trooper-demo-1", "actors", "register")
	one := busOK(t, "ana", "post", "ops", "@trooper-demo-1 one").Data.Message
	two := busOK(t, "ana", "post", "ops", "@trooper-demo-1 two").Data.Message
	three := busOK(t, "ana", "post", "ops", "@trooper-demo-1 three").Data.Message
	ids := func(argv ...string) []int64 {
		t.Helper()
		var out []int64
		for _, e := range streamOK(t, "ana", append([]string{"--as", "trooper-demo-1", "inbox"}, argv...)...).Data.Entries {
			out = append(out, e.Message.ID)
		}
		return out
	}
	if got := streamOK(t, "ana", "--as", "trooper-demo-1", "inbox", "snooze", idStr(one.ID), idStr(two.ID), "--for", "1h"); got.Data.Changed != 2 || got.Data.Next != "mission --as 'trooper-demo-1' inbox --snoozed" {
		t.Fatalf("snooze = %+v", got.Data)
	}
	if got := streamOK(t, "ana", "--as", "trooper-demo-1", "inbox", "done", idStr(three.ID)); got.Data.Changed != 1 {
		t.Fatalf("done = %+v", got.Data)
	}
	if got := ids(); len(got) != 0 {
		t.Fatalf("inbox while put away = %v", got)
	}
	if got := ids("--snoozed"); len(got) != 2 || got[0] != one.ID {
		t.Fatalf("snoozed = %v", got)
	}
	if got := ids("--done"); len(got) != 1 || got[0] != three.ID {
		t.Fatalf("done = %v", got)
	}
	streamOK(t, "ana", "--as", "trooper-demo-1", "inbox", "snooze", idStr(one.ID), "--off")
	streamOK(t, "ana", "--as", "trooper-demo-1", "inbox", "done", idStr(three.ID), "--undo")
	if got := ids(); len(got) != 2 || got[0] != one.ID || got[1] != three.ID {
		t.Fatalf("after --off and --undo = %v", got)
	}
	for _, argv := range [][]string{
		{"inbox", "snooze", idStr(one.ID)},
		{"inbox", "snooze", idStr(one.ID), "--for", "1h", "--off"},
		{"inbox", "snooze", "--for", "1h"},
		{"inbox", "done", "x"},
		{"inbox", "--snoozed", "--done"},
		{"inbox", "done", idStr(one.ID), "--for", "1h"},
	} {
		if env, code := busCode(t, "ana", argv...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}

func TestBusTagsMentionsOnly(t *testing.T) {
	newBus(t)
	busOK(t, "bo", "actors", "register")
	mention := busOK(t, "ana", "post", "ops", "@bo look").Data.Message
	busOK(t, "ana", "reply", idStr(mention.ID), "more detail")
	got := streamOK(t, "bo", "tags", "--reason", "mention").Data.Entries
	if len(got) != 1 || got[0].Message.ID != mention.ID {
		t.Fatalf("tags --reason mention = %+v", got)
	}
	if all := streamOK(t, "bo", "tags").Data.Entries; len(all) != 2 {
		t.Fatalf("tags = %+v", all)
	}
}

func TestBusWatchAndUnwatch(t *testing.T) {
	newBus(t)
	root := busOK(t, "ana", "post", "ops", "deploy plan").Data.Message
	busOK(t, "ana", "--as", "captain-demo", "reply", idStr(root.ID), "copy")
	if env := streamOK(t, "ana", "--as", "judge-demo-1", "watch", idStr(root.ID)); env.Data.Next != "mission --as 'judge-demo-1' watch" {
		t.Fatalf("watch next = %q", env.Data.Next)
	}
	streamOK(t, "ana", "--as", "judge-demo-1", "watch", "ops")
	watches := busWatches(t, "judge-demo-1")
	if len(watches) != 2 || watches[0].Channel != "ops" || watches[1].Thread != root.ID {
		t.Fatalf("watches = %+v", watches)
	}
	if got := busWatches(t, "captain-demo"); len(got) != 0 {
		t.Fatalf("a reply made the captain watch: %+v", got)
	}
	reply := busOK(t, "ana", "reply", idStr(root.ID), "go ahead").Data.Message
	tags := streamOK(t, "ana", "--as", "judge-demo-1", "tags").Data.Entries
	if len(tags) != 1 || tags[0].Message.ID != reply.ID || tags[0].Reason != "thread" {
		t.Fatalf("judge tags = %+v", tags)
	}
	streamOK(t, "ana", "--as", "judge-demo-1", "unwatch", idStr(root.ID))
	if got := busWatches(t, "judge-demo-1"); len(got) != 1 || got[0].Channel != "ops" {
		t.Fatalf("after unwatch = %+v", got)
	}
	for _, argv := range [][]string{{"unwatch"}, {"watch", "a", "b"}, {"watch", "bad channel"}, {"watch", "ops", "--for", "1h"}} {
		if env, code := busCode(t, "ana", argv...); code != 2 || env.Error.Code != "usage" {
			t.Errorf("mission %v: exit %d %+v", argv, code, env)
		}
	}
}

func busWatches(t *testing.T, as string) []bus.FollowTarget {
	t.Helper()
	var env struct {
		Data struct {
			Watches []bus.FollowTarget `json:"watches"`
		} `json:"data"`
	}
	t.Setenv("USER", "ana")
	out := captureStdout(t, func() { execute([]string{"--as", as, "watch"}) })
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return env.Data.Watches
}

func TestBusInboxWaitWakesWhenSnoozeComesDue(t *testing.T) {
	newBus(t)
	busOK(t, "ana", "--as", "trooper-demo-1", "actors", "register")
	one := busOK(t, "ana", "post", "ops", "@trooper-demo-1 one").Data.Message
	streamOK(t, "ana", "--as", "trooper-demo-1", "inbox", "snooze", idStr(one.ID), "--for", "1s")
	start := time.Now()
	got := streamOK(t, "ana", "--as", "trooper-demo-1", "inbox", "--wait", "20s").Data
	if got.TimedOut || len(got.Entries) != 1 || got.Entries[0].Message.ID != one.ID {
		t.Fatalf("inbox --wait after a snooze came due = %+v", got)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("inbox --wait took %s to see a due snooze", took)
	}
}
