package holotable

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type decided struct{ verb, handle, checkpoint, note, actor string }

type fakeCheckpoints struct {
	store bus.Store
	calls []decided
	err   error
}

func (f *fakeCheckpoints) decide(verb, handle, checkpoint, note, actor string) (string, error) {
	f.calls = append(f.calls, decided{verb, handle, checkpoint, note, actor})
	if f.err != nil {
		return "", f.err
	}
	entries, err := f.store.Inbox(context.Background(), bus.InboxQuery{Actor: "aviral"})
	if err != nil {
		return "", err
	}
	for _, en := range entries {
		if _, err := f.store.Done(context.Background(), "aviral", []int64{en.Message.ID}, true); err != nil {
			return "", err
		}
	}
	return checkpoint + " " + verb, nil
}

func (f *fakeCheckpoints) Accept(handle, checkpoint, note, actor string) (string, error) {
	return f.decide("approved", handle, checkpoint, note, actor)
}

func (f *fakeCheckpoints) SendBack(handle, checkpoint, note, actor string) (string, error) {
	return f.decide("sent back", handle, checkpoint, note, actor)
}

func checkpointNotice(t *testing.T, s bus.Store) bus.Message {
	t.Helper()
	if err := s.CreateChannel(context.Background(), "m/sandbox/harness-smoke", false, "aviral"); err != nil {
		t.Fatal(err)
	}
	return post(t, s, bus.PostInput{Channel: "m/sandbox/harness-smoke", Author: "aviral/captain-harness-smoke", Reserved: true,
		Text:     "**C01 needs your review** · sandbox/harness-smoke\nDo notes/hello.md and scripts/count.sh look right?",
		Mentions: []string{"aviral"},
		Labels:   map[string]string{"kind": "checkpoint", "mission.event": "checkpoint-reached", "mission.reason": bus.ReasonCheckpoint, "mission.handle": "sandbox/harness-smoke", "mission.checkpoint": "C01"}})
}

func TestCheckpointKeysApproveFromTheInbox(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	notice := checkpointNotice(t, s)
	fake := &fakeCheckpoints{store: s}
	m := open(t, s, "aviral", 140, 40, WithCheckpoints(fake))
	press(m, "gi")
	if got := itemIDs(m); len(got) != 1 || got[0] != notice.ID {
		t.Fatalf("inbox = %v", got)
	}
	press(m, "A")
	if m.mode != ModeLabel || m.filter.Prompt != "approve C01 " {
		t.Fatalf("A opened %v %q", m.mode, m.filter.Prompt)
	}
	press(m, "enter")
	if len(fake.calls) != 0 || !strings.Contains(m.flash, "needs a note") {
		t.Fatalf("an empty note must decide nothing: %+v %q", fake.calls, m.flash)
	}
	press(m, "A", "Reviewed both files", "enter")
	want := decided{"approved", "sandbox/harness-smoke", "C01", "Reviewed both files", "aviral"}
	if len(fake.calls) != 1 || fake.calls[0] != want {
		t.Fatalf("A called %+v", fake.calls)
	}
	if m.flash != "C01 approved" || m.mode != ModeNormal {
		t.Fatalf("the result must show inline: %q", m.flash)
	}
	if got := itemIDs(m); len(got) != 0 {
		t.Fatalf("the decided checkpoint must leave the inbox: %v", got)
	}
}

func TestCheckpointKeysAskForChangesInTheChannel(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	checkpointNotice(t, s)
	fake := &fakeCheckpoints{store: s}
	m := open(t, s, "aviral", 140, 40, WithCheckpoints(fake))
	openChannel(m, "m/sandbox/harness-smoke")
	press(m, "V")
	if m.mode != ModeLabel || m.filter.Prompt != "changes C01 " {
		t.Fatalf("V opened %v %q", m.mode, m.filter.Prompt)
	}
	press(m, "Print a newline too", "enter")
	want := decided{"sent back", "sandbox/harness-smoke", "C01", "Print a newline too", "aviral"}
	if len(fake.calls) != 1 || fake.calls[0] != want || m.flash != "C01 sent back" {
		t.Fatalf("V called %+v, flash %q", fake.calls, m.flash)
	}
	fake.err = errors.New("review_not_pending: C01 is not pending")
	press(m, "A", "again", "enter")
	if m.flash != fake.err.Error() {
		t.Fatalf("a refused decision must show its error: %q", m.flash)
	}
}

func TestCheckpointKeysRefuseOtherRanksAndOtherPosts(t *testing.T) {
	t.Parallel()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "here"})
	checkpointNotice(t, s)
	fake := &fakeCheckpoints{store: s}
	m := open(t, s, "aviral/captain-harness-smoke", 140, 40, WithCheckpoints(fake))
	openChannel(m, "m/sandbox/harness-smoke")
	press(m, "A")
	if m.mode != ModeNormal || !strings.Contains(m.flash, "only the general may") {
		t.Fatalf("a captain must not approve: %v %q", m.mode, m.flash)
	}
	g := open(t, s, "aviral", 140, 40, WithCheckpoints(fake))
	openChannel(g, "general")
	press(g, "A")
	if g.mode != ModeNormal || !strings.Contains(g.flash, "checkpoint post") || len(fake.calls) != 0 {
		t.Fatalf("A on a chat message must do nothing: %v %q", g.mode, g.flash)
	}
}

func TestCheckpointKeysAreListedInHelp(t *testing.T) {
	for _, act := range []action{actApprove, actSendBack} {
		b := binding(act)
		if b.Group != "Checkpoints" || len(b.Keys()) != 1 {
			t.Fatalf("missing help row for %v: %+v", act, b)
		}
		for _, other := range Keymap {
			if other.action != act && strings.Contains(" "+strings.Join(other.Keys(), " ")+" ", " "+b.Keys()[0]+" ") {
				t.Fatalf("%s is bound twice: %v", b.Keys()[0], other.Help())
			}
		}
	}
}

func openChannel(m *Model, path string) {
	drain(m, m.openView(view{kind: entryChannel, path: path}))
	m.focus = PaneMain
	press(m, "G")
}
