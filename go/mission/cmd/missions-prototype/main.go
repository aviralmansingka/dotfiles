//go:build !js

package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type tick struct{}
type prog struct{ v *view }

func next() tea.Cmd { return tea.Tick(50*time.Millisecond, func(time.Time) tea.Msg { return tick{} }) }

func (p prog) Init() tea.Cmd { return next() }

func (p prog) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tick:
		p.v.tick()
		return p, next()
	case tea.WindowSizeMsg:
		p.v.w, p.v.h = m.Width, m.Height
	case tea.MouseClickMsg:
		if m.Button == tea.MouseRight {
			p.v.hold(m.X, m.Y)
		} else {
			p.v.click(m.X, m.Y)
		}
	case tea.MouseWheelMsg:
		d := 3
		if m.Button == tea.MouseWheelUp {
			d = -3
		}
		p.v.scroll(m.X, m.Y, d)
	case tea.KeyPressMsg:
		s := m.String()
		if p.v.writing && m.Text != "" && m.Text != " " {
			s = m.Text
		}
		if p.v.key(s) {
			return p, tea.Quit
		}
	}
	return p, nil
}

func (p prog) View() tea.View {
	v := tea.NewView(p.v.render().ansi())
	v.AltScreen, v.MouseMode = true, tea.MouseModeCellMotion
	return v
}

func main() {
	v := newView(newWorld(), 160, 46)
	if len(os.Args) > 1 {
		v.variant = max(0, strings.Index("abc", strings.ToLower(os.Args[1])[:1]))
	}
	if _, err := tea.NewProgram(prog{v}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
