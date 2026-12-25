package holotable

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mission.local/prototype/internal/ports/bus"
)

// pagedStore serves Read for one channel of ids 1..last, newest-first
// pages as the port does for Before with no After; root reports which ids
// are roots. It counts the reads.
type pagedStore struct {
	bus.Store
	last  int64
	root  func(id int64) bool
	reads int
}

func (p *pagedStore) Read(_ context.Context, f bus.ReadFilter) ([]bus.Message, error) {
	p.reads++
	hi := min(f.Before-1, p.last)
	lo := max(1, hi-int64(f.Limit)+1)
	var out []bus.Message
	for id := lo; id <= hi; id++ {
		m := bus.Message{ID: id, Channel: "ops", Author: "ana/judge-x-1"}
		if !p.root(id) {
			m.Re = 1
		}
		out = append(out, m)
	}
	return out, nil
}

func (p *pagedStore) ReadPositions(context.Context, string) ([]bus.ReadPosition, error) {
	return nil, nil
}

// MAJOR 1: a channel whose bounded read finds no root still counts as
// unread, "1+"; one whose read finds roots without reaching the position
// shows "n+"; a channel read through to its position is exact.
func TestCappedChannelCountsAsUnread(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		last   int64
		root   func(int64) bool
		n      int64
		unread int64
		more   bool
		reads  int
	}{
		{"replies past every page", 5000, func(int64) bool { return false }, 0, 1, true, rootReadPages},
		{"a root in the newest page", 5000, func(id int64) bool { return id == 5000 }, 1, 1, true, 1},
		{"a root in the third page", 5000, func(id int64) bool { return id == 4000 }, 1, 1, true, 3},
		{"replies, then the start of the channel", 900, func(int64) bool { return false }, 0, 0, false, 2},
	} {
		ps := &pagedStore{last: c.last, root: c.root}
		chs := []bus.Channel{{Path: "ops", LastID: c.last, Unread: c.last}}
		counts, err := rootUnread(ctx, ps, "aviral", chs, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := counts["ops"]
		if got.n != c.n || got.more != c.more || chs[0].Unread != c.unread || ps.reads != c.reads {
			t.Errorf("%s: n %d more %v unread %d reads %d, want %d %v %d %d", c.name, got.n, got.more, chs[0].Unread, ps.reads, c.n, c.more, c.unread, c.reads)
		}
	}

	// The judge's probe through the real store: 520 replies after the
	// position, then one new root. The channel shows "1+", stays listed in
	// its folded section, and ] reaches it.
	statePath := filepath.Join(t.TempDir(), "holotable.json")
	t.Setenv(StateEnv, statePath)
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	root := post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain-x", Text: "busy thread"})
	for i := range 520 {
		post(t, s, bus.PostInput{Re: root.ID, Author: "aviral/trooper-x-1", Text: fmt.Sprint("r", i)})
	}
	post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain-x", Text: "new root after the flood"})
	if err := s.SetReadPosition(ctx, "aviral", "ops", root.ID); err != nil {
		t.Fatal(err)
	}
	if err := saveActorState(statePath, "aviral", actorState{Folded: []string{channelsSection}}); err != nil {
		t.Fatal(err)
	}
	m := open(t, s, "aviral", 160, 45)
	row, ok := sideLine(m, "# ops")
	if !ok || !strings.HasSuffix(row, " 1+") {
		t.Fatalf("the capped channel's row %q (listed %v)", row, ok)
	}
	press(m, "]")
	if m.Location() != "#ops" {
		t.Fatalf("] went to %s, not the capped channel", m.Location())
	}
}

// MINOR 2: exactly rootReadLimit messages after the position is exact, not
// "more"; one past it is a lower bound.
func TestExactlyALimitIsNotMore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	all := func(int64) bool { return true }
	for _, c := range []struct {
		last int64
		more bool
	}{{rootReadLimit, false}, {rootReadLimit + 1, true}} {
		ps := &pagedStore{last: c.last, root: all}
		counts, err := rootUnread(ctx, ps, "aviral", []bus.Channel{{Path: "ops", LastID: c.last, Unread: c.last}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := counts["ops"]; got.more != c.more || got.n != rootReadLimit {
			t.Errorf("%d messages: n %d more %v, want %d %v", c.last, got.n, got.more, rootReadLimit, c.more)
		}
	}
}

// MINOR 4: with the task card covering the main pane, the card drops its
// left edge under its header box and the sidebar's border stands for it, so
// no list row draws ││.
func TestNoDoubleEdgeBesideTheCard(t *testing.T) {
	m, _, _ := tasksAt(t, 100, 24)
	press(m, "enter")
	if _, mainW, _ := m.columns(); mainW != 0 {
		t.Fatal("setup: the card should cover the main pane")
	}
	sideW, _, _ := m.columns()
	for i, row := range assertFrame(t, m, 100, 24) {
		cells := []rune(row)
		switch {
		case i < m.headH():
			// Two boxes side by side: the sidebar's and the card's header.
			if want := []rune("╭│├│╰")[min(i, 4)]; i < 5 && cells[sideW] != want && cells[sideW] != '│' {
				t.Fatalf("row %d: the card's header box is not at column %d: %q", i, sideW, row)
			}
		case i < m.height-1:
			if cells[sideW-1] != '│' || cells[sideW] == '│' || strings.Contains(row, "││") {
				t.Fatalf("row %d draws ││ or lost the sidebar's border: %q", i, row)
			}
		}
	}
	// Beside the main pane, the thread or card pane has its edge again.
	press(m, "esc")
	if c := []rune(plain(m)[8])[sideW-1]; c != '│' {
		t.Fatalf("the sidebar's border is missing beside the main pane: %q", plain(m)[8])
	}
}

// MINOR 5: ] and [ from the sidebar open the channel with focus in the
// main pane, so it marks and is saved, and j keeps it engaged.
func TestJumpMovesFocusIntoTheChannel(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "holotable.json")
	t.Setenv(StateEnv, statePath)
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: "aviral", Text: "hi"})
	var last bus.Message
	for i := range 3 {
		last = post(t, s, bus.PostInput{Channel: "ops", Author: "aviral/captain-x", Text: fmt.Sprint("ops ", i)})
	}
	m := openIdle(t, s, "aviral", 160, 45)
	if m.focus != PaneSidebar {
		t.Fatal("setup: focus should start in the sidebar")
	}
	press(m, "]")
	if m.Location() != "#ops" || m.focus != PaneMain || !m.engaged {
		t.Fatalf("] left %s with focus %s, engaged %v", m.Location(), m.focus, m.engaged)
	}
	if readPosition(t, s, "aviral", "ops") != last.ID {
		t.Fatal("] did not mark the drawn roots")
	}
	if st, _ := loadActorState(statePath, "aviral"); st.Last != "ops" {
		t.Fatalf("] did not save the channel: %q", st.Last)
	}
	press(m, "k")
	if m.focus != PaneMain || !m.engaged {
		t.Fatal("k after ] turned marking off")
	}
}
