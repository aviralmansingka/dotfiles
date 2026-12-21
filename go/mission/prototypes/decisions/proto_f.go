package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
)

func fStrip(items []decision, cur int, w int) string {
	var parts []string
	for i, d := range items {
		mark := fg(yellow).Render("◆ ")
		if d.answered() {
			mark = fg(green).Render("✓ ")
		}
		s := " " + mark + text.Render(d.step+" "+d.short) + " "
		if i == cur {
			s = paint(s, lg.Width(s), bg5)
		}
		parts = append(parts, s)
	}
	out := strings.Join(parts, faint.Render("│"))
	if lg.Width(out) > w {
		out = fit(out, w-2) + key.Render(" ›")
	}
	return out
}

func fDrawer(x, w, bottom int, items []decision, cur int, body []string, input []string, inputLabel, keys string) layer {
	es := fg(aqua)
	inner := w - 2
	out := []string{es.Render("╭─") + bright.Bold(true).Render(" ◆ Decisions ") + es.Render(strings.Repeat("─", max(0, inner-14))+"╮")}
	row := func(s string) { out = append(out, es.Render("│")+" "+fit(s, inner-2)+" "+es.Render("│")) }
	row(fStrip(items, cur, inner-2))
	out = append(out, es.Render("├"+strings.Repeat("─", inner)+"┤"))
	for _, b := range body {
		row(b)
	}
	if input != nil {
		label := " " + inputLabel + " "
		out = append(out, es.Render("├─")+muted.Render(label)+es.Render(strings.Repeat("─", max(0, inner-1-lg.Width(label)))+"┤"))
		for _, l := range input {
			out = append(out, es.Render("│")+paint(" "+l, inner, solid)+es.Render("│"))
		}
	}
	f := " " + keys + " "
	out = append(out, es.Render("╰─")+f+es.Render(strings.Repeat("─", max(0, inner-1-lg.Width(f)))+"╯"))
	s := strings.Join(out, "\n")
	return layer{x, bottom - strings.Count(s, "\n"), s}
}

func fBody(d decision, cur int, checked map[int]bool, w int) []string {
	r := detail(d, cur, checked, nil, w)
	if !d.answered() {
		r = r[:len(r)-2]
	}
	return r
}

var fItems = []decision{storage, gates, emptyCopy, storageDone, keepAsk}

func init() {
	screens["f1-single"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{fDrawer(1, 138, 39, []decision{storage, gates, emptyCopy, keepAsk}, 0, fBody(storage, 1, map[int]bool{1: true}, 132),
			[]string{typed("Keep the text fallback so mission read still shows the options.")}, "note · optional",
			hints("h/l", "decision", "j/k", "option", "1-4", "pick", "tab", "note", "enter", "send", "esc", "back to reply"))}
	}}
	screens["f2-multi"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{fDrawer(1, 138, 39, []decision{storageDone, gates, emptyCopy, keepAsk}, 1, fBody(gates, 2, map[int]bool{0: true, 1: true}, 132),
			[]string{ph("tab to add a note")}, "2 picked",
			hints("h/l", "decision", "space", "toggle", "1-4", "toggle", "enter", "send 2", "esc", "back to reply"))}
	}}
	screens["f3-prose"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{fDrawer(1, 138, 39, []decision{storageDone, gatesDone, emptyCopy, keepAsk}, 2, fBody(emptyCopy, -1, nil, 132),
			[]string{text.Render("Nothing waits on you."), typed("Answered decisions stay below.")}, "answer",
			hints("h/l", "decision", "enter", "send", "alt+enter", "newline", "esc", "back to reply"))}
	}}
	screens["f4-browse"] = screen{"desk-max", 140, 40, func() []layer {
		return []layer{fDrawer(1, 138, 39, []decision{emptyCopy, storageDone, gatesDone, keepAsk}, 1, detail(storageDone, -1, nil, nil, 132),
			nil, "",
			hints("h/l", "decision", "o", "jump to it in the thread", "y", "yank", "esc", "back to reply"))}
	}}
	screens["f5-phone"] = screen{"phone-thread", 50, 30, func() []layer {
		body := fBody(storage, 1, map[int]bool{1: true}, 44)
		return []layer{fDrawer(0, 50, 29, fItems, 0, body, []string{typed("Keep the text fallback.")}, "note",
			hints("h/l", "next", "1-4", "pick", "⏎", "send"))}
	}}
	screens["f6-phone-browse"] = screen{"phone-thread", 50, 30, func() []layer {
		return []layer{fDrawer(0, 50, 29, []decision{storageDone, keepAsk, gates}, 0, detail(storageDone, -1, nil, nil, 44), nil, "",
			hints("h/l", "next", "o", "thread", "esc", "close"))}
	}}
}
