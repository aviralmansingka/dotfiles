package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	bg0    = "#282828"
	bg3    = "#45403d"
	bg5    = "#5a524c"
	line   = "#504945"
	fg0    = "#e2cca9"
	fgB    = "#ebdbb2"
	grey0  = "#7c6f64"
	grey1  = "#928374"
	grey2  = "#a89984"
	red    = "#f2594b"
	orange = "#f28534"
	yellow = "#e9b143"
	green  = "#b0b846"
	aqua   = "#8bba7f"
	blue   = "#80aa9e"
	purple = "#d3869b"
	solid  = "#3c3836"
)

func fg(c string) lg.Style { return lg.NewStyle().Foreground(lg.Color(c)) }

var (
	text   = fg(fg0)
	bright = fg(fgB)
	muted  = fg(grey1)
	faint  = fg(grey0)
	key    = fg(yellow)
)

func tag(bgc, fgc, s string, bold bool) string {
	return fg(bgc).Render("▐") + lg.NewStyle().Background(lg.Color(bgc)).Foreground(lg.Color(fgc)).Bold(bold).Render(s) + fg(bgc).Render("▌")
}

func chip(fgc, s string) string { return tag(solid, fgc, s, false) }

func badge(role string) string {
	c := map[string]string{"CAP": yellow, "T01": blue, "AVI": green, "COM": orange}[role]
	return tag(c, bg0, role, true)
}

func fit(s string, w int) string {
	if lg.Width(s) > w {
		return ansi.Truncate(s, w, "…")
	}
	return s + strings.Repeat(" ", w-lg.Width(s))
}

func paint(s string, w int, bgc string) string {
	on := "\x1b[48;2;" + rgb(bgc) + "m"
	s = fit(s, w)
	for _, r := range []string{"\x1b[0m", "\x1b[m", "\x1b[49m"} {
		s = strings.ReplaceAll(s, r, r+on)
	}
	return on + s + "\x1b[0m"
}

func rgb(h string) string {
	var r, g, b int
	for i, p := range []*int{&r, &g, &b} {
		v := h[1+2*i : 3+2*i]
		for _, c := range v {
			*p *= 16
			switch {
			case c >= '0' && c <= '9':
				*p += int(c - '0')
			default:
				*p += int(c-'a') + 10
			}
		}
	}
	return itoa(r) + ";" + itoa(g) + ";" + itoa(b)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}

func box(w int, title string, rows []string, edge, titleInk string, right string) string {
	es := fg(edge)
	label := ""
	if title != "" {
		label = " " + title + " "
	}
	rl := ""
	if right != "" {
		rl = " " + right + " "
	}
	top := es.Render("╭─") + fg(titleInk).Bold(true).Render(label) + es.Render(strings.Repeat("─", max(0, w-4-lg.Width(label)-lg.Width(rl)))) + rl + es.Render("─╮")
	out := []string{top}
	for _, r := range rows {
		out = append(out, es.Render("│")+" "+fit(r, w-4)+" "+es.Render("│"))
	}
	out = append(out, es.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(out, "\n")
}

func hints(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, key.Render(pairs[i])+muted.Render(" "+pairs[i+1]))
	}
	return strings.Join(parts, faint.Render(" · "))
}

func blank(w, h int) string {
	row := strings.Repeat(" ", w)
	rows := make([]string, h)
	for i := range rows {
		rows[i] = row
	}
	return strings.Join(rows, "\n")
}

func pad(rows []string, w int) string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = fit(r, w)
	}
	return strings.Join(out, "\n")
}

func wrap(s string, w int) []string {
	return strings.Split(lg.NewStyle().Width(w).Render(s), "\n")
}

func sel(s string, w int) string { return paint(s, w, bg5) }

func head(role, name, at string) string {
	return badge(role) + " " + bright.Bold(true).Render(name) + "  " + muted.Render(at)
}

func indent(rows []string, n int) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.Repeat(" ", n) + r
	}
	return out
}

func composer(w int, placeholder, value string, focused bool) string {
	edge := bg5
	if focused {
		edge = aqua
	}
	es := fg(edge)
	inner := w - 2
	body := " " + fg(grey2).Render(placeholder)
	if value != "" {
		body = " " + text.Render(value) + lg.NewStyle().Background(lg.Color(fgB)).Render(" ")
	}
	return es.Render("╭"+strings.Repeat("─", inner)+"╮") + "\n" +
		es.Render("│") + paint(body, inner, solid) + es.Render("│") + "\n" +
		es.Render("╰"+strings.Repeat("─", inner)+"╯")
}
