package holotable

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var (
	sgrs = regexp.MustCompile(`\x1b\[[0-9;]*m`)
)

func drawnStyles(s string) []string {
	var out []string
	at := sgrs.FindAllStringIndex(s, -1)
	for j, loc := range at {
		next := len(s)
		if j+1 < len(at) {
			next = at[j+1][0]
		}
		if sgr := s[loc[0]:loc[1]]; next > loc[1] && !slices.Contains(out, sgr) {
			out = append(out, sgr)
		}
	}
	return out
}

func TestPhoneDrawerFrame(t *testing.T) {
	for _, c := range []struct{ w, h, drawer int }{{40, 20, 34}, {50, 30, 40}} {
		m := seeded(t, c.w, c.h)
		press(m, "ctrl+b")
		frame := assertFrame(t, m, c.w, c.h)
		if m.sidePaneW() != c.drawer || m.drawerShown() != c.drawer {
			t.Fatalf("%dx%d: drawer %d/%d columns, want %d", c.w, c.h, m.sidePaneW(), m.drawerShown(), c.drawer)
		}
		for i, row := range frame {
			if edge := ansi.Cut(row, c.drawer-1, c.drawer); !strings.Contains("╮│┤╯", edge) || edge == "" {
				t.Fatalf("%dx%d: row %d does not end the drawer at column %d: %q", c.w, c.h, i, c.drawer, row)
			}
			if strings.ContainsAny(ansi.Cut(row, c.drawer, c.w), "│─╭╮╰╯├┤▐▌"+pillCapLeft+pillCapRight) {
				t.Fatalf("%dx%d: a box fragment in the scrim of row %d: %q", c.w, c.h, i, row)
			}
		}
		faint := fgParams(m.pal.faint) + "m"
		for i, row := range strings.Split(m.Render(), "\n") {
			scrim := ansi.Cut(row, c.drawer, c.w)
			if style := drawnStyles(scrim); len(style) != 1 || style[0] != "\x1b["+faint {
				t.Fatalf("%dx%d: scrim row %d is drawn in %q: %q", c.w, c.h, i, style, scrim)
			}
			if lg.Width(scrim) != c.w-c.drawer {
				t.Fatalf("%dx%d: scrim row %d is not one complete faint line without a background: %q", c.w, c.h, i, scrim)
			}
		}
		segs := frame[m.segRowY()]
		for _, want := range []string{"Inbox", "Tasks"} {
			if !strings.Contains(segs, want) {
				t.Fatalf("%dx%d: the segment row lacks %s: %q", c.w, c.h, want, segs)
			}
		}
		if !strings.Contains(strings.Split(m.Render(), "\n")[m.segRowY()], tagEndLeft) {
			t.Fatalf("%dx%d: no segment is highlighted", c.w, c.h)
		}
		if !strings.Contains(frame[2], "AVI") || !strings.Contains(frame[2], "aviral") {
			t.Fatalf("%dx%d: the profile row is missing: %q", c.w, c.h, frame[2])
		}
		if all := strings.Join(frame, "\n"); !strings.Contains(all, "▾ dotfiles") || strings.Contains(all, "@ Inbox") {
			t.Fatalf("%dx%d: the drawer does not list the repo sections alone:\n%s", c.w, c.h, all)
		}
	}
	m := seeded(t, 50, 30)
	press(m, "ctrl+b")
	if segs := plain(m)[m.segRowY()]; !strings.Contains(segs, "Channels") || !strings.Contains(segs, "Threads") {
		t.Fatalf("50 columns cut the segment labels: %q", segs)
	}
}

func TestPhoneDrawerTaps(t *testing.T) {
	m := seeded(t, 40, 20)
	press(m, "ctrl+b")
	clickAt(m, 38, 10)
	if m.focus != PaneMain || m.motion.drawer.pos != 0 || m.view.path != "general" {
		t.Fatalf("a tap on the scrim: focus %v, drawer %v, view %v", m.focus, m.motion.drawer.pos, m.view)
	}

	press(m, "ctrl+b")
	x, y := cellOf(t, m, "Inbox")
	clickAt(m, x, y)
	if m.view.kind != entryInbox || m.motion.drawer.pos != 0 || m.focus != PaneMain {
		t.Fatalf("a tap on Inbox: view %v, drawer %v", m.view, m.motion.drawer.pos)
	}
	press(m, "ctrl+b")
	if m.seg != segInbox {
		t.Fatalf("the drawer opened over the inbox on segment %d", m.seg)
	}
	clickAt(m, 2, m.segRowY())
	if m.seg != segChannels || m.focus != PaneSidebar || m.view.kind != entryInbox {
		t.Fatalf("a tap on Channels: segment %d, focus %v, view %v", m.seg, m.focus, m.view)
	}
	clickAt(m, m.drawerW()-2, m.segRowY())
	if m.view.kind != entryTasks || m.motion.drawer.pos != 0 {
		t.Fatalf("a tap on Tasks: view %v, drawer %v", m.view, m.motion.drawer.pos)
	}

	press(m, "ctrl+b")
	_, y = cellOf(t, m, "# bus-store")
	clickAt(m, m.drawerW()-1, y)
	if m.view.path != "m/dotfiles/bus-store" || m.motion.drawer.pos != 0 || m.focus != PaneMain {
		t.Fatalf("a tap at the right edge of a channel row: view %v, drawer %v", m.view, m.motion.drawer.pos)
	}

	press(m, "ctrl+b")
	clickAt(m, 0, 2)
	if m.mode != ModeJump || m.jump == nil || !m.jump.profile || m.motion.drawer.pos != 0 {
		t.Fatalf("a tap on the profile row: mode %v, drawer %v", m.mode, m.motion.drawer.pos)
	}
}

func TestPhoneDrawerSegmentKeys(t *testing.T) {
	m := seeded(t, 50, 30)
	press(m, "ctrl+b", "l")
	if m.view.kind != entryInbox || m.focus != PaneMain {
		t.Fatalf("l in the drawer: view %v, focus %v", m.view, m.focus)
	}
	press(m, "ctrl+b", "h")
	if m.seg != segChannels || m.focus != PaneSidebar {
		t.Fatalf("h in the drawer: segment %d, focus %v", m.seg, m.focus)
	}
	press(m, "3")
	if m.view.kind != entryThreads || m.focus != PaneMain {
		t.Fatalf("3 in the drawer: view %v", m.view)
	}
	press(m, "ctrl+b", "4")
	if m.view.kind != entryTasks {
		t.Fatalf("4 in the drawer: view %v", m.view)
	}
	press(m, "ctrl+b", "1")
	if m.seg != segChannels || m.focus != PaneSidebar || m.view.kind != entryTasks {
		t.Fatalf("1 in the drawer: segment %d, focus %v", m.seg, m.focus)
	}
}
