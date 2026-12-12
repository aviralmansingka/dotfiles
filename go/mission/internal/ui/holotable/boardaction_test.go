package holotable

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type recordingRunner struct {
	actor string
	calls [][]string
	err   error
}

func (r *recordingRunner) Run(_ context.Context, actor string, args ...string) (string, error) {
	r.actor = actor
	r.calls = append(r.calls, args)
	return "runner output", r.err
}

func TestBoardKeys(t *testing.T) {
	m, _, _ := boardAt(t, 175, 44)
	r := &recordingRunner{}
	WithRunner(r)(m)
	press(m, "enter")
	const handle = "dotfiles/bus-store"
	for _, tc := range []struct{ keys, args []string }{
		{[]string{"O"}, []string{"open", handle, "S02"}},
		{[]string{"v", "checked the logs", "enter"}, []string{"accept", handle, "--note", "checked the logs"}},
		{[]string{"t", "current", "enter"}, []string{"reopen", handle}},
		{[]string{"t", "scratch", "enter"}, []string{"reopen", handle, "--from", "scratch"}},
		{[]string{"x"}, []string{"stop", handle}},
		{[]string{"u"}, []string{"resume", handle}},
		{[]string{"R", "check again", "enter"}, []string{"retry", handle, "S02", "--note", "check again"}},
	} {
		list, detail := m.boardSeqDone, m.detailSeqDone
		r.calls = nil
		press(m, tc.keys...)
		if len(r.calls) != 1 || !slices.Equal(r.calls[0], tc.args) || r.actor != DemoUser {
			t.Fatalf("%v: got %q as %s, want %q", tc.keys, r.calls, r.actor, tc.args)
		}
		frame := ansi.Strip(m.Render())
		if !strings.Contains(frame, "mission "+strings.Join(tc.args, " ")) || !strings.Contains(frame, "runner output") || m.boardSeqDone <= list || m.detailSeqDone <= detail {
			t.Fatalf("%v: missing command, result or refresh:\n%s", tc.keys, frame)
		}
	}
	r.calls = nil
	press(m, "v")
	frame := ansi.Strip(m.Render())
	if !strings.Contains(frame, "accept") || !strings.Contains(frame, "note") || strings.Contains(frame, "revise") {
		t.Fatalf("expected only a checkpoint acceptance prompt:\n%s", frame)
	}
	press(m, " ", "enter", "cancel this", "esc", "R", "enter", "esc", "t", "next", "enter", "esc")
	if len(r.calls) != 0 {
		t.Fatal(r.calls)
	}
	r.err = errors.New("not running")
	press(m, "x")
	if !strings.Contains(ansi.Strip(m.Render()), "not running") {
		t.Fatal("missing command error")
	}
}

func TestBoardLogSelection(t *testing.T) {
	m, _, _ := boardAt(t, 86, 17)
	press(m, "enter")
	m.detail.task.Detail = &BoardDetail{Runs: []BoardRun{{Checks: []BoardCheck{
		{Name: "one", Verdict: "passed", Log: "first"},
		{Name: "two", Verdict: "failed", Summary: strings.Repeat("missing inputs ", 9), Log: "second"},
		{Name: "three", Verdict: "not_run"},
	}}}}
	m.sync()
	var got []string
	for range len(m.threadText) {
		path := m.detail.logs[m.detail.off]
		if path != "" && (len(got) == 0 || got[len(got)-1] != path) {
			got = append(got, path)
			if !strings.Contains(ansi.Strip(m.Render()), "enter log") {
				t.Fatal("missing pager hint")
			}
			m.Update(tea.WindowSizeMsg{Width: 86, Height: 15})
			assertFrame(t, m, 86, 15)
		}
		press(m, "j")
	}
	if !slices.Equal(got, []string{"first", "second"}) || m.openLog() != nil {
		t.Fatalf("log selection: %v", got)
	}
	press(m, "gg")
	if m.threadVP.YOffset() != 0 || !strings.Contains(ansi.Strip(m.Render()), "instructions —") {
		t.Fatal("missing empty field or lost top of card")
	}
}

func TestBoardPromptKeepsTarget(t *testing.T) {
	m, _, _ := boardAt(t, 95, 22)
	r := &recordingRunner{}
	WithRunner(r)(m)
	press(m, "enter", "R")
	if !strings.Contains(strings.Join(assertFrame(t, m, 95, 22), "\n"), "restart:") {
		t.Fatal("card hides restart prompt")
	}
	m.allSteps = nil
	press(m, "fix output", "enter")
	if len(r.calls) != 1 || !slices.Equal(r.calls[0], []string{"retry", "dotfiles/bus-store", "S02", "--note", "fix output"}) {
		t.Fatal(r.calls)
	}
	assertFrame(t, m, 95, 22)
	press(m, "t", "esc", "/", "role:judge")
	if !strings.Contains(ansi.Strip(m.Render()), "/ role:judge") {
		t.Fatal("prompt changed the filter")
	}
}

func TestBoardRoleKeys(t *testing.T) {
	m, _, _ := boardAt(t, 175, 80)
	for actor, want := range map[string]string{DemoUser: "OvtxuR", DemoUser + "/commander": "OR", DemoUser + "/trooper-demo-1": "", DemoUser + "/captain-demo": "R", DemoUser + "/general": ""} {
		m.actor = actor
		r := &recordingRunner{}
		WithRunner(r)(m)
		press(m, "?")
		help := ansi.Strip(m.helpBox())
		press(m, "esc")
		for _, act := range []action{actOpenActor, actReview, actRetry, actStop, actResume, actRestart} {
			h := binding(act).Help()
			allowed := strings.Contains(want, h.Key)
			if strings.Contains(help, h.Desc) != allowed {
				t.Errorf("%s: wrong help for %s", actor, h.Key)
			}
			if !allowed {
				before := m.Render()
				press(m, h.Key)
				if before != m.Render() || len(r.calls) != 0 {
					t.Fatalf("%s used %s", actor, h.Key)
				}
			}
		}
		if want == "OR" {
			press(m, "O", "R", "redo", "enter")
			if len(r.calls) != 2 || r.actor != actor {
				t.Fatalf("commander: %+v", r)
			}
		}
	}
}
