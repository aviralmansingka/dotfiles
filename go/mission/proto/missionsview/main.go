package main

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type mode int

const (
	browse mode = iota
	modelEdit
	thread
	compose
	feedback
)

type model struct {
	proto       string
	width, high int
	tab         int
	proj        int
	cur         int
	step        int
	focus       int
	mode        mode
	target      int
	modelCur    int
	harnCur     int
	draft       string
	drill       bool
	phonePage   int
	e7, e8      int
	edit        int
	feedback    string
}

func (m model) Init() tea.Cmd { return nil }

func (m model) repo() string { return tabs[m.tab].Repo }

func (m model) scope() project { return scopes(m.repo())[min(m.proj, len(scopes(m.repo()))-1)] }

func (m model) list() []mission { return inProject(m.scope().Key) }

func (m model) sel() mission {
	l := m.list()
	if len(l) == 0 {
		return mission{}
	}
	return l[min(m.cur, len(l)-1)]
}

func (m model) targets() []target {
	s := m.sel().Steps[m.step]
	out := []target{{"trooper", s.Harness, s.Model, s.RunWith}}
	for _, c := range s.Checks {
		if c.Kind == "judge" {
			out = append(out, target{"⚖ " + c.Name, c.Harness, c.Model, ""})
		}
	}
	return out
}

type target struct{ Name, Harness, Model, Running string }

func (m model) pickTarget(t int) model {
	ts := m.targets()
	m.target = (t + len(ts)) % len(ts)
	tg := ts[m.target]
	m.harnCur = indexHarness(tg.Harness)
	m.modelCur = indexModel(tg.Harness, tg.Model)
	return m
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.high = msg.Width, msg.Height
	case tea.KeyPressMsg:
		k := msg.String()
		if m.mode == compose || m.mode == feedback {
			switch k {
			case "enter":
				if m.mode == feedback {
					m.feedback, m.e8 = m.draft, 2
				} else {
					m.e8 = 1
				}
				m.mode, m.edit, m.draft = thread, 8, ""
			case "esc":
				m.mode, m.draft = thread, ""
			case "backspace":
				if m.draft != "" {
					m.draft = m.draft[:len(m.draft)-1]
				}
			case "space":
				m.draft += " "
			default:
				if len(msg.Text) > 0 {
					m.draft += msg.Text
				}
			}
			return m, nil
		}
		switch k {
		case "q", "ctrl+c":
			return m, tea.Quit
		}
		switch m.mode {
		case modelEdit:
			opts := harnessModels[harnesses[m.harnCur]]
			switch k {
			case "j", "down":
				m.modelCur = min(m.modelCur+1, len(opts)-1)
			case "k", "up":
				m.modelCur = max(m.modelCur-1, 0)
			case "h", "left":
				m.harnCur, m.modelCur = max(m.harnCur-1, 0), 0
			case "l", "right":
				m.harnCur, m.modelCur = min(m.harnCur+1, len(harnesses)-1), 0
			case "tab":
				m = m.pickTarget(m.target + 1)
			case "enter", "esc":
				m.mode = browse
			}
			return m, nil
		case thread:
			switch k {
			case "A":
				if m.edit == 7 {
					m.e7 = 1
					m.edit = 8
				} else if m.e8 == 1 || m.e8 == 2 {
					m.e8 = 3
					m.edit = 7
				}
			case "R":
				m.mode, m.draft = feedback, ""
			case "E", "e":
				m.mode, m.draft = compose, ""
			case "j", "k":
				if m.e8 == 1 || m.e8 == 2 {
					m.edit = 15 - m.edit
				}
			case "esc":
				m.mode = browse
			}
			return m, nil
		}
		switch k {
		case "j", "down":
			if m.proto != "a" && !m.drill {
				m.cur = inColumn(m, 1)
			} else if m.focus == 0 && !m.drill {
				m.cur = min(m.cur+1, len(m.list())-1)
			} else {
				m.step = min(m.step+1, len(m.sel().Steps)-1)
			}
		case "k", "up":
			if m.proto != "a" && !m.drill {
				m.cur = inColumn(m, -1)
			} else if m.focus == 0 && !m.drill {
				m.cur = max(m.cur-1, 0)
			} else {
				m.step = max(m.step-1, 0)
			}
		case "l", "right":
			if m.proto != "a" && !m.drill {
				m.cur = nextColumn(m, 1)
			}
		case "h", "left":
			if m.proto != "a" && !m.drill {
				m.cur = nextColumn(m, -1)
			}
		case "tab":
			m.focus = 1 - m.focus
		case "]":
			m.proj, m.cur = (m.proj+1)%len(scopes(m.repo())), 0
		case "[":
			n := len(scopes(m.repo()))
			m.proj, m.cur = (m.proj+n-1)%n, 0
		case "T":
			m.tab, m.proj, m.cur = (m.tab+1)%len(tabs), 0, 0
		case "enter":
			m.drill, m.focus, m.step = true, 1, stepIndex(m.sel())
			m.phonePage = 1
		case "esc":
			m.drill, m.focus, m.phonePage = false, 0, 0
		case "m":
			m.mode = modelEdit
			m = m.pickTarget(0)
		case "E", "e":
			if m.e8 == 0 {
				m.mode, m.draft = compose, ""
			} else {
				m.mode = thread
			}
			if m.edit == 0 {
				m.edit = 8
			}
		}
	}
	return m, nil
}

func stepIndex(ms mission) int {
	for i, s := range ms.Steps {
		if s.Status == "running" || s.Status == "ready" || s.Status == "needs_changes" {
			return i
		}
	}
	return 0
}

func indexModel(h, n string) int {
	for i, x := range harnessModels[h] {
		if x.Name == n {
			return i
		}
	}
	return 0
}

func indexHarness(n string) int {
	for i, x := range harnesses {
		if x == n {
			return i
		}
	}
	return 0
}

func (m model) View() tea.View {
	var lines []string
	switch m.proto {
	case "a":
		lines = viewA(m)
	default:
		lines = viewB(m)
	}
	lines = pad(lines, m.high, m.width)
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

func main() {
	p := "a"
	if len(os.Args) > 1 {
		p = os.Args[1]
	}
	if len(os.Args) > 4 && os.Args[2] == "dump" {
		var wd, ht int
		fmt.Sscanf(os.Args[3], "%dx%d", &wd, &ht)
		dump(p, wd, ht, os.Args[4:])
		return
	}
	if _, err := tea.NewProgram(model{proto: p, width: 160, high: 45, proj: 0, edit: 7}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type hunk struct {
	Where string
	Lines []string
}

var hunks7 = []hunk{
	{"S05 · Drive tape: edit an issue, see the bus", []string{
		"  labels:",
		"-   harness: codex",
		"-   model: gpt-5-codex",
		"+   harness: pi",
		"+   model: claude-haiku-5-5",
	}},
}

var hunks8v1 = []hunk{
	{"S03 · Apply the edit through Redefine", []string{
		"  checks:",
		"    - go test ./internal/app/trackersync/...",
		"+   - go test -run TestRefusedEditReverts ./internal/app/trackersync/...",
		"  labels:",
		"-   attempts: 3",
		"+   attempts: 4",
	}},
	{"S03 · acceptance", []string{
		"- A step edit lands on the bus; an edit to a running step is refused and reverted.",
		"+ A step edit lands on the bus within one poll. An edit to a running step is",
		"+ refused, and the issue body is restored byte for byte.",
	}},
	{"new checkpoint", []string{
		"+ C03 after S03 · \"Does a refused edit restore the issue exactly?\"",
	}},
}

var hunks8v2 = []hunk{
	{"S03 · Apply the edit through Redefine", []string{
		"  checks:",
		"    - go test ./internal/app/trackersync/...",
		"+   - go test -run TestRefusedEditReverts ./internal/app/trackersync/...",
	}},
	{"S03 · acceptance", []string{
		"- A step edit lands on the bus; an edit to a running step is refused and reverted.",
		"+ A step edit lands on the bus within one poll. An edit to a running step is",
		"+ refused, and the issue body is restored byte for byte.",
	}},
	{"new checkpoint", []string{
		"+ C03 after S04 · \"Does a refused edit restore the issue, and read well?\"",
	}},
}

var askText = "S03 keeps failing the conflict case. Pin it with a check, and stop before S04 so I can look."
var feedbackText = "Don't raise attempts, S03 already moves to opus. Put the checkpoint after S04 so I see the revert comment too."
