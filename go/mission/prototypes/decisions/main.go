package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
)

type layer struct {
	x, y int
	s    string
}

type screen struct {
	base string
	w, h int
	ls   func() []layer
}

var screens = map[string]screen{}

var baseDir string

func load(name string) string {
	b, err := os.ReadFile(filepath.Join(baseDir, name+".ansi"))
	if err != nil {
		panic(err)
	}
	return strings.TrimRight(string(b), "\n")
}

func render(name string) string {
	s := screens[name]
	ls := []*lg.Layer{lg.NewLayer(load(s.base))}
	for i, l := range s.ls() {
		ls = append(ls, lg.NewLayer(l.s).X(l.x).Y(l.y).Z(i+1))
	}
	c := lg.NewCanvas(s.w, s.h)
	c.Compose(lg.NewCompositor(ls...))
	return c.Render()
}

type model struct{ frame string }

func (m model) Init() tea.Cmd { return nil }
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyPressMsg); ok {
		return m, tea.Quit
	}
	return m, nil
}
func (m model) View() tea.View {
	v := tea.NewView(m.frame)
	v.AltScreen = true
	return v
}

func main() {
	name := flag.String("screen", "", "screen to show")
	list := flag.Bool("list", false, "list screens as NAME W H")
	flag.StringVar(&baseDir, "base", "base", "dir of base .ansi captures")
	flag.Parse()
	if *list {
		var names []string
		for n := range screens {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Println(n, screens[n].w, screens[n].h)
		}
		return
	}
	if _, ok := screens[*name]; !ok {
		fmt.Fprintln(os.Stderr, "unknown screen", *name)
		os.Exit(2)
	}
	if _, err := tea.NewProgram(model{render(*name)}).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
