package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
)

var retry = decision{
	step: "S04", short: "retry budget",
	q:   "How many times may a trooper retry a flaky tape?",
	ctx: "Each retry costs about 4m of runner time.",
	opts: []opt{
		{label: "Never; fail fast"},
		{label: "Once", rec: true},
		{label: "Three times"},
	},
	asker: "captain", role: "CAP", at: "08:20",
}

type group struct {
	mission string
	items   []decision
}

func eRail(groups []group, cur string, w int, focused bool, answered int) []string {
	var rows []string
	for _, g := range groups {
		n := 0
		for _, d := range g.items {
			if !d.answered() {
				n++
			}
		}
		rows = append(rows, fg(grey2).Render("▾ ")+bright.Bold(true).Render(g.mission)+" "+tag(yellow, bg0, itoa(n), true))
		for _, d := range g.items {
			mark := fg(yellow).Render("◆")
			if d.answered() {
				mark = fg(green).Render("✓")
			}
			id := g.mission + d.step + d.short
			c := "  "
			if id == cur {
				c = key.Render("▸ ")
			}
			left := c + mark + " " + chip(green, d.step) + " "
			r := left + fit(text.Render(d.short), w-lg.Width(left)-6) + " " + muted.Render(d.at)
			if id == cur {
				if focused {
					r = sel(r, w)
				} else {
					r = paint(r, w, bg3)
				}
			}
			rows = append(rows, r)
		}
		rows = append(rows, "")
	}
	if answered == 0 {
		rows = append(rows, fg(grey2).Render("▾ ")+muted.Render("answered shown · ")+key.Render("A")+muted.Render(" hide"))
		return rows
	}
	rows = append(rows, fg(grey2).Render("▸ ")+muted.Render("answered · "+itoa(answered)+" · ")+key.Render("A")+muted.Render(" show"))
	return rows
}

func tabs(names []string, cur int) string {
	var out []string
	for i, n := range names {
		if i == cur {
			out = append(out, tag(aqua, bg0, " "+n+" ", true))
		} else {
			out = append(out, muted.Render(" "+n+" "))
		}
	}
	return strings.Join(out, " ")
}

func contextRows(w int) []string {
	rows := []string{muted.Render("the 3 posts before it in m/dotfiles/holotable-decisions · S03"), ""}
	msg := func(role, name, at string, body ...string) {
		rows = append(rows, head(role, name, at))
		for _, b := range body {
			rows = append(rows, indent(wrapStyled(text.Render(b), w-6), 6)...)
		}
		rows = append(rows, "")
	}
	msg("T01", "trooper-1", "08:31", "S03 green locally: go test ./... 87s.")
	msg("T01", "trooper-1", "08:33", "holo-drive tapes pass but take 4m; nix flake check hit a cold store, 11m and counting.")
	msg("CAP", "captain", "08:35", "Asking aviral which of these gate the merge.")
	return rows
}

func answerBox(w int, label string, lines []string, focused bool) []string {
	edge := bg5
	if focused {
		edge = aqua
	}
	es := fg(edge)
	out := []string{es.Render("╭─ ") + muted.Render(label) + " " + es.Render(strings.Repeat("─", max(0, w-5-lg.Width(label)))+"╮")}
	for _, l := range lines {
		out = append(out, es.Render("│")+paint(" "+l, w-2, solid)+es.Render("│"))
	}
	out = append(out, es.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return out
}

func eFloat(x, y, w, rw int, title, right string, left, rightRows []string, h int, keys string) layer {
	dw := w - 4 - rw - 3
	var body []string
	for i := 0; i < h; i++ {
		a, b := "", ""
		if i < len(left) {
			a = left[i]
		}
		if i < len(rightRows) {
			b = rightRows[i]
		}
		body = append(body, fit(a, rw)+" "+fg(line).Render("│")+" "+fit(b, dw))
	}
	body = append(body, "", keys)
	return layer{x, y, box(w, title, body, aqua, fgB, right)}
}

var eGroups = []group{
	{"holotable-decisions", []decision{storage, gates, emptyCopy}},
	{"pi-harness", []decision{retry}},
}

func eDetail(d decision, tab int, cur int, checked map[int]bool, ans []string, dw int, ansLabel string) []string {
	r := []string{tabs([]string{"Question", "Context 3", "History 2"}, tab), ""}
	if tab == 1 {
		r = append(r, contextRows(dw)...)
	} else {
		r = append(r, detail(d, cur, checked, nil, dw)...)
		r = r[:len(r)-1]
	}
	for len(r) < 21 {
		r = append(r, "")
	}
	if ans != nil {
		r = append(r, answerBox(dw, ansLabel, ans, true)...)
	}
	return r
}

func init() {
	const w, rw = 124, 38
	dw := w - 4 - rw - 3
	screens["e1-single"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{eFloat(8, 3, w, rw, "Decisions", muted.Render("every mission · 4 waiting"),
			eRail(eGroups, "holotable-decisionsS02where options live", rw, false, 3),
			eDetail(storage, 0, 1, map[int]bool{1: true}, []string{typed("Keep the text fallback so mission read still shows the options.")}, dw, "note · optional"),
			27, hints("j/k", "move", "1-4", "pick", "[ ]", "tabs", "tab", "note", "h", "rail", "enter", "send", "esc", "close"))}
	}}
	screens["e2-context"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{eFloat(8, 3, w, rw, "Decisions", muted.Render("every mission · 4 waiting"),
			eRail(eGroups, "holotable-decisionsS03merge gates", rw, false, 3),
			eDetail(gates, 1, 0, map[int]bool{0: true, 1: true}, []string{fg(green).Render("● 1 go test ./...  ● 2 holo-drive tapes") + muted.Render("  · ") + text.Render("Skip nix here; CI runs it.") + cursorBlock()}, dw, "2 picked · note"),
			27, hints("[ ]", "tabs", "1-4", "toggle", "tab", "note", "enter", "send 2", "esc", "close"))}
	}}
	screens["e3-prose"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{eFloat(8, 3, w, rw, "Decisions", muted.Render("every mission · 4 waiting"),
			eRail(eGroups, "holotable-decisionsS02empty view copy", rw, false, 3),
			eDetail(emptyCopy, 0, -1, nil, []string{text.Render("Nothing waits on you."), typed("Answered decisions stay below.")}, dw, "answer"),
			27, hints("enter", "send", "alt+enter", "newline", "[ ]", "tabs", "h", "rail", "esc", "close"))}
	}}
	screens["e4-browse"] = screen{"desk-thread", 140, 40, func() []layer {
		groups := []group{
			{"holotable-decisions", []decision{gates, emptyCopy, storageDone, keepAsk}},
			{"pi-harness", []decision{retry}},
		}
		r := []string{tabs([]string{"Question", "Context 3", "History 2"}, 0), ""}
		r = append(r, detail(storageDone, -1, nil, nil, dw)...)
		return []layer{eFloat(8, 3, w, rw, "Decisions", muted.Render("every mission · answered shown"),
			eRail(groups, "holotable-decisionsS02where options live", rw, true, 0), r,
			27, hints("j/k", "move", "A", "hide answered", "o", "thread", "y", "yank", "esc", "close"))}
	}}
	screens["e5-phone-list"] = screen{"phone-channel", 50, 30, func() []layer {
		l := eRail(eGroups, "holotable-decisionsS02where options live", 44, true, 3)
		for len(l) < 23 {
			l = append(l, "")
		}
		l = append(l, hints("⏎", "open", "j/k", "move", "esc", "close"))
		return []layer{{0, 1, box(50, "◆ Decisions", l, aqua, fgB, muted.Render("4 waiting"))}}
	}}
	screens["e6-phone-detail"] = screen{"phone-channel", 50, 30, func() []layer {
		r := []string{key.Render("‹ ") + muted.Render("Decisions · holotable-decisions"), tabs([]string{"Question", "Context", "History"}, 0), ""}
		r = append(r, detail(storage, 1, map[int]bool{1: true}, nil, 44)...)
		r = r[:len(r)-1]
		for len(r) < 20 {
			r = append(r, "")
		}
		r = append(r, answerBox(44, "note · optional", []string{typed("Keep the text fallback.")}, true)...)
		r = append(r, hints("1-4", "pick", "⏎", "send", "‹", "back"))
		return []layer{{0, 1, box(50, "◆ S02 · captain", r, aqua, fgB, muted.Render("1 of 4"))}}
	}}
}
