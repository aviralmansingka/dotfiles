package holotable

import (
	"context"
	"slices"
	"strings"
	"testing"

	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

func follow(t *testing.T, m *Model) {
	t.Helper()
	m.live = true
	cmd := m.watch(m.rev)
	m.live = false
	drain(m, cmd)
}

func TestEditAndDeleteRedrawWithoutANewMessage(t *testing.T) {
	ctx := context.Background()
	s := tempStore(t)
	post := func(text string) bus.Message {
		r, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "bo", Text: text})
		if err != nil {
			t.Fatal(err)
		}
		return r.Message
	}
	keep, gone := post("the plan holds"), post("scratch that")
	m := open(t, s, "ana", 80, 24)
	head := m.head
	frame := func() string { return strings.Join(assertFrame(t, m, 80, 24), "\n") }
	if !strings.Contains(frame(), "the plan holds") || strings.Contains(frame(), "(edited)") {
		t.Fatalf("before the edit:\n%s", frame())
	}

	if _, err := s.Edit(ctx, "bo", keep.ID, "the plan changed", bus.AnyRevision); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	if f := frame(); !strings.Contains(f, "the plan changed (edited)") || strings.Contains(f, "the plan holds") {
		t.Fatalf("the edit did not redraw:\n%s", f)
	}

	if _, err := s.Delete(ctx, "bo", gone.ID); err != nil {
		t.Fatal(err)
	}
	follow(t, m)
	if f := frame(); !strings.Contains(f, "message deleted") || strings.Contains(f, "scratch that") {
		t.Fatalf("the delete did not redraw:\n%s", f)
	}
	if m.head != head {
		t.Fatalf("head moved from %d to %d without a post", head, m.head)
	}
}

func TestReactionPillsFitTheFrame(t *testing.T) {
	ctx := context.Background()
	s := tempStore(t)
	r, err := s.Post(ctx, bus.PostInput{Channel: "general", Author: "bo", Text: "ready for review"})
	if err != nil {
		t.Fatal(err)
	}
	for _, react := range []struct{ actor, emoji string }{
		{"ana", "eyes"}, {"bo", "eyes"}, {"bo", "tada"}, {"bo", "white_check_mark"}, {"bo", "thumbs_up"},
		{"bo", "heart"}, {"bo", "smile"}, {"bo", "rocket"}, {"bo", "a_very_long_custom_emoji_name"},
	} {
		if _, err := s.React(ctx, react.actor, r.Message.ID, react.emoji, false); err != nil {
			t.Fatal(err)
		}
	}
	m := open(t, s, "ana", 80, 24, WithGraphics(env("TERM", "xterm-rex"), nil))
	frame := strings.Join(assertFrame(t, m, 80, 24), "\n")
	for _, want := range []string{"👀 2", "🎉 1", "🚀 1", ":a_very_long_custom_emoji_name: 1"} {
		if !strings.Contains(frame, want) {
			t.Fatalf("frame lacks %q:\n%s", want, frame)
		}
	}
	read, err := s.Read(ctx, bus.ReadFilter{Thread: r.Message.ID})
	if err != nil {
		t.Fatal(err)
	}
	row := m.reactionRows(read[0], 80)[0]
	for _, col := range []int{0, lg.Width(row) - 1} {
		if _, ok := m.pillReaction(read[0], row, col); !ok {
			t.Errorf("missed reaction cap at column %d", col)
		}
	}
	if got := m.reactionRows(read[0], 30); len(got) < 2 || slices.ContainsFunc(got, func(row string) bool { return lg.Width(row) > 30 }) {
		t.Fatalf("reactions did not wrap at 30 columns: %q", got)
	}
}
