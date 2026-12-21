package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	bg0   = "#282828"
	bg3   = "#45403d"
	bg5   = "#5a524c"
	line  = "#504945"
	fg0   = "#e2cca9"
	fg1   = "#ebdbb2"
	grey0 = "#7c6f64"
	grey1 = "#928374"
	grey2 = "#a89984"
	red   = "#f2594b"
	orng  = "#f28534"
	yelw  = "#e9b143"
	green = "#b0b846"
	aqua  = "#8bba7f"
	blue  = "#80aa9e"
	purp  = "#d3869b"
	solid = "#3c3836"
)

type Seg struct {
	fg, bg     string
	bold, ital bool
	t          string
}

type Line []Seg

func sg(fg, t string) Seg { return Seg{fg: fg, t: t} }
func bd(fg, t string) Seg { return Seg{fg: fg, t: t, bold: true} }
func it(fg, t string) Seg { return Seg{fg: fg, t: t, ital: true} }
func L(s ...Seg) Line     { return Line(s) }
func T(t string) Line     { return L(sg(fg0, t)) }
func M(t string) Line     { return L(sg(grey1, t)) }
func F(t string) Line     { return L(sg(grey0, t)) }
func cat(ls ...[]Seg) Line {
	var out Line
	for _, l := range ls {
		out = append(out, l...)
	}
	return out
}

func tag(bgc, fgc, t string) []Seg {
	return []Seg{{fg: bgc, t: "▐"}, {fg: fgc, bg: bgc, bold: true, t: t}, {fg: bgc, t: "▌"}}
}
func unread(n string) []Seg  { return tag(red, bg0, n) }
func chip(t string) []Seg    { return tag(solid, grey2, t) }
func key(k string) []Seg     { return tag(solid, yelw, k) }
func role(b, c string) []Seg { return tag(c, bg0, b) }
func button(k, label, c string) []Seg {
	kf := bg0
	if c == solid {
		kf = yelw
	}
	return []Seg{{fg: c, t: "▐"}, {fg: kf, bg: c, bold: true, t: " " + k + " "}, {fg: fg1, bg: solid, t: " " + label + " "}, {fg: solid, t: "▌"}}
}

func width(l Line) int {
	w := 0
	for _, s := range l {
		w += ansi.StringWidth(s.t)
	}
	return w
}

func render(l Line, w int, rowBg string) string {
	var b strings.Builder
	used := 0
	for _, s := range l {
		if used >= w {
			break
		}
		t := s.t
		sw := ansi.StringWidth(t)
		if used+sw > w {
			t = ansi.Truncate(t, w-used, "")
			sw = ansi.StringWidth(t)
		}
		st := lg.NewStyle().Foreground(lg.Color(s.fg)).Bold(s.bold).Italic(s.ital)
		bgc := s.bg
		if bgc == "" {
			bgc = rowBg
		}
		if bgc != "" {
			st = st.Background(lg.Color(bgc))
		}
		b.WriteString(st.Render(t))
		used += sw
	}
	if used < w {
		st := lg.NewStyle()
		if rowBg != "" {
			st = st.Background(lg.Color(rowBg))
		}
		b.WriteString(st.Render(strings.Repeat(" ", w-used)))
	}
	return b.String()
}

func right(l Line, r []Seg, w int) Line {
	gap := w - width(l) - width(Line(r))
	if gap < 1 {
		gap = 1
	}
	return cat(l, []Seg{{t: strings.Repeat(" ", gap)}}, r)
}

func center(l Line, w int) Line {
	g := (w - width(l)) / 2
	if g < 0 {
		g = 0
	}
	return cat([]Seg{{t: strings.Repeat(" ", g)}}, l)
}

type Row struct {
	l   Line
	bg  string
	sep bool
}

func R(l Line) Row              { return Row{l: l} }
func Sel(l Line) Row            { return Row{l: l, bg: bg5} }
func Dim(l Line) Row            { return Row{l: l, bg: bg3} }
func Fill(l Line, c string) Row { return Row{l: l, bg: c} }
func Sep() Row                  { return Row{sep: true} }
func Blank() Row                { return Row{} }

func bc(c string) lg.Style { return lg.NewStyle().Foreground(lg.Color(c)) }

func box(w, h int, border string, rows []Row, footer Line) []string {
	b := bc(border)
	out := []string{b.Render("╭" + strings.Repeat("─", w-2) + "╮")}
	for i := 0; i < h-2; i++ {
		if i < len(rows) && rows[i].sep {
			out = append(out, b.Render("├"+strings.Repeat("─", w-2)+"┤"))
			continue
		}
		var r Row
		if i < len(rows) {
			r = rows[i]
		}
		out = append(out, b.Render("│")+render(cat([]Seg{{t: " "}}, r.l), w-2, r.bg)+b.Render("│"))
	}
	if footer == nil {
		out = append(out, b.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	} else {
		fw := width(footer) + 2
		left := max(w-2-fw-2, 0)
		out = append(out, b.Render("╰"+strings.Repeat("─", left))+render(cat([]Seg{{t: " "}}, footer, []Seg{{t: " "}}), fw, "")+b.Render("─╯"))
	}
	return out
}

func plain(rows []Row, w int) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		if r.sep {
			out[i] = bc(line).Render(strings.Repeat("─", w))
			continue
		}
		out[i] = render(r.l, w, r.bg)
	}
	return out
}

func hjoin(cols ...[]string) []string {
	n := 0
	for _, c := range cols {
		n = max(n, len(c))
	}
	out := make([]string, n)
	for i := range out {
		for _, c := range cols {
			if i < len(c) {
				out[i] += c[i]
			}
		}
	}
	return out
}

func vjoin(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func pad(lines []string, w, h int) []string {
	for len(lines) < h {
		lines = append(lines, strings.Repeat(" ", w))
	}
	return lines[:h]
}

func scrimRune(r rune) rune {
	if r >= 0x2500 && r <= 0x259f {
		return ' '
	}
	return r
}

func scrim(base []string) []string {
	out := make([]string, len(base))
	for i, l := range base {
		out[i] = strings.Map(scrimRune, ansi.Strip(l))
	}
	return out
}

func overlay(base []string, modal []string, x, y int) []string {
	s := scrim(base)
	out := make([]string, len(s))
	f := bc(grey0)
	for i, l := range s {
		if i < y || i >= y+len(modal) {
			out[i] = f.Render(l)
			continue
		}
		left := ansi.Truncate(l, x, "")
		mw := ansi.StringWidth(modal[i-y])
		rest := ansi.TruncateLeft(l, x+mw, "")
		out[i] = f.Render(left) + modal[i-y] + f.Render(rest)
	}
	return out
}

func overlayKeep(base []string, modal []string, x, y int) []string {
	out := append([]string(nil), base...)
	for i := range modal {
		l := base[y+i]
		left := ansi.Truncate(l, x, "")
		mw := ansi.StringWidth(modal[i])
		rest := ansi.TruncateLeft(l, x+mw, "")
		out[y+i] = left + modal[i] + rest
	}
	return out
}

func centered(base, modal []string, w, h int) []string {
	mw := ansi.StringWidth(modal[0])
	return overlay(base, modal, (w-mw)/2, (h-len(modal))/2-1)
}

type Msg struct {
	badge     []Seg
	name, via string
	at        string
	body      []Line
	foot      Line
	selected  bool
}

func messages(ms []Msg, w int) []Row {
	var rows []Row
	for i, m := range ms {
		if i > 0 {
			rows = append(rows, Blank())
		}
		head := cat(m.badge, L(sg("", " "), bd(fg1, m.name)))
		if m.via != "" {
			head = cat(head, L(sg(grey0, " · "), sg(grey1, m.via)))
		}
		head = cat(head, L(sg(grey1, "  "+m.at)))
		r := R(head)
		if m.selected {
			r.bg = bg3
		}
		rows = append(rows, r)
		for _, b := range m.body {
			rr := R(cat(L(sg("", "      ")), b))
			if m.selected {
				rr.bg = bg3
			}
			rows = append(rows, rr)
		}
		if m.foot != nil {
			rows = append(rows, R(cat(L(sg("", "      ")), m.foot)))
		}
	}
	return rows
}

func daySep(label string, w int) Row {
	n := (w - len(label) - 2) / 2
	return R(L(sg(line, strings.Repeat("─", n)), bd(grey2, " "+label+" "), sg(line, strings.Repeat("─", w-n-len(label)-2))))
}

func mainPane(w, h int, title Line, sub Line, body []Row, composer Line, focus bool) []string {
	border := bg5
	head := box(w, 5, border, []Row{R(title), Sep(), R(sub)}, nil)
	compH := 3
	if composer == nil {
		compH = 0
	}
	bodyH := h - 5 - compH
	lines := plain(append([]Row{}, body...), w-2)
	for i := range lines {
		lines[i] = " " + lines[i] + " "
	}
	lines = pad(lines, w, bodyH)
	out := vjoin(head, lines)
	if composer != nil {
		cb := box(w-2, 3, bg5, []Row{Fill(composer, solid)}, nil)
		for i := range cb {
			cb[i] = " " + cb[i] + " "
		}
		out = vjoin(out, cb)
	}
	return out
}

func sidebar(w, h int, head []Row, body []Row, footer Line, focus bool) []string {
	border := bg5
	if focus {
		border = aqua
	}
	hb := box(w, len(head)+2, border, head, nil)
	hb = hb[:len(hb)-1]
	rows := append([]Row{Sep()}, body...)
	bb := box(w, h-len(hb)+1, border, rows, footer)
	return vjoin(hb, bb[1:])
}
