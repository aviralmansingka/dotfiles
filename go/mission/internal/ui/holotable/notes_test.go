package holotable

import (
	"context"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

func (w *commsWorld) keep(t *testing.T) (source int64) {
	t.Helper()
	source = w.post(t, bus.PostInput{Channel: bus.CommanderChat("shop"), Author: "aviral", Text: "From now on, show me every change as a recording."})
	for _, in := range []bus.NoteInput{
		{Actor: cody, Project: "shop", Kind: bus.NoteRule, Text: "Show every change as a recording.", Source: source},
		{Actor: "aviral", Project: "docs", Kind: bus.NoteRule, Text: "Write short pages."},
		{Actor: "aviral", Kind: bus.NoteDecision, Text: "Squash every merge."},
	} {
		if _, err := w.store.(bus.Memory).Remember(context.Background(), in); err != nil {
			t.Fatal(err)
		}
	}
	w.post(t, bus.PostInput{Channel: bus.CommanderChat("shop"), Author: cody, Text: "Saved for this project."})
	return source
}

func TestAProjectsChatOpensWhatCodyRemembers(t *testing.T) {
	for _, size := range [][2]int{{160, 45}, {48, 60}} {
		w := commsFixture(t)
		source := w.keep(t)
		m := w.open(t, size[0], size[1])
		if size[0] == 160 {
			wantOn(t, m, "· 2 notes")
		}
		press(m, " ", "n")
		wantOn(t, m, "shop · memory", "Show every change as a recording.", "rule · ", "from message", "Every project", "Squash every merge.", "decision · ", "added by hand")
		if strings.Contains(screenText(m), "Write short pages.") {
			t.Fatalf("%v: another project's note shows:\n%s", size, screenText(m))
		}
		press(m, "enter")
		if msg, ok := m.selectedMsg(); !m.onComms() || !ok || msg.ID != source || m.threadOpen {
			t.Fatalf("%v: enter opened %+v, want message %d in the chat", size, msg, source)
		}
		press(m, " ", "n", "j", " ")
		wantOn(t, m, "Remove it from every project")
		press(m, "x")
		if notes := m.notesFor(m.view.path); len(notes) != 1 || strings.Contains(frameText(m), "Squash every merge.") {
			t.Fatalf("%v: the removed note still shows, %+v:\n%s", size, notes, frameText(m))
		}
		if m.phone() {
			touch(t, m, swipeSteps(10, 20, 15, 150*time.Millisecond)...)
		} else {
			press(m, "esc")
		}
		if !m.onComms() {
			t.Fatalf("%v: going back went to %+v, not back to the chat", size, m.view)
		}
	}
}

func TestNotesHaveTheirButtonsOnAPhone(t *testing.T) {
	w := commsFixture(t)
	source := w.keep(t)
	m := w.open(t, 48, 60)
	press(m, " ", "n")
	if got := buttonsShown(m); got != "Open message* · Chat · More" {
		t.Fatalf("a note from a message has %q:\n%s", got, frameText(m))
	}
	tapText(t, m, "Open message")
	if msg, ok := m.selectedMsg(); !m.onComms() || !ok || msg.ID != source {
		t.Fatalf("the button opened %+v, want message %d", msg, source)
	}
	press(m, " ", "n", "j")
	if got := buttonsShown(m); got != "Chat · More" {
		t.Fatalf("a note added by hand has %q", got)
	}
	tapText(t, m, "Chat")
	if !m.onComms() {
		t.Fatalf("Chat went to %+v", m.view)
	}
}

func TestAnEmptyMemorySaysHowToFillIt(t *testing.T) {
	m := commsFixture(t).open(t, 160, 45)
	press(m, " ", "n")
	wantOn(t, m, "Nothing yet. Tell Cody a rule in the chat")
	press(m, "enter", " ")
	if m.actions != nil {
		t.Fatal("an empty list has a menu")
	}
}

func TestARemovedNoteIsGoneBeforeTheListReloads(t *testing.T) {
	w := commsFixture(t)
	w.keep(t)
	m := w.open(t, 48, 60)
	press(m, " ", "n")
	wantOn(t, m, "Squash every merge.")
	gone := m.notesFor(m.view.path)[1]
	m.Update(noteGoneMsg{note: gone})
	if screen := screenText(m); !strings.Contains(screen, "removed") || strings.Contains(screen, gone.Text) {
		t.Fatalf("the screen says removed and still shows the note:\n%s", screen)
	}
}
