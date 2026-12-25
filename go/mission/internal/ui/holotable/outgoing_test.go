package holotable

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"mission.local/prototype/internal/ports/bus"
)

type downStore struct{ bus.Store }

func (downStore) Post(context.Context, bus.PostInput) (bus.PostResult, error) {
	return bus.PostResult{}, errors.New("connection lost")
}

func enter(m *Model) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func TestSentMessageShowsBeforeTheBusAnswers(t *testing.T) {
	t.Parallel()
	for _, thread := range []bool{false, true} {
		s, _, _ := composeStore(t)
		m := openBusStore(t, s)
		start := "i"
		if thread {
			start = "r"
		}
		press(m, start, "quick note")
		cmd := enter(m)
		if f := frameText(m); !strings.Contains(f, "quick note  sending…") || m.mode != ModeNormal || m.composer.Value()+m.reply.Value() != "" {
			t.Fatalf("thread %v: mode %s\n%s", thread, m.mode, f)
		}
		drain(m, cmd)
		if f := frameText(m); strings.Count(f, "quick note") != 1 || strings.Contains(f, "sending…") {
			t.Fatalf("thread %v: after the answer\n%s", thread, f)
		}
		drain(m, tea.Batch(m.loadItems(true), m.readThread(true)))
		if f := frameText(m); strings.Count(f, "quick note") != 1 || len(m.out) != 0 {
			t.Fatalf("thread %v: after the reload, %d outgoing\n%s", thread, len(m.out), f)
		}
	}
}

func TestQuickSendsPostInOrder(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	var cmds []tea.Cmd
	for _, text := range []string{"one", "two", "three"} {
		press(m, "i", text)
		cmds = append(cmds, enter(m))
	}
	slices.Reverse(cmds)
	drain(m, tea.Batch(cmds...))
	msgs, err := s.Read(context.Background(), bus.ReadFilter{Channel: "m/dotfiles/bus-store"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, msg := range msgs[len(msgs)-3:] {
		got = append(got, msg.Text)
	}
	if !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Fatalf("stored %q", got)
	}
}

func TestFailedSendsReturnToTheDraftBeforeWhatWasTyped(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, downStore{s})
	press(m, "i", "one")
	cmd := enter(m)
	press(m, "i", "two")
	enter(m)
	press(m, "i", "three")
	drain(m, cmd)
	if m.composer.Value() != "one\ntwo\nthree" || len(m.out) != 0 || !strings.Contains(frameText(m), "✗ connection lost") {
		t.Fatalf("draft %q, %d outgoing", m.composer.Value(), len(m.out))
	}
}

func TestFailedSendDoesNotTakeTheKeyboardBack(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, downStore{s})
	press(m, "i", "one")
	cmd := enter(m)
	press(m, "k")
	drain(m, cmd)
	if m.mode != ModeNormal || m.composer.Value() != "one" {
		t.Fatalf("mode %s, draft %q", m.mode, m.composer.Value())
	}
}

func TestFailedSendLeavesAnOpenEditAlone(t *testing.T) {
	t.Parallel()
	m, s, mine, _ := reviseFixture(t, 120, 32)
	m.store = downStore{s}
	press(m, "i", "one")
	cmd := enter(m)
	selectRoot(t, m, mine.ID)
	press(m, " E")
	drain(m, cmd)
	if m.editing == nil || m.composer.Value() != mine.Text {
		t.Fatalf("editing %v, composer %q", m.editing, m.composer.Value())
	}
	press(m, "esc")
	if m.composer.Value() != "one" {
		t.Fatalf("draft %q", m.composer.Value())
	}
}

func TestQuitWaitsForTheLastMessage(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "bye")
	cmd := enter(m)
	held := holdQuit(m, tea.QuitMsg{})
	if _, ok := held.(heldQuitMsg); !ok {
		t.Fatalf("quit became %T", held)
	}
	m.Update(held)
	if _, ok := holdQuit(m, tea.QuitMsg{}).(tea.QuitMsg); !ok {
		t.Fatal("a second quit must leave at once")
	}
	if !drain(m, cmd) || last(t, s, bus.ReadFilter{Channel: "m/dotfiles/bus-store"}).Text != "bye" {
		t.Fatal("holotable quits once the message is stored")
	}
	if _, ok := holdQuit(m, tea.QuitMsg{}).(tea.QuitMsg); !ok {
		t.Fatal("nothing is unsent, so quit is not held")
	}
}
