package holotable

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func TestActivityOrderLimitAndCap(t *testing.T) {
	s := tempStore(t)
	for i := 1; i <= 130; i++ {
		post(t, s, bus.PostInput{Channel: []string{"ops", "dev"}[i%2], Author: []string{"aviral/a", "aviral/b", "aviral/c"}[i%3], Text: fmt.Sprintf("message %d", i)})
	}
	m := open(t, s, "aviral", 120, 40)
	press(m, "ga")
	if m.Location() != "activity" || len(m.items) != activityFirst {
		t.Fatalf("ga: %s with %d items", m.Location(), len(m.items))
	}
	ascending := func() {
		t.Helper()
		for i := 1; i < len(m.items); i++ {
			if m.items[i].msg.ID <= m.items[i-1].msg.ID {
				t.Fatalf("not oldest first at %d", i)
			}
		}
	}
	ascending()
	if m.items[0].msg.Text != "message 31" || m.items[99].msg.Text != "message 130" || m.mainCur != 99 {
		t.Fatalf("the newest 100, newest selected: first %q last %q cursor %d", m.items[0].msg.Text, m.items[99].msg.Text, m.mainCur)
	}
	frame := strings.Join(plain(m), "\n")
	if !strings.Contains(frame, "message 130") || strings.Contains(frame, "message 31\n") {
		t.Fatalf("the view is not at the bottom:\n%s", frame)
	}
	// Live: newer messages append, the newest 200 stay, and the view follows
	// the bottom while the newest is selected.
	for i := 131; i <= 280; i++ {
		post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/a", Text: fmt.Sprintf("message %d", i)})
	}
	drain(m, m.loadItems(true))
	ascending()
	if len(m.items) != activityKeep || m.items[len(m.items)-1].msg.Text != "message 280" || m.mainCur != len(m.items)-1 {
		t.Fatalf("after 150 more: %d items, last %q, cursor %d", len(m.items), m.items[len(m.items)-1].msg.Text, m.mainCur)
	}
	if !strings.Contains(strings.Join(plain(m), "\n"), "message 280") {
		t.Fatal("the view did not follow the bottom")
	}
	// Scrolled up, the selection stays put.
	press(m, "kkk")
	held := m.items[m.mainCur].msg.ID
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/b", Text: "message 281"})
	drain(m, m.loadItems(true))
	if m.items[m.mainCur].msg.ID != held || len(m.items) != activityKeep {
		t.Fatalf("selection moved from %d to %d", held, m.items[m.mainCur].msg.ID)
	}
}

func TestActivityGroupingAndWhere(t *testing.T) {
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "m/dotfiles/ops", Author: "aviral/alice", Text: "root one"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/bob", Text: "reply one"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/bob", Text: "reply two"})
	post(t, s, bus.PostInput{Channel: "m/dotfiles/ops", Author: "aviral/bob", Text: "root two"})
	post(t, s, bus.PostInput{Channel: "dev", Author: "aviral/bob", Text: "root three"})
	post(t, s, bus.PostInput{Channel: "dev", Author: "aviral/bob", Text: "root four"})
	m := open(t, s, "aviral", 120, 40)
	press(m, "ga", "gg")
	rows := plain(m)
	frame := strings.Join(rows, "\n")
	headers := 0
	for _, r := range rows {
		if regexp.MustCompile(`(alice|bob)  \d\d:\d\d`).MatchString(r) {
			headers++
		}
	}
	// alice; bob's replies (one group); bob in ops; bob in dev (one group).
	if headers != 4 {
		t.Fatalf("%d headers, want 4:\n%s", headers, frame)
	}
	for _, want := range []string{"AL   alice  ", "in #ops", "BO   bob  ", "replied in #ops", "in #dev", "today ─"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("activity lacks %q:\n%s", want, frame)
		}
	}
	if r := rowOf(t, m, "reply one"); !strings.Contains(rows[slices.Index(rows, r)-1], "replied in #ops") {
		t.Fatalf("the first reply has no header above it:\n%s", frame)
	}
	if r := rowOf(t, m, "reply two"); !strings.Contains(rows[slices.Index(rows, r)-1], "reply one") {
		t.Fatalf("the second reply did not group under the first:\n%s", frame)
	}
	if r := rowOf(t, m, "root two"); !strings.Contains(rows[slices.Index(rows, r)-1], "in #ops") {
		t.Fatalf("a root after replies did not start a group:\n%s", frame)
	}

	// board's continues(): actor, channel, thread, day, and under five minutes.
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.Local)
	a := bus.Message{Author: "x", Channel: "c", CreatedAt: at}
	for _, c := range []struct {
		b    bus.Message
		want bool
	}{
		{bus.Message{Author: "x", Channel: "c", CreatedAt: at.Add(4 * time.Minute)}, true},
		{bus.Message{Author: "x", Channel: "c", CreatedAt: at.Add(5 * time.Minute)}, false},
		{bus.Message{Author: "y", Channel: "c", CreatedAt: at.Add(time.Minute)}, false},
		{bus.Message{Author: "x", Channel: "d", CreatedAt: at.Add(time.Minute)}, false},
		{bus.Message{Author: "x", Channel: "c", Re: 9, CreatedAt: at.Add(time.Minute)}, false},
		{bus.Message{Author: "x", Channel: "c", CreatedAt: at.Add(-time.Minute)}, false},
	} {
		if got := continues(&a, c.b); got != c.want {
			t.Fatalf("continues(%+v) = %v", c.b, got)
		}
	}
	late := bus.Message{Author: "x", Channel: "c", CreatedAt: time.Date(2026, 12, 8, 23, 58, 0, 0, time.Local)}
	if continues(&late, bus.Message{Author: "x", Channel: "c", CreatedAt: late.CreatedAt.Add(3 * time.Minute)}) {
		t.Fatal("a group ran over midnight")
	}
	pinNow(t, at)
	for d, want := range map[time.Time]string{at: "today", at.AddDate(0, 0, -1): "yesterday", at.AddDate(0, -9, 0): "Mar 8, 2026"} {
		if got := boardDay(d); got != want {
			t.Fatalf("boardDay(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestActivityFilters(t *testing.T) {
	m := seeded(t, 120, 40)
	press(m, "ga")
	all := len(m.items)
	check := func(what string, ok func(bus.Message) bool, chip string) {
		t.Helper()
		if len(m.items) == 0 || len(m.items) >= all {
			t.Fatalf("%s: %d of %d items", what, len(m.items), all)
		}
		for _, it := range m.items {
			if !ok(it.msg) {
				t.Fatalf("%s: %q does not match", what, it.msg.Text)
			}
		}
		if !strings.Contains(strings.Join(plain(m), "\n"), chip) {
			t.Fatalf("%s: no chip %q", what, chip)
		}
	}
	press(m, "/", "from:trooper-bus-store-1", "enter")
	check("from", func(msg bus.Message) bool { return msg.Author == "aviral/trooper-bus-store-1" }, "from trooper-bus-store-1 ×")
	press(m, "x", "/", "label:kind=decision", "enter")
	check("label", func(msg bus.Message) bool { return msg.Labels["kind"] == "decision" }, "kind=decision ×")
	press(m, "x", "/", "label:step", "enter")
	check("label key", func(msg bus.Message) bool { return msg.Labels["step"] != "" }, "has step ×")
	press(m, "x", "/", "text:Tape", "enter")
	check("text", func(msg bus.Message) bool { return strings.Contains(msg.Text, "Tape") }, "“Tape” ×")
	press(m, "backspace", "/", "Tape is up", "enter")
	check("bare words", func(msg bus.Message) bool { return strings.Contains(msg.Text, "Tape is up") }, "“Tape is up” ×")
	press(m, "/", "from:judge-bus-store-1", "enter")
	if len(m.activityChips()) != 2 || len(m.items) != 0 || !strings.Contains(strings.Join(plain(m), "\n"), "nothing matches these filters") {
		t.Fatalf("two chips: %v, %d items", m.actChips, len(m.items))
	}
	press(m, "x", "x")
	if len(m.items) != all {
		t.Fatalf("chips removed: %d of %d", len(m.items), all)
	}
	press(m, "/", "label:kind=a|b", "enter")
	if len(m.actChips) != 0 || !strings.Contains(statusRow(m), "activity takes one label value") {
		t.Fatalf("label alternatives: %v %q", m.actChips, statusRow(m))
	}
	press(m, "/", "owner:aviral", "enter")
	if len(m.actChips) != 0 || !strings.Contains(statusRow(m), "filter by from: label: text:") {
		t.Fatalf("a tasks token in activity: %v %q", m.actChips, statusRow(m))
	}
}

func (m *Model) activityChips() []chip { return m.actChips }

func TestActivityOpensThreadsAndChannels(t *testing.T) {
	m := seeded(t, 160, 45)
	press(m, "ga", "G")
	for m.items[m.mainCur].msg.Re == 0 {
		press(m, "k")
	}
	reply := m.items[m.mainCur].msg
	press(m, "enter")
	if !m.threadOpen || m.focus != PaneThread || len(m.thread) < 2 || m.thread[0].ID != reply.Re || m.thread[m.threadCur].ID != reply.ID {
		t.Fatalf("enter on a reply: open %v, thread %d", m.threadOpen, len(m.thread))
	}
	if m.Location() != "activity" {
		t.Fatalf("enter left activity: %s", m.Location())
	}
	// o on the reply goes to its channel with its thread open.
	press(m, "q", "o")
	if m.Location() != "#"+reply.Channel || !m.threadOpen || m.threadID != reply.Re || m.items[m.mainCur].msg.ID != reply.Re {
		t.Fatalf("o on a reply: %s, thread %d, selected %d", m.Location(), m.threadID, m.items[m.mainCur].msg.ID)
	}
	// o on a root goes to its channel with it selected and no thread.
	press(m, "q", "ga", "G")
	for m.items[m.mainCur].msg.Re != 0 {
		press(m, "k")
	}
	root := m.items[m.mainCur].msg
	press(m, "o")
	if m.Location() != "#"+root.Channel || m.threadOpen || m.items[m.mainCur].msg.ID != root.ID {
		t.Fatalf("o on a root: %s, thread open %v", m.Location(), m.threadOpen)
	}
}

// TestActivityDoesNotMarkRead checks that reading activity, threads
// included, leaves every channel's read position and unread count alone.
func TestActivityDoesNotMarkRead(t *testing.T) {
	m := seeded(t, 160, 45)
	ctx := context.Background()
	press(m, "ga")
	before, err := m.store.ReadPositions(ctx, DemoUser)
	if err != nil {
		t.Fatal(err)
	}
	unread := func() map[string]int64 {
		chs, _ := m.store.Channels(ctx, bus.ChannelFilter{Actor: DemoUser})
		out := map[string]int64{}
		for _, c := range chs {
			out[c.Path] = c.Unread
		}
		return out
	}
	counts := unread()
	press(m, "gg", "ctrl+d", "ctrl+d", "G", "enter", "G", "q", "/", "label:step", "enter", "gg", "G")
	m.Update(taskTickMsg{})
	after, _ := m.store.ReadPositions(ctx, DemoUser)
	if len(after) != len(before) {
		t.Fatalf("read positions changed: %v -> %v", before, after)
	}
	for i := range before {
		if before[i].Channel != after[i].Channel || before[i].LastReadID != after[i].LastReadID {
			t.Fatalf("read position moved: %v -> %v", before[i], after[i])
		}
	}
	if got := unread(); fmt.Sprint(got) != fmt.Sprint(counts) {
		t.Fatalf("unread counts changed: %v -> %v", counts, got)
	}
}
