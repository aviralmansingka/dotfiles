package holotable

import (
	"strings"
	"testing"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func searchFixture(t *testing.T, w, h int) (*Model, bus.Message, bus.Message) {
	t.Helper()
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "lunch at noon?"})
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "other", Text: "Deploying the café build tonight"})
	reply := post(t, s, bus.PostInput{Re: root.ID, Author: "other", Text: "the deploy log is green"})
	post(t, s, bus.PostInput{Re: root.ID, Author: "aviral", Text: "thanks"})
	return open(t, s, "aviral", w, h), root, reply
}

func TestSearchSheetJumpsToTheMessageInItsThread(t *testing.T) {
	t.Parallel()
	m, root, reply := searchFixture(t, 120, 35)
	press(m, "ctrl+f")
	if m.mode != ModeJump || m.jump == nil || !m.jump.search || !strings.Contains(m.filter.Placeholder, "in:#channel") {
		t.Fatalf("ctrl+f opened %v %+v", m.mode, m.jump)
	}
	press(m, "deplo")
	if len(m.jump.shown) != 2 || m.jump.shown[0].msg.ID != reply.ID || m.jump.shown[1].msg.ID != root.ID {
		t.Fatalf("hits = %+v", m.jump.shown)
	}
	rows := m.jumpRows()
	mark := lg.NewStyle().Foreground(m.pal.pillText).Background(m.pal.accent).Bold(true)
	if !strings.Contains(rows[0], mark.Render("deploy")) || !strings.Contains(ansi.Strip(rows[1]), "#ops other") {
		t.Fatalf("rows = %q", rows)
	}
	if f := frameText(m); !strings.Contains(f, "the deploy log is green") || !strings.Contains(f, "⌕ deplo") {
		t.Fatalf("frame:\n%s", f)
	}
	press(m, "enter")
	if m.mode != ModeNormal || m.view != (view{kind: entryChannel, path: "ops"}) || !m.threadOpen || m.threadID != root.ID ||
		m.thread[m.threadCur].ID != reply.ID || m.focus != PaneThread {
		t.Fatalf("enter went to %s, thread %d, selected %d", m.Location(), m.threadID, m.thread[m.threadCur].ID)
	}

	press(m, "ctrl+f", "cafe", "enter")
	if m.thread[m.threadCur].ID != root.ID {
		t.Fatalf("a hit in the open channel selected %d", m.thread[m.threadCur].ID)
	}
	press(m, "ctrl+f", "nothing-like-it")
	if rows := m.jumpRows(); len(rows) != 1 || !strings.Contains(rows[0], "no messages match") {
		t.Fatalf("no-match rows = %q", rows)
	}
	press(m, "esc", "esc")
	press(m, "/", "tonight", "enter")
	if m.mode != ModeJump || !m.jump.search || len(m.jump.shown) != 1 || m.jump.shown[0].msg.ID != root.ID {
		t.Fatalf("/ words did not search: %v %+v", m.mode, m.jump)
	}
	press(m, "esc")
	if m.mode != ModeNormal || m.jump != nil || len(m.msgChips) != 0 {
		t.Fatal("esc did not close the search")
	}
}

func TestSearchFromThePhoneHeader(t *testing.T) {
	t.Parallel()
	m, root, _ := searchFixture(t, 44, 32)
	if row := plain(m)[1]; !strings.Contains(row, "⌕") {
		t.Fatalf("no search glyph in the header: %q", row)
	}
	touch(t, m, tapSteps(m.width-3, 1)...)
	if m.mode != ModeJump || !m.jump.search {
		t.Fatalf("a tap on ⌕ opened %v", m.mode)
	}
	press(m, "in:#ops from:@other cafe")
	if len(m.jump.shown) != 1 || m.jump.shown[0].msg.ID != root.ID {
		t.Fatalf("phone hits = %+v", m.jump.shown)
	}
	assertFrame(t, m, 44, 32)
	press(m, "enter")
	if m.view.path != "ops" || !m.threadOpen || m.threadID != root.ID {
		t.Fatalf("phone pick went to %s", m.Location())
	}
	assertFrame(t, m, 44, 32)
}

func TestSearchJumpHighlightsTheMatchUntilTheSelectionMoves(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{120, 35}, {50, 30}} {
		m, root, _ := searchFixture(t, size[0], size[1])
		mark := lg.NewStyle().Foreground(m.pal.pillText).Background(m.pal.accent).Bold(true)
		marked := func(word string) bool { return strings.Contains(m.Render(), mark.Render(word)) }
		press(m, "ctrl+f", "deplo", "enter")
		if !m.threadOpen || !marked("deploy") || marked("Deploying") {
			t.Fatalf("%v: the jumped-to reply does not mark deploy:\n%s", size, frameText(m))
		}
		press(m, "k")
		if marked("deploy") {
			t.Fatalf("%v: the mark stayed after the selection moved", size)
		}
		press(m, "j")
		if marked("deploy") {
			t.Fatalf("%v: the mark came back with the selection", size)
		}

		press(m, "ctrl+f", "cafe", "enter")
		if m.thread[m.threadCur].ID != root.ID || !marked("café") {
			t.Fatalf("%v: the jumped-to root does not mark café:\n%s", size, frameText(m))
		}
		press(m, "esc")
		if marked("café") {
			t.Fatalf("%v: esc did not clear the mark", size)
		}
	}
}
