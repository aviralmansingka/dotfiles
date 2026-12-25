package holotable

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

type briefMissions struct {
	*DemoMissions
	defined []string
	err     error
}

func (b *briefMissions) Brief(context.Context, string) ([]byte, error) { return []byte("old"), nil }

func (b *briefMissions) Define(_ context.Context, handle string, base, brief []byte) error {
	b.defined = append(b.defined, handle+" "+string(base)+" -> "+string(brief))
	return b.err
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func lifeModel(t *testing.T, src MissionSource, handle string) (*Model, *fakeTaskRunner) {
	t.Helper()
	m, r := missionsModel(t, 160, 45, src), &fakeTaskRunner{}
	m.taskRunner = r
	m.msn.sel = handle
	return m, r
}

func TestMissionKeysRunTheirCommands(t *testing.T) {
	src := NewDemoMissions(time.Now())
	allow := func(handle, status string, lane MissionLane, actions ...mission.Action) {
		must(t, src.thread(handle, func(c *MissionCard) error {
			c.Status, c.Lane, c.Allows = status, lane, actions
			return nil
		}))
	}
	allow("dotfiles/rex-tabs", "stopped", LaneReady, "resume", "cancel")
	allow("dotfiles/bus-cutover", "failed", LaneCall, "reopen")
	for _, c := range []struct {
		handle string
		open   bool
		keys   []string
		want   string
	}{
		{"dotfiles/missions-view", false, []string{"s", "enter"}, "start dotfiles/missions-view"},
		{"dotfiles/missions-view", false, []string{"s"}, ""},
		{"dotfiles/missions-view", false, []string{"s", "esc"}, ""},
		{"dotfiles/missions-view", false, []string{"s", "n", "o", "enter"}, ""},
		{"dotfiles/tracker-sync", false, []string{" S", "enter"}, "stop dotfiles/tracker-sync"},
		{"dotfiles/tracker-sync", true, []string{" S", "n", "o", "enter"}, "stop dotfiles/tracker-sync --note no"},
		{"dotfiles/tracker-sync", false, []string{" R"}, ""},
		{"dotfiles/tracker-sync", true, []string{" r", "n", "o", "enter"}, "retry dotfiles/tracker-sync S03 --note no"},
		{"dotfiles/tracker-sync", true, []string{" r", "enter"}, ""},
		{"dotfiles/tracker-sync", true, []string{"s", "n", "o", "enter"}, "retry dotfiles/tracker-sync S03 --note no"},
		{"dotfiles/tracker-sync", false, []string{"s"}, ""},
		{"dotfiles/rex-tabs", false, []string{"s"}, "resume dotfiles/rex-tabs"},
		{"dotfiles/bus-cutover", true, []string{"s", "enter"}, "reopen dotfiles/bus-cutover"},
		{"dotfiles/rex-tabs", true, []string{" u"}, "resume dotfiles/rex-tabs"},
		{"dotfiles/bus-cutover", true, []string{" R", "enter"}, "reopen dotfiles/bus-cutover"},
		{"dotfiles/bus-cutover", true, []string{" X"}, ""},
		{"dotfiles/tracker-sync", false, []string{" X", "enter"}, ""},
		{"dotfiles/tracker-sync", false, []string{" X", "n", "o", "enter"}, "cancel dotfiles/tracker-sync --note no"},
	} {
		m, r := lifeModel(t, src, c.handle)
		if c.open {
			press(m, "enter")
		}
		press(m, c.keys...)
		if c.want != "" {
			c.want = "aviral: " + c.want
		}
		if got := strings.Join(r.calls, "\n"); got != c.want {
			t.Errorf("%s %v ran %q, want %q", c.handle, c.keys, got, c.want)
		}
		if m.msn.busy {
			t.Errorf("%s %v left the page busy", c.handle, c.keys)
		}
	}
}

func TestAFinishedMissionKeepsItsBrief(t *testing.T) {
	m, _ := lifeModel(t, NewDemoMissions(time.Now()), "dotfiles/bus-cutover")
	press(m, "d", "enter", " ")
	for _, it := range m.actions.items {
		if it.key == "D" {
			t.Fatal("a finished mission offers its brief")
		}
	}
}

func TestFailedMissionNeedsACallButKeepsItsBriefClosed(t *testing.T) {
	src := NewDemoMissions(time.Now())
	src.cards = []MissionCard{{Handle: "dotfiles/broken", Repo: "dotfiles", Title: "Broken", Status: "failed", Lane: LaneCall, Allows: []mission.Action{"reopen"}}}
	m := missionsModel(t, 160, 45, src)
	seesAll(t, m, "YOUR CALL 1", "✗ failed", "s reopen")
	if strings.Contains(screenText(m), "D brief") || m.callCount() != 1 {
		t.Fatalf("failed mission on board:\n%s", screenText(m))
	}
	press(m, " D")
	if m.actions == nil || m.msn.busy {
		t.Fatal("a failed mission opens its brief")
	}
}

func TestAMissionKeyThatFailsSaysWhy(t *testing.T) {
	m, r := lifeModel(t, NewDemoMissions(time.Now()), "dotfiles/missions-view")
	r.err = errors.New("dotfiles/missions-view runs on homelab,\nnot mac")
	press(m, "enter", "s", "enter")
	seesAll(t, m, "runs on homelab, not mac")
}

func TestOnlyTheGeneralMovesAMission(t *testing.T) {
	m, r := lifeModel(t, NewDemoMissions(time.Now()), "dotfiles/tracker-sync")
	m.actor = "aviral/commander"
	press(m, "enter")
	press(m, " ")
	if menu := screenText(m); strings.Contains(menu, "S Stop") || !strings.Contains(menu, "r Retry S03") {
		t.Fatalf("the commander's menu:\n%s", menu)
	}
	press(m, "S", "X")
	if len(r.calls) != 0 {
		t.Fatalf("ran %q", r.calls)
	}
}

func TestABriefIsEditedDefinedAndKeptWhenRefused(t *testing.T) {
	src := &briefMissions{DemoMissions: NewDemoMissions(time.Now()), err: errors.New("title is empty")}
	m, _ := lifeModel(t, src, "dotfiles/missions-view")
	path := filepath.Join(t.TempDir(), "brief.md")
	must(t, os.WriteFile(path, []byte("new"), 0o600))
	edit := func(brief string) {
		t.Helper()
		ready := briefReadyMsg{handle: "dotfiles/missions-view", path: path, base: []byte("old")}
		if cmd := m.applyBrief(briefEditedMsg{briefReadyMsg: ready, brief: []byte(brief)}); cmd != nil {
			m.Update(cmd())
		}
	}
	edit("new")
	if m.msn.drafts["dotfiles/missions-view"] != path || !strings.Contains(m.flash, "draft kept") {
		t.Fatalf("a refused brief was lost: %q, %q", m.msn.drafts, m.flash)
	}
	ready, ok := m.openBrief("dotfiles/missions-view")().(briefReadyMsg)
	if !ok || ready.path != path {
		t.Fatalf("D opened %+v, not the draft", ready)
	}
	src.err = nil
	edit("newer")
	if !slices.Equal(src.defined, []string{"dotfiles/missions-view old -> new", "dotfiles/missions-view old -> newer"}) || len(m.msn.drafts) != 0 {
		t.Fatalf("defined %q, drafts %q", src.defined, m.msn.drafts)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the draft is still there: %v", err)
	}
	edit("old")
	if len(src.defined) != 2 || !strings.Contains(m.flash, "nothing changed") {
		t.Fatalf("an unchanged brief was defined: %q, %q", src.defined, m.flash)
	}
}
