package main

import (
	"fmt"
	"image/color"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
)

var (
	ink    = lg.Color("#d4be98")
	muted  = lg.Color("#928374")
	green  = lg.Color("#a9b665")
	amber  = lg.Color("#e78a4e")
	bg     = lg.Color("#282828")
	mid    = lg.Color("#504945")
	chipBg = lg.Color("#484c37")
)

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func fit(s string, n int) string {
	cut := lg.NewStyle().MaxWidth(n)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = cut.Render(line)
	}
	return strings.Join(lines, "\n")
}

func fitMiddle(s string, n int) string {
	r := []rune(s)
	if len(r) <= n || n <= 1 {
		return s
	}
	keep := n - 1
	head := (keep + 1) / 2
	tail := keep - head
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

func padRight(s string, n int) string {
	gap := n - lg.Width(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

type model struct {
	input   textinput.Model
	detail  textinput.Model
	shown   bool
	onBody  bool
	w, h    int
	vault   string
	dry     bool
	blurred bool
	warn    bool
	done    bool
	result  Result
}

func newModel(dry bool, title, vault string) *model {
	m := &model{vault: vault, dry: dry, w: 64, h: 11}
	m.input = newInput("what just happened?", title)
	m.detail = newInput("add as much detail as you like", "")
	m.detail.Prompt = "▏ "
	m.input.Focus()
	m.detail.Blur()
	m.style()
	return m
}

func newInput(placeholder, value string) textinput.Model {
	in := textinput.New()
	in.Placeholder = placeholder
	in.CharLimit = 0
	in.Prompt = "▌ "
	in.SetValue(value)
	return in
}

func (m *model) style() {
	for _, field := range []struct {
		in      *textinput.Model
		focused bool
	}{{&m.input, !m.onBody}, {&m.detail, m.onBody}} {
		prompt := mid
		if field.focused {
			prompt = green
		}
		s := textinput.Styles{
			Focused: textinput.StyleState{
				Text:        lg.NewStyle().Foreground(m.light(ink)),
				Placeholder: lg.NewStyle().Foreground(m.light(muted)),
				Prompt:      lg.NewStyle().Foreground(m.light(prompt)),
			},
			Cursor: textinput.CursorStyle{Color: m.light(green), Shape: tea.CursorBlock, Blink: true},
		}
		s.Blurred = s.Focused
		field.in.SetStyles(s)
	}
}

func lift(c color.Color) color.Color {
	r, g, b, _ := c.RGBA()
	up := func(v uint32) uint8 {
		x := float64(v >> 8)
		return uint8(x + (255-x)*0.22)
	}
	return lg.Color(fmt.Sprintf("#%02x%02x%02x", up(r), up(g), up(b)))
}

func (m *model) light(c color.Color) color.Color {
	if !m.blurred {
		return c
	}
	return lift(c)
}

func (m *model) paint(c color.Color, s string) string {
	return lg.NewStyle().Foreground(m.light(c)).Render(s)
}

func cardWidth(w int) int { return clamp(w-8, 26, 400) }

func (m *model) layout() {
	width := cardWidth(m.w) - lg.Width(m.input.Prompt)
	m.input.SetWidth(width)
	m.detail.SetWidth(width)
}

func (m *model) Init() tea.Cmd { return textinput.Blink }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.layout()
		return m, nil
	case tea.BlurMsg:
		m.blurred = true
		m.style()
		return m, nil
	case tea.FocusMsg:
		m.blurred = false
		m.style()
		return m, nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "esc":
			return m, tea.Quit
		case "enter":
			if strings.TrimSpace(m.input.Value()) == "" {
				m.warn = true
				m.onBody = false
				m.focus()
				return m, nil
			}
			m.submit()
			return m, tea.Quit
		case "tab":
			if !m.shown {
				m.shown = true
				m.onBody = true
			} else {
				m.onBody = !m.onBody
			}
			m.focus()
			return m, nil
		}
	}
	m.warn = false
	var cmd tea.Cmd
	if m.onBody {
		m.detail, cmd = m.detail.Update(msg)
	} else {
		m.input, cmd = m.input.Update(msg)
	}
	return m, cmd
}

func (m *model) focus() {
	if m.onBody {
		m.input.Blur()
		m.detail.Focus()
	} else {
		m.detail.Blur()
		m.input.Focus()
	}
	m.style()
}

func (m *model) submit() {
	res, err := Append(m.vault, Entry{Title: m.input.Value(), Body: m.detail.Value()}, m.dry)
	if err != nil {
		m.warn = true
		return
	}
	m.result = res
	m.done = true
}

func (m *model) View() tea.View {
	v := tea.NewView(m.frame())
	v.AltScreen = true
	v.ReportFocus = true
	return v
}

func (m *model) frame() string {
	return lg.NewStyle().MaxWidth(m.w).MaxHeight(m.h).Render(m.card())
}

func (m *model) destination(n int) string {
	if strings.TrimSpace(m.input.Value()) == "" {
		return fitMiddle(relPath(filepath.Join(m.vault, "0_inbox", fleetingTag))+"/", n)
	}
	path := relPath(noteFile(m.vault, Entry{Title: m.input.Value()}))
	if len([]rune(path)) > n {
		path = strings.TrimPrefix(path, "~/vault/")
	}
	return fitMiddle(path, n)
}

func (m *model) card() string {
	inner := cardWidth(m.w)
	count := fmt.Sprintf("%d", len([]rune(m.input.Value())))
	border, title := mid, muted
	if m.input.Value() != "" && !m.blurred {
		border = green
	}
	if !m.blurred {
		title = green
	}
	head := padRight(m.paint(title, "CAPTURE"), inner-lg.Width(count)) + m.paint(muted, count)

	lines := []string{head, fit(m.input.View(), inner)}
	if m.shown {
		lines = append(lines, fit(m.detail.View(), inner))
	}

	chip := lg.NewStyle().Background(m.light(chipBg)).Foreground(m.light(green)).
		Render(" #" + fleetingTag + " ")

	where := m.paint(green, "→") + " " + m.paint(muted, m.destination(inner-2))
	next := "tab detail"
	if m.shown {
		next = "tab title"
	}
	hint := m.paint(muted, "enter save") + m.paint(mid, " · ") + m.paint(muted, next) +
		m.paint(mid, " · ") + m.paint(muted, "esc cancel")
	if m.warn {
		hint = m.paint(amber, "a title is required")
	}

	for len(lines) < max(len(lines), m.h-2-4) {
		lines = append(lines, "")
	}
	lines = append(lines, "", fit(chip, inner), fit(where, inner), fit(hint, inner))

	box := lg.NewStyle().Border(lg.RoundedBorder()).BorderForeground(m.light(border)).
		Padding(0, 1).Render(strings.Join(lines, "\n"))
	return lg.NewStyle().Padding(0, 2).Render(box)
}

func runUI(dry bool, title, vault string, render, blurred bool, width, height int) (*model, error) {
	m := newModel(dry, title, vault)
	m.w, m.h = width, height
	m.blurred = blurred
	m.style()
	m.layout()
	if render {
		fmt.Println(m.frame())
		return m, nil
	}
	final, err := tea.NewProgram(m).Run()
	if err != nil {
		return m, err
	}
	out, ok := final.(*model)
	if !ok {
		return m, nil
	}
	return out, nil
}
