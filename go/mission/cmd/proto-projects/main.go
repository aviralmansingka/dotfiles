package main

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type screen struct {
	name string
	draw func(w, h int) []string
}

var protos = map[string][]screen{}

type model struct {
	screens []screen
	i, w, h int
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "n", "right":
			m.i = min(m.i+1, len(m.screens)-1)
		case "p", "left":
			m.i = max(m.i-1, 0)
		}
	}
	return m, nil
}

func (m model) View() tea.View {
	if m.w == 0 {
		return tea.NewView("")
	}
	v := tea.NewView(strings.Join(m.screens[m.i].draw(m.w, m.h), "\n"))
	v.AltScreen = true
	return v
}

func main() {
	if len(os.Args) < 2 || protos[os.Args[1]] == nil {
		fmt.Fprintln(os.Stderr, "usage: proto-projects p1|p2|p3|p1-phone|p3-phone [screen]")
		os.Exit(2)
	}
	m := model{screens: protos[os.Args[1]]}
	if len(os.Args) > 2 {
		for i, s := range m.screens {
			if s.name == os.Args[2] {
				m.i = i
			}
		}
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
