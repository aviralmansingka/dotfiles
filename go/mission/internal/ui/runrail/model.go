package runrail

import (
	"fmt"
	"image/color"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type rowState int

const (
	queued rowState = iota
	running
	succeeded
	failed
	finished
	skipped
)

const (
	pollEvery    = 400 * time.Millisecond
	idleNoExit   = 4
	visibleEvery = 5
	postTail     = 20
)

type row struct {
	script  string
	shell   Layer
	state   rowState
	exit    int
	typed   bool
	sawBusy bool
	stopped bool
	idle    int
	polling bool
	chain   bool
	started time.Time
	ended   time.Time
}

type Poster func(channel string, re int64, text string) error

type Model struct {
	spec     Spec
	terms    Terms
	post     Poster
	now      func() time.Time
	rows     []row
	hover    int
	shown    int
	opened   bool
	away     bool
	ticks    int
	note     string
	w, h     int
	dark     bool
	CloseOwn bool
	ticker   func() tea.Cmd
	sleep    func(time.Duration)
}

func New(spec Spec, terms Terms, post Poster, now func() time.Time) *Model {
	m := &Model{spec: spec, terms: terms, post: post, now: now, dark: true, shown: -1, sleep: time.Sleep}
	m.ticker = func() tea.Cmd { return tea.Tick(pollEvery, func(time.Time) tea.Msg { return tickMsg{} }) }
	for _, s := range spec.Scripts {
		m.rows = append(m.rows, row{script: s})
	}
	return m
}

type openedMsg struct {
	shells []Layer
	err    error
}

type typedMsg struct {
	i   int
	err error
}

type statusMsg struct {
	i   int
	st  Status
	err error
}

type tickMsg struct{}

type floatsMsg struct {
	floats []Layer
}

type doneMsg struct {
	note string
	quit bool
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.openShells(), m.tick())
}

func (m *Model) tick() tea.Cmd { return m.ticker() }

func (m *Model) openShells() tea.Cmd {
	spec, terms := m.spec, m.terms
	return func() tea.Msg {
		var shells []Layer
		for i := range spec.Scripts {
			l, err := terms.Open(shellLabel(spec.Label, i, len(spec.Scripts)), spec.Cwd, spec.shellBounds(), false, nil)
			if err != nil {
				return openedMsg{shells: shells, err: err}
			}
			if i > 0 {
				if err := terms.SetState(l, "minimized", false); err != nil {
					return openedMsg{shells: append(shells, l), err: err}
				}
				l.State = "minimized"
			}
			shells = append(shells, l)
		}
		return openedMsg{shells: shells}
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = v.Width, v.Height
	case tea.BackgroundColorMsg:
		m.dark = v.IsDark()
	case openedMsg:
		for i, l := range v.shells {
			m.rows[i].shell = l
		}
		m.opened = v.err == nil
		if v.err != nil {
			m.note = v.err.Error()
			return m, nil
		}
		m.shown = 0
		return m, m.start(0, true)
	case typedMsg:
		if v.err != nil {
			m.rows[v.i].state, m.note = failed, v.err.Error()
			m.rows[v.i].exit = -1
			return m, nil
		}
		m.rows[v.i].typed = true
	case tickMsg:
		m.ticks++
		cmds := []tea.Cmd{m.tick()}
		for i := range m.rows {
			if r := &m.rows[i]; r.state == running && r.typed && !r.polling {
				r.polling = true
				cmds = append(cmds, m.poll(i))
			}
		}
		if m.opened && m.ticks%visibleEvery == 0 {
			cmds = append(cmds, m.checkFloats())
		}
		return m, tea.Batch(cmds...)
	case statusMsg:
		return m, m.applyStatus(v)
	case floatsMsg:
		return m, m.keepShown(v.floats)
	case doneMsg:
		m.note = v.note
		if v.quit {
			return m, tea.Quit
		}
	case tea.KeyPressMsg:
		return m, m.key(v)
	}
	return m, nil
}

func (m *Model) start(i int, chain bool) tea.Cmd {
	if i >= len(m.rows) {
		return nil
	}
	r := &m.rows[i]
	*r = row{script: r.script, shell: r.shell, state: running, chain: chain, started: m.now()}
	terms, shell, script, sleep := m.terms, r.shell, r.script, m.sleep
	return func() tea.Msg {
		if err := waitIdle(terms, shell, 5*time.Second, sleep); err != nil {
			return typedMsg{i: i, err: err}
		}
		return typedMsg{i: i, err: terms.Type(shell, script)}
	}
}

func (m *Model) poll(i int) tea.Cmd {
	terms, shell := m.terms, m.rows[i].shell
	return func() tea.Msg {
		st, err := terms.Status(shell)
		return statusMsg{i: i, st: st, err: err}
	}
}

func (m *Model) applyStatus(v statusMsg) tea.Cmd {
	r := &m.rows[v.i]
	r.polling = false
	if r.state != running {
		return nil
	}
	if v.err != nil {
		m.note = v.err.Error()
		return nil
	}
	if !v.st.Idle {
		r.sawBusy, r.idle = true, 0
		return nil
	}
	r.idle++
	if v.st.Exit == nil && (!r.sawBusy && !r.stopped || r.idle < idleNoExit) {
		return nil
	}
	r.ended = m.now()
	switch {
	case v.st.Exit == nil && r.stopped:
		r.state, r.exit = failed, 130
	case v.st.Exit == nil:
		r.state = finished
	case *v.st.Exit == 0:
		r.state = succeeded
	default:
		r.state, r.exit = failed, *v.st.Exit
	}
	if r.state != succeeded {
		for j := v.i + 1; j < len(m.rows); j++ {
			if m.rows[j].state == queued {
				m.rows[j].state = skipped
			}
		}
		return nil
	}
	if !r.chain || v.i+1 >= len(m.rows) {
		return nil
	}
	var cmds []tea.Cmd
	if m.hover == v.i {
		m.hover = v.i + 1
		cmds = append(cmds, m.show(m.hover))
	}
	return tea.Batch(append(cmds, m.start(v.i+1, true))...)
}

func (m *Model) show(i int) tea.Cmd {
	if !m.opened || i == m.shown {
		return nil
	}
	prev := -1
	if m.shown >= 0 {
		prev = m.shown
	}
	m.shown = i
	if m.away {
		return nil
	}
	terms := m.terms
	next := m.rows[i].shell
	var old Layer
	if prev >= 0 {
		old = m.rows[prev].shell
	}
	return func() tea.Msg {
		if err := terms.SetState(next, "normal", false); err != nil {
			return doneMsg{note: err.Error()}
		}
		if prev >= 0 {
			if err := terms.SetState(old, "minimized", false); err != nil {
				return doneMsg{note: err.Error()}
			}
		}
		return nil
	}
}

func (m *Model) checkFloats() tea.Cmd {
	terms := m.terms
	return func() tea.Msg {
		floats, err := terms.Floats()
		if err != nil {
			return nil
		}
		return floatsMsg{floats: floats}
	}
}

func (m *Model) keepShown(floats []Layer) tea.Cmd {
	if m.shown < 0 {
		return nil
	}
	var rail, shown *Layer
	for i := range floats {
		switch floats[i].Label {
		case railLabel(m.spec.Label):
			rail = &floats[i]
		case m.rows[m.shown].shell.Label:
			shown = &floats[i]
		}
	}
	if rail == nil || shown == nil || rail.State == "minimized" || shown.State != "minimized" {
		return nil
	}
	m.away = false
	terms, l := m.terms, m.rows[m.shown].shell
	return func() tea.Msg {
		terms.SetState(l, "normal", false)
		return nil
	}
}

func (m *Model) busy() bool {
	for _, r := range m.rows {
		if r.state == running {
			return true
		}
	}
	return false
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	m.note, m.away = "", false
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "j", "down":
		m.hover = min(m.hover+1, len(m.rows)-1)
		return m.show(m.hover)
	case "k", "up":
		m.hover = max(m.hover-1, 0)
		return m.show(m.hover)
	case "l", "enter":
		if !m.opened {
			return nil
		}
		terms, l := m.terms, m.rows[m.hover].shell
		return func() tea.Msg {
			if err := terms.Focus(l); err != nil {
				return doneMsg{note: err.Error()}
			}
			return nil
		}
	case "x":
		if m.rows[m.hover].state != running {
			m.note = "nothing running here to stop"
			return nil
		}
		m.rows[m.hover].stopped = true
		terms, l := m.terms, m.rows[m.hover].shell
		return func() tea.Msg {
			if err := terms.Interrupt(l); err != nil {
				return doneMsg{note: err.Error()}
			}
			return doneMsg{note: "sent ctrl+c"}
		}
	case "r", "R":
		if m.busy() {
			m.note = "wait for the running command, or x stops it"
			return nil
		}
		if !m.opened {
			return nil
		}
		for j := m.hover + 1; j < len(m.rows) && msg.String() == "R"; j++ {
			m.rows[j].state = queued
		}
		return m.start(m.hover, msg.String() == "R")
	case "y":
		terms, l := m.terms, m.rows[m.hover].shell
		return func() tea.Msg {
			out, err := terms.Capture(l)
			if err != nil {
				return doneMsg{note: err.Error()}
			}
			return tea.Raw(ansi.SetSystemClipboard(out))()
		}
	case "p":
		if m.busy() {
			m.note = "p posts once nothing runs"
			return nil
		}
		return m.postSummary()
	case "q", "esc":
		return m.close()
	}
	return nil
}

func (m *Model) postSummary() tea.Cmd {
	if m.post == nil || m.spec.Channel == "" {
		m.note = "this rail has no bus to post to"
		return nil
	}
	rows, terms, spec, post := append([]row(nil), m.rows...), m.terms, m.spec, m.post
	return func() tea.Msg {
		var b strings.Builder
		fmt.Fprintf(&b, "Ran %d commands from #%d in `%s`:\n", len(rows), spec.Message, spec.Cwd)
		for _, r := range rows {
			fmt.Fprintf(&b, "\n%s `%s`%s\n", glyphText(r.state), firstLine(r.script), resultText(r))
			if r.state != succeeded && r.state != failed && r.state != finished {
				continue
			}
			if out, err := terms.Capture(r.shell); err == nil && strings.TrimSpace(out) != "" {
				lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
				lines = lines[max(0, len(lines)-postTail):]
				fmt.Fprintf(&b, "```console\n%s\n```\n", strings.Join(lines, "\n"))
			}
		}
		thread := spec.Thread
		if thread == 0 {
			thread = spec.Message
		}
		if err := post(spec.Channel, thread, b.String()); err != nil {
			return doneMsg{note: err.Error()}
		}
		return doneMsg{note: fmt.Sprintf("posted to #%d's thread", spec.Message)}
	}
}

func (m *Model) close() tea.Cmd {
	terms := m.terms
	layers := []Layer{}
	for _, r := range m.rows {
		if r.shell.Block != "" {
			layers = append(layers, r.shell)
		}
	}
	if m.busy() {
		label := railLabel(m.spec.Label)
		m.away = true
		return func() tea.Msg {
			if floats, err := terms.Floats(); err == nil {
				for _, f := range floats {
					if f.Label == label {
						terms.SetState(f, "minimized", false)
					}
				}
			}
			for _, l := range layers {
				terms.SetState(l, "minimized", false)
			}
			return doneMsg{note: "minimized while it runs: e on the message brings it back"}
		}
	}
	m.CloseOwn = true
	return func() tea.Msg {
		for _, l := range layers {
			terms.Close(l)
		}
		return doneMsg{quit: true}
	}
}

func glyphText(s rowState) string {
	return map[rowState]string{queued: "·", running: "●", succeeded: "✓", failed: "✗", finished: "?", skipped: "⊘"}[s]
}

func resultText(r row) string {
	switch r.state {
	case succeeded:
		return fmt.Sprintf(" exit 0 · %s", r.ended.Sub(r.started).Round(100*time.Millisecond))
	case failed:
		return fmt.Sprintf(" exit %d · %s", r.exit, r.ended.Sub(r.started).Round(100*time.Millisecond))
	case finished:
		return " exit unknown"
	case skipped:
		return " skipped"
	case running:
		return " still running"
	}
	return " not run"
}

func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+"/"); ok {
		return "~/" + rest
	}
	return path
}

func firstLine(s string) string {
	line, _, more := strings.Cut(s, "\n")
	if more {
		return line + " …"
	}
	return line
}

type palette struct{ text, bright, muted, faint, sel, green, yellow, red, insert color.Color }

func (m *Model) pal() palette {
	if m.dark {
		return palette{lg.Color("#e2cca9"), lg.Color("#ebdbb2"), lg.Color("#928374"), lg.Color("#7c6f64"), lg.Color("#5a524c"),
			lg.Color("#b0b846"), lg.Color("#e9b143"), lg.Color("#f2594b"), lg.Color("#e9b143")}
	}
	return palette{lg.Color("#514036"), lg.Color("#514036"), lg.Color("#928374"), lg.Color("#a89984"), lg.Color("#ddccab"),
		lg.Color("#72761e"), lg.Color("#b4730e"), lg.Color("#af2528"), lg.Color("#b4730e")}
}

var spinner = []string{"◐", "◓", "◑", "◒"}

func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	return v
}

func (m *Model) Render() string {
	p := m.pal()
	fg := func(c color.Color) lg.Style { return lg.NewStyle().Foreground(c) }
	w := max(12, m.w)
	var lines []string
	add := func(s string) { lines = append(lines, ansi.Truncate(s, w, "…")) }
	add(fg(p.bright).Bold(true).Render(" " + m.spec.Label))
	add(fg(p.muted).Render(" " + tilde(m.spec.Cwd)))
	add("")
	for i, r := range m.rows {
		base := lg.NewStyle()
		if i == m.hover {
			base = base.Background(p.sel)
		}
		cursor := " "
		if i == m.hover {
			cursor = "▸"
		}
		glyph := glyphText(r.state)
		ink := map[rowState]color.Color{queued: p.faint, running: p.yellow, succeeded: p.green, failed: p.red, finished: p.yellow, skipped: p.faint}[r.state]
		if r.state == running {
			glyph = spinner[m.ticks%len(spinner)]
		}
		tail := ""
		if r.state == failed {
			tail = fmt.Sprintf(" exit %d", r.exit)
		}
		if r.state == finished {
			tail = " exit ?"
		}
		head := base.Foreground(p.insert).Render(cursor) + base.Foreground(ink).Render(glyph) + base.Render(" ")
		room := max(1, w-lg.Width(head)-lg.Width(tail))
		label := ansi.Truncate(firstLine(r.script), room, "…")
		gap := max(0, w-lg.Width(head)-lg.Width(label)-lg.Width(tail))
		lines = append(lines, head+base.Foreground(p.text).Render(label)+base.Render(strings.Repeat(" ", gap))+base.Foreground(p.red).Render(tail))
	}
	foot := []string{"", fg(p.faint).Render(" " + strings.Repeat("─", max(1, w-2))), m.summary(p)}
	if m.note != "" {
		for _, line := range strings.Split(lg.NewStyle().Width(max(4, w-1)).Render(m.note), "\n") {
			foot = append(foot, fg(p.red).Render(" "+strings.TrimRight(line, " ")))
		}
	}
	keys := func(pairs ...string) string {
		var parts []string
		for i := 0; i+1 < len(pairs); i += 2 {
			parts = append(parts, fg(p.insert).Render(pairs[i])+fg(p.muted).Render(" "+pairs[i+1]))
		}
		return " " + strings.Join(parts, fg(p.faint).Render(" · "))
	}
	foot = append(foot, keys("j/k", "hover", "l", "shell"), keys("x", "stop", "r/R", "rerun"), keys("y", "yank", "p", "post", "q", "close"))
	for len(lines)+len(foot) < m.h {
		lines = append(lines, "")
	}
	for _, f := range foot {
		add(f)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) summary(p palette) string {
	done, elapsed := 0, time.Duration(0)
	for _, r := range m.rows {
		if r.state == succeeded || r.state == failed || r.state == finished {
			done++
		}
		if !r.started.IsZero() {
			end := r.ended
			if r.state == running {
				end = m.now()
			}
			elapsed += end.Sub(r.started)
		}
	}
	for _, r := range m.rows {
		if r.state == failed {
			return lg.NewStyle().Foreground(p.red).Render(fmt.Sprintf(" stopped at %d/%d: exit %d", done, len(m.rows), r.exit))
		}
	}
	return lg.NewStyle().Foreground(p.muted).Render(fmt.Sprintf(" %d/%d · %s", done, len(m.rows), elapsed.Round(100*time.Millisecond)))
}
