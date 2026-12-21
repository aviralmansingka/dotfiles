package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	gbBg3   = "#45403d"
	gbBg5   = "#5a524c"
	gbLine  = "#504945"
	gbFg0   = "#e2cca9"
	gbFg    = "#ebdbb2"
	gbGrey0 = "#7c6f64"
	gbGrey1 = "#928374"
	gbGrey2 = "#a89984"
	gbRed   = "#f2594b"
	gbOrng  = "#f28534"
	gbYelw  = "#e9b143"
	gbGreen = "#b0b846"
	gbAqua  = "#8bba7f"
	gbBlue  = "#80aa9e"
	gbPurp  = "#d3869b"
	solid   = "#3c3836"
	gbBg0   = "#282828"
)

func fg(c string) lg.Style { return lg.NewStyle().Foreground(lg.Color(c)) }

var (
	sText   = fg(gbFg0)
	sBright = fg(gbFg).Bold(true)
	sMuted  = fg(gbGrey1)
	sFaint  = fg(gbGrey0)
	sGrey2  = fg(gbGrey2)
	sAccent = fg(gbGreen)
	sKey    = fg(gbYelw)
	sAlert  = fg(gbRed)
	sWarn   = fg(gbOrng)
	sLink   = fg(gbBlue)
	sLine   = fg(gbLine)
	sFrame  = fg(gbBg5)
	sFocus  = fg(gbAqua)
)

func roleColor(agent string) string {
	switch {
	case agent == "captain":
		return gbYelw
	case agent == "commander":
		return gbOrng
	case strings.HasPrefix(agent, "trooper"):
		return gbBlue
	case agent == "judge":
		return gbPurp
	case agent == "Cody":
		return gbAqua
	}
	return gbGreen
}

func w(s string) int { return lg.Width(s) }

func padR(s string, n int) string {
	if w(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", max(0, n-w(s)))
}

func padL(s string, n int) string {
	if w(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return strings.Repeat(" ", max(0, n-w(s))) + s
}

func fill(line string, n int) string { return padR(line, n) }

func tok(v int64) string {
	switch {
	case v == 0:
		return "·"
	case v >= 10_000_000:
		return fmt.Sprintf("%.0fM", float64(v)/1e6)
	case v >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(v)/1e6)
	case v >= 1000:
		return fmt.Sprintf("%dk", v/1000)
	}
	return fmt.Sprint(v)
}

func usd(v float64) string {
	if v == 0 {
		return "·"
	}
	if v >= 100 {
		return fmt.Sprintf("$%.0f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func dur(d time.Duration) string {
	if d == 0 {
		return "·"
	}
	h, mm := int(d.Hours()), int(d.Minutes())%60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm", h, mm)
	}
	return fmt.Sprintf("%dm", mm)
}

func qmark(q quality) string {
	switch q {
	case qEstimated:
		return sWarn.Render("~")
	case qMissing:
		return sFaint.Render("?")
	}
	return " "
}

func stateDot(state string) string {
	switch state {
	case "running":
		return sAccent.Render("●")
	case "failed":
		return sAlert.Render("✕")
	case "queued":
		return sFaint.Render("○")
	}
	return sFaint.Render("✓")
}

var sparkRunes = []rune("▁▂▃▄▅▆▇█")

func spark(v []float64) string {
	hi := 0.0
	for _, x := range v {
		hi = max(hi, x)
	}
	var b strings.Builder
	for _, x := range v {
		i := int(x / hi * float64(len(sparkRunes)-1))
		b.WriteRune(sparkRunes[i])
	}
	return sAccent.Render(b.String())
}

func chip(s string, on bool) string {
	if on {
		return lg.NewStyle().Background(lg.Color(gbBg5)).Foreground(lg.Color(gbFg)).Bold(true).Render(" " + s + " ")
	}
	return sMuted.Render(" " + s + " ")
}

func selRow(s string, width int) string {
	return lg.NewStyle().Background(lg.Color(gbBg5)).Foreground(lg.Color(gbFg)).Render(fill(ansi.Strip(s), width))
}

type app struct {
	proto, window, sortBy, metric int
	width, height                 int
	cursor                        int
	roots                         []*node
	popup                         bool
	sources                       bool
	runningOnly                   bool
	zoom                          *node
	drill                         *node
	hist                          int
	section                       int
	lz                            lanesState
}

func (a *app) header() string {
	tabs := []string{"Channels", "Inbox", "Threads", "Tasks", "Clones"}
	narrow := a.width < 80
	var b strings.Builder
	if narrow {
		b.WriteString(sMuted.Render(" ≡ ") + sBright.Render("Clones"))
	} else {
		b.WriteString(sBright.Render(" holotable "))
		for _, t := range tabs {
			if t == "Clones" {
				b.WriteString(" " + lg.NewStyle().Foreground(lg.Color(gbGreen)).Bold(true).Underline(true).Render(t) + " ")
			} else {
				b.WriteString(" " + sMuted.Render(t) + " ")
			}
		}
	}
	right := ""
	for i, s := range windows {
		label := s
		if narrow {
			label = []string{"1d", "7d", "all"}[i]
		}
		right += chip(label, i == a.window)
	}
	gap := a.width - w(b.String()) - w(right) - 1
	return b.String() + strings.Repeat(" ", max(1, gap)) + right + " "
}

func (a *app) rule() string { return sLine.Render(strings.Repeat("─", a.width)) }

func (a *app) summary() string {
	var t totals
	for _, r := range a.roots {
		s := r.sum(a.window)
		t.in += s.in
		t.out += s.out
		t.cr += s.cr
		t.cw += s.cw
		t.cost += s.cost
		t.dur += s.dur
		t.running += s.running
		t.burn += s.burn
	}
	hit := 0.0
	if t.in+t.cr > 0 {
		hit = float64(t.cr) / float64(t.in+t.cr) * 100
	}
	if a.width < 80 {
		return " " + sBright.Render(usd(t.cost)) + sMuted.Render(" · ") + sText.Render(dur(t.dur)) +
			sMuted.Render(" · ") + sAccent.Render(fmt.Sprintf("● %d", t.running)) + sMuted.Render(fmt.Sprintf(" · %s/h", usd(t.burn)))
	}
	sep := sMuted.Render("  ·  ")
	return " " + sBright.Render(usd(t.cost)) + sFaint.Render(" placeholder rates") + sep +
		sText.Render(tok(t.in)) + sMuted.Render(" in ") + sText.Render(tok(t.out)) + sMuted.Render(" out ") +
		sText.Render(tok(t.cr)) + sMuted.Render(fmt.Sprintf(" cache read (%.0f%% hit) ", hit)) + sText.Render(tok(t.cw)) + sMuted.Render(" cache write") + sep +
		sText.Render(dur(t.dur)) + sMuted.Render(" agent time") + sep +
		sAccent.Render(fmt.Sprintf("● %d running", t.running)) + sMuted.Render(" burning ") + sAccent.Render(usd(t.burn)+"/h")
}

func (a *app) footer(keys ...string) string {
	var b strings.Builder
	b.WriteString(" ")
	for i := 0; i+1 < len(keys); i += 2 {
		b.WriteString(sKey.Render(keys[i]) + " " + sMuted.Render(keys[i+1]) + "   ")
	}
	return fill(b.String(), a.width)
}

func (a *app) frame(body []string, foot string) string {
	lines := []string{a.header(), a.rule()}
	lines = append(lines, body...)
	for len(lines) < a.height-1 {
		lines = append(lines, "")
	}
	lines = lines[:a.height-1]
	lines = append(lines, foot)
	for i := range lines {
		lines[i] = fill(lines[i], a.width)
	}
	return strings.Join(lines, "\n")
}

func box(title string, lines []string, width int, focus bool) []string {
	c := sFrame
	if focus {
		c = sFocus
	}
	inner := width - 2
	top := c.Render("╭─ ") + sBright.Render(title) + c.Render(" "+strings.Repeat("─", max(0, inner-3-w(title)))+"╮")
	out := []string{top}
	for _, l := range lines {
		out = append(out, c.Render("│")+padR(l, inner)+c.Render("│"))
	}
	out = append(out, c.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return out
}

func overlay(base []string, top []string, x, y int) []string {
	out := append([]string(nil), base...)
	for i, l := range top {
		row := y + i
		for len(out) <= row {
			out = append(out, "")
		}
		left := ansi.Truncate(out[row], x, "")
		left = padR(left, x)
		right := ansi.TruncateLeft(out[row], x+w(l), "")
		out[row] = left + l + right
	}
	return out
}

func (a *app) Init() tea.Cmd { return nil }

func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		k := msg.String()
		if a.proto == 6 && a.lanes2Key(k) {
			return a, nil
		}
		switch k {
		case "q", "ctrl+c":
			if a.popup || a.sources {
				a.popup, a.sources = false, false
				return a, nil
			}
			return a, tea.Quit
		case "esc":
			switch {
			case a.popup || a.sources:
				a.popup, a.sources = false, false
			case a.drill != nil:
				a.drill = nil
			case a.zoom != nil:
				a.zoom = a.zoom.parent
				a.cursor = 0
			}
		case "1", "2", "3", "4", "5", "6", "7":
			a.proto = int(k[0] - '1')
			a.drill = nil
			a.cursor = 0
		case "w":
			a.window = (a.window + 1) % len(windows)
		case "s":
			a.sortBy = (a.sortBy + 1) % len(sorts)
		case "m":
			a.metric = (a.metric + 1) % 3
		case "f":
			a.runningOnly = !a.runningOnly
		case "j", "down":
			a.cursor++
		case "k", "up":
			a.cursor = max(0, a.cursor-1)
		case "O":
			a.popup = !a.popup
		case "?":
			a.sources = !a.sources
		case "tab":
			a.section = (a.section + 1) % 2
		default:
			a.key(k)
		}
	}
	return a, nil
}

func (a *app) key(k string) {
	switch a.proto {
	case 0:
		a.ledgerKey(k)
	case 1:
		a.rosterKey(k)
	case 2:
		a.budgetKey(k)
	case 3, 4, 5:
		a.rosterKey(k)
	}
}

func (a *app) View() tea.View {
	var s string
	if a.width == 0 {
		s = ""
	} else {
		switch a.proto {
		case 0:
			s = a.ledger()
		case 1:
			s = a.roster()
		case 2:
			s = a.budget()
		case 3:
			s = a.cards()
		case 4:
			s = a.lanes()
		case 6:
			s = a.lanes2()
		default:
			s = a.board()
		}
	}
	v := tea.NewView(s)
	v.AltScreen = true
	return v
}

func main() {
	proto := flag.Int("p", 1, "prototype 1, 2 or 3")
	flag.Parse()
	a := &app{proto: *proto - 1, roots: sampleTree()}
	var openRunning func(*node)
	openRunning = func(n *node) {
		if n.sum(2).running > 0 {
			n.open = true
		}
		for _, c := range n.kids {
			openRunning(c)
		}
	}
	for _, r := range a.roots {
		r.open = true
		openRunning(r)
	}
	if _, err := tea.NewProgram(a).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
