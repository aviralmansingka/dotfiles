package holotable

import (
	"context"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

// follow runs one turn of the live loop as the binary would: WaitRev answers
// at once, since the change already happened, and the next wait stays off.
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
