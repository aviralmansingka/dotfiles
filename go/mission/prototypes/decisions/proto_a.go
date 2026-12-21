package main

import (
	"fmt"
	"strings"

	lg "charm.land/lipgloss/v2"
)


func quote() string {
	return muted.Render("┃ ") + text.Bold(true).Render("captain:") + muted.Render(" S02 · Structured decisions on the bus")
}

func numbered(i int, d decision) string {
	s := fmt.Sprintf("%d. %s", i+1, d.opts[i].label)
	if d.opts[i].rec {
		s += " (Recommended)"
	}
	return s
}

func card(d decision, w int, state string) []string {
	edge, title, right := yellow, "◆ decision · "+d.step, muted.Render("waiting 4m")
	switch state {
	case "docked":
		edge, right = bg5, muted.Render("answering below ↓")
	case "done":
		edge, title, right = green, "✓ decided · "+d.step, muted.Render(d.when)
	}
	in := w - 4
	var rows []string
	rows = append(rows, wrapStyled(tag(yellow, bg0, "@aviral", true)+" "+bright.Render(d.q), in)...)
	if d.ctx != "" && state != "done" {
		rows = append(rows, wrapStyled(muted.Render(d.ctx), in)...)
	}
	if state == "docked" {
		return strings.Split(box(w, title, rows, edge, grey1, right), "\n")
	}
	rows = append(rows, "")
	for i := range d.opts {
		line := "  " + text.Render(numbered(i, d))
		if d.multi {
			line = "  " + muted.Render("[ ] ") + text.Render(numbered(i, d))
		}
		if state == "done" {
			if d.picked(i) {
				line = fg(green).Render("✓ ") + bright.Bold(true).Render(numbered(i, d))
			} else {
				line = "  " + faint.Render(numbered(i, d))
			}
		}
		rows = append(rows, line)
	}
	if len(d.opts) == 0 && state == "done" {
		rows = rows[:len(rows)-1]
		rows = append(rows, "", fg(green).Render("✓ ")+bright.Render(d.other))
	}
	rows = append(rows, "")
	if state == "done" {
		if d.note != "" {
			rows = append(rows, fg(grey1).Render("┃ ")+muted.Render("note ")+text.Render(d.note))
		}
		rows = append(rows, badge("AVI")+" "+bright.Bold(true).Render("aviral")+muted.Render(" answered at "+d.when+" · ")+key.Render("enter")+muted.Render(" the answer post"))
	} else {
		n := len(d.opts)
		if n == 0 {
			rows = append(rows, hints("a", "answer in the composer"))
		} else {
			rows = append(rows, hints("a", "answer", fmt.Sprintf("1-%d", n), "pick here"))
		}
	}
	return strings.Split(box(w, title, rows, edge, edge, right), "\n")
}

func wrapStyled(s string, w int) []string {
	return strings.Split(lg.NewStyle().Width(w).Render(s), "\n")
}

func merged(width int, title string, top, bottom []string, edge string) string {
	es := fg(edge)
	tw := width - 8
	label := " " + title + " "
	out := []string{"  " + es.Render("╭─") + fg(edge).Bold(true).Render(label) + es.Render(strings.Repeat("─", max(0, tw+1-lg.Width(label)))+"╮")}
	for _, l := range top {
		out = append(out, "  "+es.Render("│")+" "+fit(l, tw)+" "+es.Render("│"))
	}
	out = append(out, es.Render("╭─┴"+strings.Repeat("─", width-6)+"┴─╮"))
	for _, l := range bottom {
		out = append(out, es.Render("│")+" "+fit(l, width-4)+" "+es.Render("│"))
	}
	out = append(out, es.Render("╰"+strings.Repeat("─", width-2)+"╯"))
	return strings.Join(out, "\n")
}

func cursorBlock() string { return lg.NewStyle().Background(lg.Color(fgB)).Render(" ") }

func dockTop(d decision, cur int, checked map[int]bool, w int, noteFocus bool) []string {
	var top []string
	top = append(top, wrapStyled(" "+bright.Bold(true).Render(d.q), w)...)
	if d.ctx != "" {
		top = append(top, "")
		top = append(top, wrapStyled(" "+muted.Render(d.ctx), w)...)
	}
	top = append(top, "")
	rows := len(d.opts)
	for i := 0; i < rows+1; i++ {
		label := "Other"
		if i < rows {
			label = numbered(i, d)
		}
		mark := ""
		if d.multi {
			mark = "[ ] "
			if checked[i] {
				mark = "[x] "
			}
		}
		prefix := "  "
		ink := text
		if checked[i] {
			ink = fg(green)
		}
		if i == cur {
			prefix, ink = key.Render("▸ "), key
		}
		line := prefix + ink.Render(mark+label)
		if i == cur && !noteFocus {
			line = sel(line, w)
		}
		top = append(top, line)
		if i < rows && d.opts[i].detail != "" {
			top = append(top, "     "+muted.Render(d.opts[i].detail))
		}
	}
	if d.multi {
		n := len(checked)
		top = append(top, "  "+fg(green).Render(fmt.Sprintf("✓ Submit (%d selected)", n)))
	}
	top = append(top, "")
	return top
}

func dockLayer(d decision, cur int, checked map[int]bool, note string, noteFocus bool) layer {
	w := 138
	top := dockTop(d, cur, checked, w-8, noteFocus)
	n := len(d.opts)
	var h string
	switch {
	case n == 0:
		h = hints("enter", "send", "alt+enter", "newline", "ctrl+p", "explain", "esc", "later")
	case d.multi:
		h = hints("↑↓/jk", "navigate", fmt.Sprintf("1-%d", n), "toggle", "space", "toggle", "tab", "note", "enter", "send", "ctrl+p", "explain", "esc", "later")
	default:
		h = hints("↑↓/jk", "navigate", fmt.Sprintf("1-%d", n), "select", "tab", "note", "enter", "send", "ctrl+p", "explain", "esc", "later")
	}
	top = append(top, " "+h)
	var bottom []string
	switch {
	case n == 0:
		lines := strings.Split(note, "\n")
		for i, l := range lines {
			p := "  "
			if i == 0 {
				p = key.Render("› ")
			}
			if i == len(lines)-1 {
				l += cursorBlock()
			}
			bottom = append(bottom, p+text.Render(l))
		}
	case note != "":
		c := ""
		if noteFocus {
			c = cursorBlock()
		}
		bottom = []string{key.Render("› ") + muted.Render("note ") + text.Render(note) + c}
	default:
		bottom = []string{key.Render("› ") + fg(grey2).Render("note (optional) · tab")}
	}
	edge := yellow
	s := merged(w, "◆ "+d.asker+" asks · "+d.step, top, bottom, edge)
	return layer{1, 40 - strings.Count(s, "\n") - 1, s}
}

func threadMax(d decision, state string) layer {
	rows := []string{" " + head(d.role, d.asker, d.at), "       " + quote()}
	rows = append(rows, indent(card(d, 84, state), 7)...)
	for len(rows) < 18 {
		rows = append(rows, "")
	}
	return layer{0, 19, pad(rows, 140)}
}

func composerMax(placeholder string) layer {
	return layer{1, 37, composer(138, placeholder, "", false)}
}

func init() {
	screens["a1-pending"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{threadMax(storage, "pending"), composerMax("Reply… · a answers the decision above")}
	}}
	screens["a2-single"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{threadMax(storage, "docked"), dockLayer(storage, 1, nil, "Keep the text fallback so mission read still shows the options.", true)}
	}}
	screens["a3-multi"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{threadMax(gates, "docked"), dockLayer(gates, 2, map[int]bool{0: true, 1: true}, "", false)}
	}}
	screens["a4-prose"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{threadMax(emptyCopy, "docked"), dockLayer(emptyCopy, -1, nil, "Nothing waits on you.\nAnswered decisions stay below.", true)}
	}}
	screens["a5-recorded"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{threadMax(storageDone, "done"), composerMax("Reply…")}
	}}
	screens["a6-browse"] = screen{"desk-thread", 140, 40, aBrowse}
}

func aBrowse() []layer {
	side := sel(" "+fg(yellow).Render("◆")+" "+bright.Bold(true).Render("Decisions")+strings.Repeat(" ", 12)+tag(yellow, bg0, "2", true), 28)
	var ls []layer
	ls = append(ls, layer{1, 8, side}, layer{1, 9, strings.Repeat(" ", 28)}, layer{1, 13, fit("   "+text.Render("# holotable-decisions"), 28)})
	ls = append(ls, layer{31, 1, fit(bright.Bold(true).Render("◆ Decisions"), 66)})
	ls = append(ls, layer{31, 3, fit(muted.Render("every mission · 2 waiting · 2 answered"), 66)})
	w := 68
	rule := func(s string) string {
		return " " + muted.Render(s+" ") + fg(line).Render(strings.Repeat("─", w-3-lg.Width(s)))
	}
	row := func(d decision, s bool) string {
		mark := fg(yellow).Render("◆")
		right := muted.Render(d.asker + " · " + d.at)
		if d.answered() {
			mark = fg(green).Render("✓")
			ans := d.other
			if len(d.pick) > 0 {
				ans = d.opts[d.pick[0]].label
				if len(d.pick) > 1 {
					ans += fmt.Sprintf(" +%d", len(d.pick)-1)
				}
			}
			right = muted.Render("→ ") + text.Render(ans)
		}
		cur := "  "
		if s {
			cur = key.Render("▸ ")
		}
		left := cur + mark + " " + chip(green, d.step) + " "
		room := w - lg.Width(left) - lg.Width(right) - 2
		r := left + fit(text.Render(d.q), room) + "  " + right
		if s {
			return sel(r, w)
		}
		return fit(r, w)
	}
	list := []string{
		rule("Waiting"),
		row(gates, false),
		fit("        "+muted.Render("m/dotfiles/holotable-decisions · multi-select · 4 options"), w),
		row(emptyCopy, false),
		fit("        "+muted.Render("m/dotfiles/holotable-decisions · prose"), w),
		"",
		rule("Answered"),
		row(storageDone, true),
		fit("        "+muted.Render("m/dotfiles/holotable-decisions · note: Keep the text fallback…"), w),
		row(keepAsk, false),
		fit("        "+muted.Render("m/dotfiles/holotable-decisions · note: Fewer verbs."), w),
	}
	for len(list) < 32 {
		list = append(list, "")
	}
	ls = append(ls, layer{30, 5, pad(list, w)})
	ls = append(ls, layer{31, 37, composer(67, "/ filter: step:S02 mission: text…", "", false)})
	right := []string{
		" " + bright.Bold(true).Render("Decision") + strings.Repeat(" ", 10) + key.Render("o") + muted.Render(" thread · ") + key.Render("q") + muted.Render(" close"),
		" " + muted.Render("m/dotfiles/holotable-decisions · S02"),
		" " + head("CAP", "captain", "08:33"),
	}
	right = append(right, indent(card(storageDone, 38, "done"), 1)...)
	for len(right) < 35 {
		right = append(right, "")
	}
	ls = append(ls, layer{99, 5, pad(right, 41)})
	return ls
}
