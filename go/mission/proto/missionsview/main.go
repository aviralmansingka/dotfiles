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
	picker
	modelEdit
	compose
	proposal
	accepted
)

type model struct {
	proto       string
	width, high int
	proj        int
	cur         int
	step        int
	focus       int
	mode        mode
	pickCur     int
	modelCur    int
	harnCur     int
	modelField  int
	draft       string
	drill       bool
	phonePage   int
	hunk        int
	rejected    map[int]bool
}

func (m model) Init() tea.Cmd { return nil }

func (m model) list() []mission { return inProject(projects[m.proj].Key) }

func (m model) sel() mission {
	l := m.list()
	if len(l) == 0 {
		return mission{}
	}
	return l[min(m.cur, len(l)-1)]
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.high = msg.Width, msg.Height
	case tea.KeyPressMsg:
		k := msg.String()
		if m.mode == compose {
			switch k {
			case "enter":
				m.mode = proposal
			case "esc":
				m.mode = browse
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
		case picker:
			switch k {
			case "j", "down":
				m.pickCur = min(m.pickCur+1, len(projects)-1)
			case "k", "up":
				m.pickCur = max(m.pickCur-1, 0)
			case "enter":
				m.proj, m.cur, m.mode = m.pickCur, 0, browse
			case "esc":
				m.mode = browse
			}
			return m, nil
		case modelEdit:
			switch k {
			case "j", "down":
				m.modelCur = min(m.modelCur+1, len(models)-1)
			case "k", "up":
				m.modelCur = max(m.modelCur-1, 0)
			case "h", "left":
				m.harnCur = max(m.harnCur-1, 0)
			case "l", "right":
				m.harnCur = min(m.harnCur+1, len(harnesses)-1)
			case "enter", "esc":
				m.mode = browse
			}
			return m, nil
		case proposal:
			switch k {
			case "A":
				m.mode = accepted
			case "x", "esc":
				m.mode = browse
			case "j", "n":
				m.hunk = min(m.hunk+1, len(hunks)-1)
			case "k":
				m.hunk = max(m.hunk-1, 0)
			case "d":
				if m.rejected == nil {
					m.rejected = map[int]bool{}
				}
				m.rejected[m.hunk] = !m.rejected[m.hunk]
			}
			return m, nil
		case accepted:
			m.mode = browse
		}
		switch k {
		case "j", "down":
			if m.proto == "b" && !m.drill {
				m.cur = inColumn(m, 1)
			} else if m.focus == 0 && !m.drill {
				m.cur = min(m.cur+1, len(m.list())-1)
			} else {
				m.step = min(m.step+1, len(m.sel().Steps)-1)
			}
		case "k", "up":
			if m.proto == "b" && !m.drill {
				m.cur = inColumn(m, -1)
			} else if m.focus == 0 && !m.drill {
				m.cur = max(m.cur-1, 0)
			} else {
				m.step = max(m.step-1, 0)
			}
		case "l", "right":
			if m.proto == "b" && !m.drill {
				m.cur = nextColumn(m, 1)
			}
		case "h", "left":
			if m.proto == "b" && !m.drill {
				m.cur = nextColumn(m, -1)
			}
		case "tab":
			m.focus = 1 - m.focus
		case "]":
			m.proj, m.cur = (m.proj+1)%len(projects), 0
		case "[":
			m.proj, m.cur = (m.proj+len(projects)-1)%len(projects), 0
		case "p":
			m.mode, m.pickCur = picker, m.proj
		case "enter":
			m.drill, m.focus, m.step = true, 1, stepIndex(m.sel())
			m.phonePage = 1
		case "esc":
			m.drill, m.focus, m.phonePage = false, 0, 0
		case "m":
			s := m.sel().Steps[m.step]
			m.mode = modelEdit
			m.modelCur, m.harnCur = indexModel(s.Model), indexHarness(s.Harness)
		case "E", "e":
			m.mode, m.draft, m.hunk, m.rejected = compose, "", 0, nil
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

func indexModel(n string) int {
	for i, x := range models {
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
	case "b":
		lines = viewB(m)
	default:
		lines = viewC(m)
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
	if _, err := tea.NewProgram(model{proto: p, width: 160, high: 45, proj: 1}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type hunk struct {
	Where string
	Lines []string
	Why   string
}

var hunks = []hunk{
	{"S03 · Apply the edit through Redefine", []string{
		"  checks:",
		"    - go test ./internal/app/trackersync/...",
		"+   - go test -run TestRefusedEditReverts ./internal/app/trackersync/...",
		"  labels:",
		"-   attempts: 3",
		"+   attempts: 4",
	}, "Both attempts failed the same conflict case; a named check pins it, and one more attempt gives big a fair run."},
	{"S03 · acceptance", []string{
		"- A step edit lands on the bus; an edit to a running step is refused and reverted.",
		"+ A step edit lands on the bus within one poll. An edit to a running step is",
		"+ refused, and the issue body is restored byte for byte.",
	}, "\"reverted\" was the ambiguity both attempts tripped on."},
	{"new checkpoint after S03", []string{
		"+ C03 after S03 · \"Does a refused edit restore the issue exactly?\"",
	}, "You asked to see this before S04 writes comments on real issues."},
}

var askText = "S03 keeps failing the conflict case. Pin it with a check, and stop before S04 so I can look."
