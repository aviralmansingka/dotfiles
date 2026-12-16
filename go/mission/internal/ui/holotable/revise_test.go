package holotable

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func reviseFixture(t *testing.T, w, h int) (*Model, bus.Store, bus.Message, bus.Message) {
	t.Helper()
	s := tempStore(t)
	post := func(author, text string) bus.Message {
		r, err := s.Post(context.Background(), bus.PostInput{Channel: "general", Author: author, Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return r.Message
	}
	mine, theirs := post("ana", "ship it tonight"), post("bo", "ready for review")
	m := open(t, s, "ana", w, h)
	return m, s, mine, theirs
}

func selectRoot(t *testing.T, m *Model, id int64) {
	t.Helper()
	m.focus = PaneMain
	for i, it := range m.items {
		if it.msg.ID == id {
			m.mainCur = i
			m.sync()
			return
		}
	}
	t.Fatalf("message %d is not listed", id)
}

func stored(t *testing.T, s bus.Store, id int64) bus.Message {
	t.Helper()
	got, err := s.Read(context.Background(), bus.ReadFilter{Thread: id})
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range got {
		if msg.ID == id {
			return msg
		}
	}
	t.Fatalf("message %d not stored", id)
	return bus.Message{}
}

func frameText(m *Model) string { return strings.Join(plain(m), "\n") }

func TestEditOwnMessageInTheComposer(t *testing.T) {
	m, s, mine, theirs := reviseFixture(t, 120, 32)
	selectRoot(t, m, mine.ID)
	press(m, "i", "half a draft", "esc", "E")
	if m.mode != ModeInsert || m.composer.Value() != "ship it tonight" || !strings.Contains(frameText(m), fmt.Sprintf("editing message %d", mine.ID)) {
		t.Fatalf("E: mode %v, composer %q\n%s", m.mode, m.composer.Value(), frameText(m))
	}
	press(m, "esc")
	if m.composer.Value() != "half a draft" || m.editing != nil || stored(t, s, mine.ID).Revision != 0 {
		t.Fatalf("esc did not restore the draft: %q", m.composer.Value())
	}
	press(m, "E", " at nine", "enter")
	got := stored(t, s, mine.ID)
	if got.Text != "ship it tonight at nine" || got.Revision != 1 || m.mode != ModeNormal || m.composer.Value() != "half a draft" {
		t.Fatalf("after enter: stored %+v, mode %v, composer %q", got, m.mode, m.composer.Value())
	}
	if f := frameText(m); !strings.Contains(f, "ship it tonight at nine (edited)") {
		t.Fatalf("the edit did not redraw:\n%s", f)
	}

	selectRoot(t, m, theirs.ID)
	press(m, "E")
	if m.mode != ModeNormal || !strings.Contains(statusRow(m), "only bo can edit") {
		t.Fatalf("E on another's message: %s", statusRow(m))
	}
	press(m, "D")
	if m.confirmDel != 0 || !strings.Contains(statusRow(m), "only bo can delete") {
		t.Fatalf("D on another's message: %s", statusRow(m))
	}
}

func TestEditAReplyInTheThreadPane(t *testing.T) {
	m, s, mine, _ := reviseFixture(t, 120, 32)
	r, err := s.Post(context.Background(), bus.PostInput{Re: mine.ID, Author: "ana", Text: "first reply"})
	if err != nil {
		t.Fatal(err)
	}
	selectRoot(t, m, mine.ID)
	press(m, "enter")
	follow(t, m)
	m.focus = PaneThread
	for i, msg := range m.thread {
		if msg.ID == r.Message.ID {
			m.threadCur = i
		}
	}
	press(m, "E")
	if !m.replying || m.reply.Value() != "first reply" {
		t.Fatalf("E in the thread: replying %v, reply %q", m.replying, m.reply.Value())
	}
	press(m, ", amended", "enter")
	if got := stored(t, s, r.Message.ID); got.Text != "first reply, amended" || m.reply.Value() != "" {
		t.Fatalf("thread edit: %+v, reply %q", got, m.reply.Value())
	}
}

func TestDeleteAsksFirst(t *testing.T) {
	m, s, mine, _ := reviseFixture(t, 120, 32)
	selectRoot(t, m, mine.ID)
	press(m, "D")
	if !strings.Contains(statusRow(m), fmt.Sprintf("delete message %d? y/n", mine.ID)) {
		t.Fatalf("D: %s", statusRow(m))
	}
	press(m, "n")
	if stored(t, s, mine.ID).DeletedAt != nil || !strings.Contains(statusRow(m), "kept") {
		t.Fatalf("n deleted: %s", statusRow(m))
	}
	press(m, "D", "y")
	if stored(t, s, mine.ID).DeletedAt == nil || !strings.Contains(frameText(m), "message deleted") {
		t.Fatalf("y did not delete:\n%s", frameText(m))
	}
}

func TestReactPickerTogglesAReaction(t *testing.T) {
	m, s, _, theirs := reviseFixture(t, 120, 32)
	selectRoot(t, m, theirs.ID)
	press(m, "+")
	if row := statusRow(m); !strings.Contains(row, "react:") || !strings.Contains(row, "1 👍") || !strings.Contains(row, "6 😄") {
		t.Fatalf("+ shows no picker: %s", row)
	}
	press(m, "3")
	if got := stored(t, s, theirs.ID).Reactions; fmt.Sprint(got) != "map[eyes:[ana]]" || m.reacting != nil {
		t.Fatalf("3 reacted %v", got)
	}
	press(m, "+", "l", "enter")
	if got := stored(t, s, theirs.ID).Reactions; fmt.Sprint(got) != "map[eyes:[ana] heart:[ana]]" {
		t.Fatalf("l enter reacted %v", got)
	}
	press(m, "+", "3")
	if got := stored(t, s, theirs.ID).Reactions; fmt.Sprint(got) != "map[heart:[ana]]" {
		t.Fatalf("3 again did not remove: %v", got)
	}
	press(m, "+", "esc")
	if m.reacting != nil || strings.Contains(statusRow(m), "react:") {
		t.Fatal("esc left the picker open")
	}
}

func TestClickOnAReactionPillTogglesIt(t *testing.T) {
	m, s, _, theirs := reviseFixture(t, 120, 32)
	if _, err := s.React(context.Background(), "bo", theirs.ID, "tada", false); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	clickOn(t, m, "🎉 1")
	if got := stored(t, s, theirs.ID).Reactions["tada"]; !slices.Equal(got, []string{"bo", "ana"}) {
		t.Fatalf("click added %v", got)
	}
	clickOn(t, m, "🎉 2")
	if got := stored(t, s, theirs.ID).Reactions["tada"]; !slices.Equal(got, []string{"bo"}) {
		t.Fatalf("second click left %v", got)
	}
}

func TestActionSheetEditsAndDeletesOwnMessages(t *testing.T) {
	m, _, mine, theirs := reviseFixture(t, 50, 30)
	labels := func() []string {
		var out []string
		for _, it := range m.actions.items {
			out = append(out, it.label)
		}
		return out
	}
	selectRoot(t, m, theirs.ID)
	m.openActions()
	if slices.Contains(labels(), "Edit") || slices.Contains(labels(), "Delete") {
		t.Fatalf("another's message offers %v", labels())
	}
	selectRoot(t, m, mine.ID)
	m.openActions()
	if !slices.Contains(labels(), "Edit") || !slices.Contains(labels(), "Delete") {
		t.Fatalf("own message offers %v", labels())
	}
	for _, it := range m.actions.items {
		if it.label == "Delete" {
			drain(m, it.act())
		}
	}
	if m.confirmDel != mine.ID {
		t.Fatalf("sheet Delete did not ask: %d", m.confirmDel)
	}
}

func TestTypingShowsAndExpires(t *testing.T) {
	m, s, mine, _ := reviseFixture(t, 120, 32)
	ctx := context.Background()
	at := time.Now()
	pinNow(t, at)
	if err := s.Typing(ctx, "bo", "general", 0); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	if f := frameText(m); !strings.Contains(f, "bo is typing…") {
		t.Fatalf("no typing row:\n%s", f)
	}
	if err := s.Typing(ctx, "cy/pi", "general", mine.ID); err != nil {
		t.Fatal(err)
	}
	selectRoot(t, m, mine.ID)
	press(m, "enter")
	follow(t, m)
	if f := frameText(m); !strings.Contains(f, "bo is typing…") || !strings.Contains(f, "pi is typing…") {
		t.Fatalf("thread typing row missing:\n%s", f)
	}
	pinNow(t, at.Add(bus.TypingTTL+time.Second))
	mouse(m, typersTickMsg{})
	if f := frameText(m); strings.Contains(f, "is typing") {
		t.Fatalf("typing did not expire:\n%s", f)
	}
}

func TestComposerSendsTypingThrottled(t *testing.T) {
	m, s, _, _ := reviseFixture(t, 120, 32)
	ctx := context.Background()
	at := time.Now()
	pinNow(t, at)
	typers := func() []bus.Typer {
		got, err := s.Typers(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	rev := func() int64 { r, _ := s.Rev(ctx); return r }
	press(m, "i", "h")
	if got := typers(); len(got) != 1 || got[0].Actor != "ana" || got[0].Channel != "general" || got[0].Thread != 0 {
		t.Fatalf("typers = %+v", got)
	}
	before := rev()
	press(m, "ello")
	if rev() != before {
		t.Fatal("typing was sent again within two seconds")
	}
	pinNow(t, at.Add(typingEvery))
	press(m, "!")
	if rev() == before {
		t.Fatal("typing was not refreshed after two seconds")
	}
	press(m, "enter")
	if got := typers(); len(got) != 0 {
		t.Fatalf("typers after send = %+v", got)
	}
}
