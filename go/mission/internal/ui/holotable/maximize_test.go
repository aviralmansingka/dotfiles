package holotable

import (
	"strings"
	"testing"
)

func TestMTogglesAMaximizedThread(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{160, 45}, {72, 30}} {
		w, h := size[0], size[1]
		m := longThread(t, w, h, 5)
		normal := strings.Join(assertFrame(t, m, w, h), "\n")
		if !strings.Contains(normal, "pinned root message") || !strings.Contains(normal, "Today") {
			t.Fatalf("%dx%d: setup frame:\n%s", w, h, normal)
		}
		sideW, mainW, threadW := m.columns()

		press(m, "m")
		maxed := strings.Join(assertFrame(t, m, w, h), "\n")
		if s, mw, tw := m.columns(); !m.threadMax || s != 0 || mw != 0 || tw != w || m.focus != PaneThread {
			t.Fatalf("%dx%d: m left columns %d/%d/%d, max %v, focus %s", w, h, s, mw, tw, m.threadMax, m.focus)
		}
		if strings.Contains(maxed, "Channels") || strings.Contains(maxed, "5 replies  Last reply") || !strings.Contains(maxed, "reply number 05") {
			t.Fatalf("%dx%d: the thread does not take the screen:\n%s", w, h, maxed)
		}
		if w >= 100 && !strings.Contains(maxed, "m restore · q close") {
			t.Fatalf("%dx%d: the thread title lacks the restore hint:\n%s", w, h, maxed)
		}

		press(m, "m")
		if s, mw, tw := m.columns(); m.threadMax || s != sideW || mw != mainW || tw != threadW {
			t.Fatalf("%dx%d: m again left columns %d/%d/%d, want %d/%d/%d", w, h, s, mw, tw, sideW, mainW, threadW)
		}
		if again := strings.Join(assertFrame(t, m, w, h), "\n"); again != normal {
			t.Fatalf("%dx%d: restoring changed the frame:\n%s\nwant:\n%s", w, h, again, normal)
		}
	}
}

func TestMTypesInTheComposerAndClosingTheThreadRestores(t *testing.T) {
	t.Parallel()
	m := longThread(t, 160, 45, 3)
	press(m, "m", "i", "m", "m")
	if !m.threadMax || m.reply.Value() != "mm" {
		t.Fatalf("typing m in the reply composer: max %v, draft %q", m.threadMax, m.reply.Value())
	}
	press(m, "esc", "q")
	if m.threadOpen || m.threadMax {
		t.Fatalf("q left the thread open %v, maximized %v", m.threadOpen, m.threadMax)
	}
	press(m, "enter")
	if !m.threadOpen || m.threadMax {
		t.Fatalf("the next thread opened maximized: open %v, max %v", m.threadOpen, m.threadMax)
	}
	if side, _, _ := m.columns(); side == 0 {
		t.Fatal("the sidebar stayed hidden")
	}
}

func TestMIsANoOpOnAPhoneWhereTheThreadIsASheet(t *testing.T) {
	t.Parallel()
	m := longThread(t, 50, 30, 5)
	if !m.sheet() {
		t.Fatal("a 50-column thread is not a sheet")
	}
	before := strings.Join(assertFrame(t, m, 50, 30), "\n")
	press(m, "m")
	if after := strings.Join(assertFrame(t, m, 50, 30), "\n"); m.threadMax || after != before {
		t.Fatalf("m changed the phone sheet:\n%s", after)
	}
}
