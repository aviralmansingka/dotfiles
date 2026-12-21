package holotable

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

type failingEdits struct{ bus.Store }

type failingCreates struct{ bus.Store }

func (failingCreates) CreateChannel(context.Context, string, bool, string) error {
	return errors.New("connection lost")
}

func (failingEdits) Edit(context.Context, string, int64, string, int64) (bus.Message, error) {
	return bus.Message{}, errors.New("connection lost")
}

func TestChannelPostLeavesInsertOnTheNewPost(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "landed", "enter")
	got := last(t, s, bus.ReadFilter{Channel: "m/dotfiles/bus-store"})
	if got.Text != "landed" || m.mode != ModeNormal || m.composer.Focused() || m.composer.Value() != "" {
		t.Fatalf("stored %q, mode %s, focused %v, draft %q", got.Text, m.mode, m.composer.Focused(), m.composer.Value())
	}
	if !strings.Contains(statusRow(m), "NORMAL") {
		t.Fatalf("status row %q", statusRow(m))
	}
	drain(m, m.loadItems(true))
	if m.posted != 0 || m.items[m.mainCur].msg.ID != got.ID {
		t.Fatalf("the new post is not selected: cursor on %d, want %d", m.items[m.mainCur].msg.ID, got.ID)
	}
}

func TestThreadReplyLeavesInsertInTheThread(t *testing.T) {
	t.Parallel()
	s, root, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "r", "on", " ", "it", "enter")
	got := last(t, s, bus.ReadFilter{Thread: root.ID})
	if got.Text != "on it" || m.mode != ModeNormal || m.replying || m.reply.Focused() || m.reply.Value() != "" {
		t.Fatalf("stored %q, mode %s, replying %v, draft %q", got.Text, m.mode, m.replying, m.reply.Value())
	}
	drain(m, m.readThread(true))
	if !m.threadOpen || m.focus != PaneThread || m.thread[m.threadCur].ID != got.ID {
		t.Fatalf("thread %v focus %s: the reply is not selected", m.threadOpen, m.focus)
	}
}

func TestFailedSendStaysInInsertWithTheDraft(t *testing.T) {
	t.Parallel()
	for _, thread := range []bool{false, true} {
		inner, _, _ := composeStore(t)
		m := openBusStore(t, &lossy{Store: inner, lose: 1})
		start, ta := "i", &m.composer
		if thread {
			start, ta = "r", &m.reply
		}
		press(m, start, "keep", " ", "me", "enter")
		if m.mode != ModeInsert || m.replying != thread || !ta.Focused() || ta.Value() != "keep me" || !strings.Contains(frameText(m), "✗ connection lost") {
			t.Fatalf("thread %v: mode %s, focused %v, draft %q", thread, m.mode, ta.Focused(), ta.Value())
		}
	}
}

func TestDraftTypedDuringTheSendKeepsInsert(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "first")
	cmd := m.send()
	press(m, " ", "more")
	drain(m, cmd)
	if m.mode != ModeInsert || m.composer.Value() != "first more" {
		t.Fatalf("mode %s, draft %q", m.mode, m.composer.Value())
	}
}

func TestSendFromAnotherComposerKeepsInsert(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "channel", " ", "post")
	cmd := m.send()
	press(m, "esc", "r", "half")
	drain(m, cmd)
	if last(t, s, bus.ReadFilter{Channel: "m/dotfiles/bus-store"}).Text != "channel post" || m.mode != ModeInsert || !m.replying || m.reply.Value() != "half" {
		t.Fatalf("mode %s, replying %v, reply %q", m.mode, m.replying, m.reply.Value())
	}
}

func TestSavedEditLeavesInsertAndAFailedOneStays(t *testing.T) {
	t.Parallel()
	m, s, mine, _ := reviseFixture(t, 120, 32)
	selectRoot(t, m, mine.ID)
	press(m, "E", " at noon", "enter")
	if stored(t, s, mine.ID).Text != "ship it tonight at noon" || m.mode != ModeNormal || m.editing != nil {
		t.Fatalf("edit: mode %s, editing %v", m.mode, m.editing)
	}

	m, s, mine, _ = reviseFixture(t, 120, 32)
	m.store = failingEdits{s}
	selectRoot(t, m, mine.ID)
	press(m, "E", " never saved", "enter")
	if m.mode != ModeInsert || m.editing == nil || m.composer.Value() != "ship it tonight never saved" {
		t.Fatalf("failed edit: mode %s, editing %v, draft %q", m.mode, m.editing, m.composer.Value())
	}
}

func TestSlashCommandsThatSendLeaveInsert(t *testing.T) {
	pinNow(t, schedNow)
	m, s, _, _ := reviseFixture(t, 120, 32)
	press(m, "i", "/later 30m stand up", "enter")
	if pending(t, s)["stand up"].ID == 0 || m.mode != ModeNormal || m.composer.Value() != "" {
		t.Fatalf("/later: mode %s, draft %q", m.mode, m.composer.Value())
	}

	cs, _, _ := composeStore(t)
	n := openBusStore(t, cs)
	n.store = failingCreates{cs}
	press(n, "i", "/new", " ", "m/dotfiles/fresh", "enter")
	if n.mode != ModeInsert || n.drafts[n.mainKey] == nil || n.drafts[n.mainKey].err == nil || n.composer.Value() != "/new m/dotfiles/fresh" {
		t.Fatalf("failed /new: mode %s, draft %q", n.mode, n.composer.Value())
	}
	n.store = cs
	press(n, "enter")
	if n.view.path != "m/dotfiles/fresh" || n.mode != ModeNormal || n.composer.Focused() {
		t.Fatalf("/new: view %q, mode %s", n.view.path, n.mode)
	}
}

func TestDraftCommandsKeepInsert(t *testing.T) {
	t.Parallel()
	s, _, _ := composeStore(t)
	m := openBusStore(t, s)
	press(m, "i", "/label", " ", "step=S03", "enter")
	if m.mode != ModeInsert || !m.composer.Focused() {
		t.Fatalf("/label: mode %s", m.mode)
	}
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(m, "/attach "+path, "enter")
	if m.mode != ModeInsert || len(m.drafts[m.mainKey].files) != 1 {
		t.Fatalf("/attach: mode %s, flash %q", m.mode, m.flash)
	}
}

func TestPhoneSendLeavesInsert(t *testing.T) {
	m := seeded(t, 50, 30)
	press(m, "i", "From the phone.", "enter")
	if !hasText(t, m.store, "From the phone.") || m.mode != ModeNormal || m.composer.Value() != "" {
		t.Fatalf("enter: mode %s, draft %q", m.mode, m.composer.Value())
	}
	press(m, "i", "Tapped.")
	sx, sy := cellOf(t, m, "➤")
	touch(t, m, tapSteps(sx, sy)...)
	if !hasText(t, m.store, "Tapped.") || m.mode != ModeNormal || m.composer.Value() != "" {
		t.Fatalf("➤: mode %s, draft %q", m.mode, m.composer.Value())
	}
}
