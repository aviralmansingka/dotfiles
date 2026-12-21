package main

import (
	"fmt"
	"strings"

	lg "charm.land/lipgloss/v2"
)


func sheet(w int, title string, rows []string, foot string) string {
	es := fg(aqua)
	label := " " + title + " "
	top := es.Render("╭─") + bright.Bold(true).Render(label) + es.Render(strings.Repeat("─", max(0, w-3-lg.Width(label)))+"╮")
	out := []string{top}
	for _, r := range rows {
		out = append(out, es.Render("│")+fit(r, w-2)+es.Render("│"))
	}
	f := " " + foot + " "
	out = append(out, es.Render("╰─")+f+es.Render(strings.Repeat("─", max(0, w-3-lg.Width(f)))+"╯"))
	return strings.Join(out, "\n")
}

func sheetRows(d decision, cur int, checked map[int]bool, w int) []string {
	var rows []string
	rows = append(rows, indent(wrapStyled(bright.Bold(true).Render(d.q), w-2), 1)...)
	n := len(d.opts)
	for i := 0; i <= n && n > 0; i++ {
		label := "Other…"
		if i < n {
			label = d.opts[i].label
		}
		mark := ""
		if d.multi {
			mark = muted.Render("○ ")
			if checked[i] {
				mark = fg(green).Render("● ")
			}
		}
		star := ""
		if i < n && d.opts[i].rec {
			star = fg(yellow).Render("★")
		}
		left := " " + muted.Render(fmt.Sprintf("%d ", i+1)) + mark
		room := w - lg.Width(left) - 3
		r := left + fit(text.Render(label), room) + " " + star
		if i == cur {
			r = sel(r, w)
		}
		rows = append(rows, r)
	}
	if cur >= 0 && cur < n {
		rows = append(rows, " "+faint.Render("↳ ")+muted.Render(d.opts[cur].detail))
	} else if d.ctx != "" {
		rows = append(rows, indent(wrapStyled(muted.Render(d.ctx), w-2), 1)...)
	}
	return rows
}

func sheetLayer(d decision, x, bottom, w, cur int, checked map[int]bool, count string) layer {
	n := len(d.opts)
	foot := hints(fmt.Sprintf("1-%d", n+1), "pick", "⏎", "send")
	if d.multi {
		foot = hints(fmt.Sprintf("1-%d", n), "toggle", "⏎", fmt.Sprintf("send %d", len(checked)))
	}
	if n == 0 {
		foot = hints("⏎", "send", "esc", "later")
	}
	s := sheet(w, "◆ "+count+d.step+" · "+d.asker, sheetRows(d, cur, checked, w-2), foot)
	return layer{x - 1, bottom - strings.Count(s, "\n"), margin(s)}
}

func margin(s string) string {
	ls := strings.Split(s, "\n")
	for i, l := range ls {
		ls[i] = " " + l + " "
	}
	return strings.Join(ls, "\n")
}

func composerRows(w int, lines []string, focused bool, send bool) string {
	edge := bg5
	if focused {
		edge = aqua
	}
	es := fg(edge)
	inner := w - 2
	out := []string{es.Render("╭" + strings.Repeat("─", inner) + "╮")}
	for i, l := range lines {
		tail := ""
		if send && i == len(lines)-1 {
			tail = fg(green).Render("➤ ")
		}
		out = append(out, es.Render("│")+paint(" "+fit(l, inner-1-lg.Width(tail))+tail, inner, solid)+es.Render("│"))
	}
	out = append(out, es.Render("╰"+strings.Repeat("─", inner)+"╯"))
	return strings.Join(out, "\n")
}

func ph(s string) string { return fg(grey2).Render(s) }

func typed(s string) string { return text.Render(s) + cursorBlock() }

func answerChip(d decision) string {
	if len(d.pick) == 0 {
		return chip(green, "✓ prose")
	}
	var parts []string
	for _, p := range d.pick {
		parts = append(parts, fmt.Sprintf("%d · %s", p+1, d.opts[p].label))
	}
	return chip(green, "✓ "+strings.Join(parts, ", "))
}

func recordedThread(w int, d decision) []string {
	in := w - 7
	rows := []string{" " + head(d.role, d.asker, d.at)}
	rows = append(rows, indent(wrapStyled(text.Render(d.q)+"  "+chip(green, "✓ decided")+" "+chip(green, d.step), in), 7)...)
	rows = append(rows, "", " "+head("AVI", "aviral", d.when))
	ans := []string{answerChip(d)}
	if len(d.pick) == 0 {
		ans = append(ans, wrapStyled(text.Render(d.other), in)...)
	}
	if d.note != "" {
		ans = append(ans, wrapStyled(text.Render(d.note), in)...)
	}
	rows = append(rows, indent(ans, 7)...)
	return rows
}

func init() {
	screens["b1-single"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{
			sheetLayer(storage, 100, 36, 39, 1, nil, "1 of 2 · "),
			{100, 37, composerRows(39, []string{ph("note (optional)…")}, true, false)},
		}
	}}
	screens["b2-multi"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{
			sheetLayer(gates, 100, 36, 39, 2, map[int]bool{0: true, 1: true}, "2 of 2 · "),
			{100, 37, composerRows(39, []string{typed("Skip nix here; CI runs it.")}, true, false)},
		}
	}}
	screens["b3-prose"] = screen{"desk-thread", 140, 40, func() []layer {
		c := composerRows(39, []string{text.Render("Nothing waits on you."), typed("Answered ones stay below.")}, true, false)
		return []layer{
			sheetLayer(emptyCopy, 100, 35, 39, -1, nil, ""),
			{100, 36, c},
		}
	}}
	screens["b4-recorded"] = screen{"desk-thread", 140, 40, func() []layer {
		rows := append([]string{""}, recordedThread(41, storageDone)...)
		for len(rows) < 12 {
			rows = append(rows, "")
		}
		return []layer{{99, 25, pad(rows, 41)}}
	}}
	screens["b5-browse"] = screen{"desk-channel", 140, 40, bBrowse(31, 108, 37, "desk")}
	screens["b6-phone-pending"] = screen{"phone-thread", 50, 30, func() []layer {
		return []layer{
			sheetLayer(storage, 7, 26, 42, 1, nil, "1 of 2 · "),
			{7, 27, composerRows(42, []string{ph("note (optional)…")}, true, true)},
		}
	}}
	screens["b7-phone-multi"] = screen{"phone-thread", 50, 30, func() []layer {
		return []layer{
			sheetLayer(gates, 7, 26, 42, 0, map[int]bool{0: true, 1: true}, "2 of 2 · "),
			{7, 27, composerRows(42, []string{typed("Skip nix here; CI runs it.")}, true, true)},
		}
	}}
	screens["b8-phone-recorded"] = screen{"phone-thread", 50, 30, func() []layer {
		rows := recordedThread(44, storageDone)
		for len(rows) < 8 {
			rows = append(rows, "")
		}
		return []layer{{6, 19, pad(rows, 44)}}
	}}
	screens["b9-phone-browse"] = screen{"phone-channel", 50, 30, bBrowse(1, 48, 27, "phone")}
}

func bBrowse(x, w, composerY int, kind string) func() []layer {
	return func() []layer {
		in := w - 2
		var rows []string
		item := func(d decision, open bool, n int) {
			mark := fg(yellow).Render("◆")
			if d.answered() {
				mark = fg(green).Render("✓")
			}
			left := " " + mark + " " + chip(green, d.step) + " "
			right := ""
			if kind == "desk" {
				right = muted.Render(d.asker + " · " + d.at + " ")
			}
			r := left + fit(text.Render(d.q), in-lg.Width(left)-lg.Width(right)) + right
			if open {
				r = sel(r, in)
			}
			rows = append(rows, r)
			if !open {
				return
			}
			body := []string{}
			if kind == "desk" {
				body = append(body, muted.Render("m/dotfiles/holotable-decisions · asked by "+d.asker+" at "+d.at))
			}
			for i, o := range d.opts {
				l := faint.Render(fmt.Sprintf("%d. %s", i+1, o.label))
				if d.picked(i) {
					l = fg(green).Render("✓ ") + bright.Bold(true).Render(fmt.Sprintf("%d. %s", i+1, o.label))
				} else {
					l = "  " + l
				}
				body = append(body, l)
			}
			if d.note != "" {
				body = append(body, wrapStyled(muted.Render("note ")+text.Render(d.note), in-6)...)
			}
			body = append(body, muted.Render("aviral · "+d.when+" · ")+key.Render("o")+muted.Render(" thread"))
			rows = append(rows, indent(body, 5)...)
		}
		rows = append(rows, " "+muted.Render("Waiting"))
		item(gates, false, 0)
		item(emptyCopy, false, 0)
		rows = append(rows, " "+muted.Render("Answered"))
		item(storageDone, true, 0)
		item(keepAsk, false, 0)
		foot := hints("j/k", "move", "⏎", "open/answer", "o", "thread", "esc", "close")
		if kind == "phone" {
			foot = hints("⏎", "open", "o", "thread", "esc", "close")
		}
		s := sheet(w, "◆ Decisions · 2 waiting · 2 answered", rows, foot)
		ls := []layer{{x - 1, composerY - 1 - strings.Count(s, "\n"), margin(s)}}
		ls = append(ls, layer{x, composerY, composerRows(w, []string{fg(aqua).Render("/ ") + typed("holotable")}, true, false)})
		return ls
	}
}
