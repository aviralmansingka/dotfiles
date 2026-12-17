package main

import (
	"testing"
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
