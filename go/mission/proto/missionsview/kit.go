package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	cBg1   = "#32302f"
	cBg3   = "#45403d"
	cBg5   = "#5a524c"
	cLine  = "#504945"
	cFg0   = "#e2cca9"
	cFg    = "#ebdbb2"
	cGrey0 = "#7c6f64"
	cGrey1 = "#928374"
	cGrey2 = "#a89984"
	cRed   = "#f2594b"
	cOrng  = "#f28534"
	cYelw  = "#e9b143"
	cGreen = "#b0b846"
	cAqua  = "#8bba7f"
	cBlue  = "#80aa9e"
	cPurp  = "#d3869b"
	cSolid = "#3c3836"
	cBg0   = "#282828"
	cAddBg = "#34381b"
	cDelBg = "#402120"
)

func fg(c string) lg.Style { return lg.NewStyle().Foreground(lg.Color(c)) }

var (
	tText   = fg(cFg0)
	tBright = fg(cFg)
	tBold   = fg(cFg).Bold(true)
	tMuted  = fg(cGrey1)
	tFaint  = fg(cGrey0)
	tGrey2  = fg(cGrey2)
	tGreen  = fg(cGreen)
	tYelw   = fg(cYelw)
	tOrng   = fg(cOrng)
	tRed    = fg(cRed)
	tAqua   = fg(cAqua)
	tBlue   = fg(cBlue)
	tPurp   = fg(cPurp)
	tKey    = fg(cYelw).Bold(true)
	tLink   = fg(cBlue).Underline(true)
)

func chip(s string) string {
	return lg.NewStyle().Background(lg.Color(cSolid)).Foreground(lg.Color(cGrey2)).Render(" " + s + " ")
}

func pill(s, bg string) string {
	return lg.NewStyle().Background(lg.Color(bg)).Foreground(lg.Color(cBg0)).Bold(true).Render(" " + s + " ")
}

func w(s string) int { return ansi.StringWidth(s) }

func fit(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if w(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-w(s))
}

func right(l, r string, n int) string {
	gap := n - w(l) - w(r)
	if gap < 1 {
		return fit(l, n-w(r)-1) + " " + r
	}
	return l + strings.Repeat(" ", gap) + r
}

func bg(s string, c string, n int) string {
	return lg.NewStyle().Background(lg.Color(c)).Render(fit(s, n))
}

func sel(s string, n int, focus bool) string {
	c := cBg3
	if focus {
		c = cBg5
	}
	return paint(fit(s, n), c)
}

func paint(s, c string) string {
	open := lg.NewStyle().Background(lg.Color(c)).Render("x")
	pre := open[:strings.Index(open, "x")]
	s = strings.ReplaceAll(s, "\x1b[m", "\x1b[m"+pre)
	s = strings.ReplaceAll(s, "\x1b[0m", "\x1b[0m"+pre)
	return pre + s + "\x1b[m"
}

func frame(width, height int, title string, focus bool, lines []string, foot string) []string {
	bc := fg(cBg5)
	if focus {
		bc = fg(cAqua)
	}
	in := width - 2
	top := "╭" + strings.Repeat("─", in) + "╮"
	if title != "" {
		t := "─ " + title + " "
		top = "╭" + t + strings.Repeat("─", max(0, in-w(t))) + "╮"
		top = bc.Render("╭─ ") + title + bc.Render(" "+strings.Repeat("─", max(0, in-w(t)))+"╮")
	} else {
		top = bc.Render(top)
	}
	out := []string{top}
	for i := 0; i < height-2; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, bc.Render("│")+fit(l, in)+bc.Render("│"))
	}
	bot := strings.Repeat("─", in)
	if w(foot) > in-4 {
		foot = ansi.Truncate(foot, in-4, "…")
	}
	if foot != "" {
		bot = strings.Repeat("─", max(0, in-w(foot)-3)) + " " + foot + " ─"
		out = append(out, bc.Render("╰"+strings.Repeat("─", max(0, in-w(foot)-3))+" ")+tMuted.Render(foot)+bc.Render(" ─╯"))
		return out
	}
	return append(out, bc.Render("╰"+bot+"╯"))
}

func hjoin(cols ...[]string) []string {
	n := 0
	for _, c := range cols {
		n = max(n, len(c))
	}
	out := make([]string, n)
	for _, c := range cols {
		cw := 0
		for _, l := range c {
			cw = max(cw, w(l))
		}
		for i := 0; i < n; i++ {
			l := ""
			if i < len(c) {
				l = c[i]
			}
			out[i] += fit(l, cw)
		}
	}
	return out
}

func pad(lines []string, n int, width int) []string {
	for len(lines) < n {
		lines = append(lines, "")
	}
	lines = lines[:n]
	for i := range lines {
		lines[i] = fit(lines[i], width)
	}
	return lines
}

func rule(n int) string { return fg(cLine).Render(strings.Repeat("─", n)) }

func wrap(s string, n int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			if line != "" && w(line)+1+w(word) > n {
				out = append(out, line)
				line = word
				continue
			}
			if line != "" {
				line += " "
			}
			line += word
		}
		out = append(out, line)
	}
	return out
}

func keys(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, tKey.Render(pairs[i])+" "+tMuted.Render(pairs[i+1]))
	}
	return strings.Join(parts, tFaint.Render("  "))
}

func sidebar(height int, active string, count int) []string {
	items := []struct{ icon, name string }{{"@", "Inbox"}, {"↳", "Tags"}, {"◉", "Tasks"}, {"◆", "Missions"}}
	head := []string{" " + tBold.Render("holotable"), " " + pill("AVI", cGreen) + " " + tText.Render("aviral")}
	var body []string
	for _, it := range items {
		l := " " + tText.Render(it.icon+" "+it.name)
		if it.name == "Missions" {
			l = right(" "+tBright.Render(it.icon+" "+it.name), tMuted.Render(itoa(count))+" ", 28)
		}
		if it.name == "Tasks" {
			l = right(l, tMuted.Render("6")+" ", 28)
		}
		if it.name == active {
			l = sel(l, 28, false)
		}
		body = append(body, l)
	}
	bc := fg(cBg5)
	out := []string{bc.Render("╭" + strings.Repeat("─", 28) + "╮")}
	for _, l := range head {
		out = append(out, bc.Render("│")+fit(l, 28)+bc.Render("│"))
	}
	out = append(out, bc.Render("│")+fit("", 28)+bc.Render("│"))
	out = append(out, bc.Render("├"+strings.Repeat("─", 28)+"┤"))
	for i := 0; i < height-6; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		out = append(out, bc.Render("│")+fit(l, 28)+bc.Render("│"))
	}
	out = append(out, bc.Render("╰"+strings.Repeat("─", 19)+" ")+tMuted.Render("? help")+bc.Render(" ─╯"))
	return out
}

func itoa(n int) string {
	if n < 0 {
		return "-" + itoa(-n)
	}
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}

func overlay(base []string, box []string, x, y int) []string {
	out := append([]string(nil), base...)
	for i, l := range box {
		r := y + i
		if r < 0 || r >= len(out) {
			continue
		}
		row := out[r]
		bw := w(l)
		left := ansi.Truncate(row, x, "")
		left = fit(left, x)
		rest := ansi.TruncateLeft(row, x+bw, "")
		out[r] = left + "\x1b[m" + l + "\x1b[m" + rest
	}
	return out
}
