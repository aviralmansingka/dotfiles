package main

import (
	"fmt"
	"strings"

	lg "charm.land/lipgloss/v2"
)


var railItems = []decision{storage, gates, emptyCopy, keepAsk}

var railDone = []decision{gates, emptyCopy, storageDone, keepAsk}

func rail(items []decision, cur int, w int, focused bool) []string {
	rows := []string{muted.Render("Waiting")}
	for i, d := range items {
		if d.answered() && (i == 0 || !items[i-1].answered()) {
			rows = append(rows, "", muted.Render("Answered"))
		}
		mark := fg(yellow).Render("◆")
		when := d.at
		if d.answered() {
			mark, when = fg(green).Render("✓"), d.when
		}
		c := "  "
		if i == cur {
			c = key.Render("▸ ")
		}
		left := c + mark + " " + chip(green, d.step) + " "
		r := left + fit(text.Render(d.short), w-lg.Width(left)-6) + " " + muted.Render(when)
		if i == cur {
			if focused {
				r = sel(r, w)
			} else {
				r = paint(r, w, bg3)
			}
		}
		rows = append(rows, r)
	}
	return rows
}

func detail(d decision, cur int, checked map[int]bool, note []string, w int) []string {
	rows := []string{badge(d.role) + " " + bright.Bold(true).Render(d.asker) + muted.Render(" · "+d.at+" · "+d.step+" · ") + fg(blue).Render("#4")}
	rows = append(rows, "")
	rows = append(rows, wrapStyled(bright.Bold(true).Render(d.q), w)...)
	if d.ctx != "" {
		rows = append(rows, wrapStyled(muted.Render(d.ctx), w)...)
	}
	rows = append(rows, "")
	n := len(d.opts)
	for i := 0; i < n || (n > 0 && i == n && !d.answered()); i++ {
		label, desc := "Other", "type your own answer"
		if i < n {
			label, desc = d.opts[i].label, d.opts[i].detail
		}
		mark := "( )"
		if d.multi {
			mark = "[ ]"
		}
		on := checked[i] || d.picked(i)
		if on {
			mark = map[bool]string{true: "[x]", false: "(•)"}[d.multi]
		}
		markInk := muted
		if on {
			markInk = fg(green)
		}
		c := "  "
		if i == cur {
			c = key.Render("▸ ")
		}
		ink := text
		if d.answered() && !on {
			ink = faint
		}
		if d.answered() && on {
			ink = bright.Bold(true)
		}
		left := c + markInk.Render(mark) + muted.Render(fmt.Sprintf(" %d  ", i+1))
		tagS := ""
		if i < n && d.opts[i].rec {
			tagS = fg(yellow).Render("★ recommended")
		}
		r := left + fit(ink.Render(label), w-lg.Width(left)-lg.Width(tagS)-1) + " " + tagS
		if i == cur {
			r = sel(r, w)
		}
		rows = append(rows, r)
		if i == cur && desc != "" {
			rows = append(rows, "        "+muted.Render(desc))
		}
	}
	rows = append(rows, "")
	if d.answered() {
		if n == 0 {
			rows = append(rows, fg(green).Render("answer ")+text.Render(d.other))
		}
		if d.note != "" {
			rows = append(rows, fg(green).Render("note   ")+text.Render(d.note))
		}
		rows = append(rows, "", badge("AVI")+" "+bright.Bold(true).Render("aviral")+muted.Render(" answered at "+d.when+" · 8m after it was asked · in ")+fg(blue).Render("#6"))
		return rows
	}
	label := "note "
	if n == 0 {
		label = "answer "
	}
	for i, l := range note {
		p := strings.Repeat(" ", lg.Width(label))
		if i == 0 {
			p = key.Render(label)
		}
		if i == len(note)-1 {
			l = text.Render(l) + cursorBlock()
		} else {
			l = text.Render(l)
		}
		rows = append(rows, p+l)
	}
	if len(note) == 0 {
		rows = append(rows, key.Render(label)+fg(grey2).Render("tab to write a note (optional)"))
	}
	return rows
}

func float(items []decision, railCur int, railFocus bool, d decision, cur int, checked map[int]bool, note []string, keys string) layer {
	w, rw := 120, 34
	dw := w - 4 - rw - 3
	l := rail(items, railCur, rw, railFocus)
	waiting := 0
	for _, it := range items {
		if !it.answered() {
			waiting++
		}
	}
	r := detail(d, cur, checked, note, dw)
	h := max(len(l), len(r), 16)
	var body []string
	for i := 0; i < h; i++ {
		a, b := "", ""
		if i < len(l) {
			a = l[i]
		}
		if i < len(r) {
			b = r[i]
		}
		body = append(body, fit(a, rw)+" "+fg(line).Render("│")+" "+fit(b, dw))
	}
	body = append(body, "", keys)
	s := box(w, "Decisions", body, aqua, fgB, muted.Render(fmt.Sprintf("m/dotfiles/holotable-decisions · %d waiting", waiting)))
	return layer{10, max(1, (40-strings.Count(s, "\n"))/2 - 1), s}
}

func init() {
	screens["c1-single"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float(railItems, 0, false, storage, 1, map[int]bool{1: true}, []string{"Keep the text fallback so mission read still shows the options."},
			hints("j/k", "move", "1-4", "pick", "tab", "note", "h", "rail", "enter", "send", "ctrl+p", "explain", "esc", "close"))}
	}}
	screens["c2-multi"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float(railItems, 1, false, gates, 2, map[int]bool{0: true, 1: true}, nil,
			hints("j/k", "move", "space", "toggle", "1-4", "toggle", "tab", "note", "h", "rail", "enter", "send 2", "esc", "close"))}
	}}
	screens["c3-prose"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float(railItems, 2, false, emptyCopy, -1, nil, []string{"Nothing waits on you.", "Answered decisions stay below."},
			hints("enter", "send", "alt+enter", "newline", "h", "rail", "ctrl+p", "explain", "esc", "close"))}
	}}
	screens["c4-browse"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float(railDone, 2, true, storageDone, -1, nil, nil,
			hints("j/k", "move", "l", "detail", "o", "open thread", "y", "yank answer", "esc", "close"))}
	}}
	screens["c5-recorded"] = screen{"desk-thread", 140, 40, cRecorded}
}

func cRecorded() []layer {
	w := 41
	rows := []string{
		"",
		" " + head("CAP", "captain", "08:33"),
		"       " + text.Render("Where should a decision keep"),
		"       " + text.Render("its options?  ") + chip(green, "✓ decided"),
		"       " + fg(green).Render("╰ ✓ ") + bright.Render("A JSON body on the post"),
		"         " + muted.Render("aviral · note: Keep the text…"),
		"",
		" " + head("CAP", "captain", "08:35"),
		"       " + text.Render("Which checks gate the merge for"),
		"       " + text.Render("S03?  ") + chip(yellow, "◆ decision") + " " + chip(green, "S03"),
		"       " + fg(yellow).Render("╰ ◆ waiting on you · ") + key.Render("a") + muted.Render(" answer"),
	}
	strip := " " + fg(yellow).Render("◆ 1 waiting") + muted.Render(" · ") + key.Render("a") + muted.Render(" answer · ") + key.Render("gd") + muted.Render(" all")
	rows = append(rows, "")
	for len(rows) < 11 {
		rows = append(rows, "")
	}
	return []layer{{99, 24, pad(rows, w)}, {99, 36, fit(strip, w)}}
}
