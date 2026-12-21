package main

import (
	"fmt"
	"strings"

	lg "charm.land/lipgloss/v2"
)

func dRail(items []decision, cur int, w int, focused bool) []string {
	rows := []string{muted.Render("decisions · oldest first"), ""}
	for i, d := range items {
		mark, st := fg(yellow).Render("◆"), fg(yellow).Render("waiting")
		if d.answered() {
			mark, st = fg(green).Render("✓"), muted.Render(d.when)
		}
		c := "  "
		if i == cur {
			c = key.Render("▸ ")
		}
		left := c + mark + " " + muted.Render(d.step) + " "
		r := left + fit(text.Render(d.short), w-lg.Width(left)-8) + " " + fit(st, 7)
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

func answerText(d decision) string {
	if len(d.pick) == 0 {
		return d.other
	}
	var n []string
	for _, p := range d.pick {
		n = append(n, itoa(p+1))
	}
	return strings.Join(n, " ")
}

func dBlock(d decision, w int, mark bool, input string, inputHint string) []string {
	ruleL := muted.Render("─ " + d.step + " · " + d.asker + " · " + d.at + " ")
	rows := []string{ruleL + fg(line).Render(strings.Repeat("─", max(0, w-lg.Width(ruleL))))}
	g := fg(yellow).Render("◆ ")
	if d.answered() {
		g = fg(green).Render("✓ ")
	}
	rows = append(rows, g+bright.Bold(true).Render(d.q))
	if d.ctx != "" && !d.answered() {
		rows = append(rows, "  "+muted.Render(d.ctx))
	}
	for i, o := range d.opts {
		ink := text
		num := muted.Render(fmt.Sprintf("  %d  ", i+1))
		if d.answered() {
			ink = faint
			if d.picked(i) {
				ink = bright.Bold(true)
				num = fg(green).Render(fmt.Sprintf("  %d  ", i+1))
			}
		}
		star := ""
		if o.rec {
			star = fg(yellow).Render(" ★")
		}
		r := num + ink.Render(o.label) + star
		if !d.answered() && o.detail != "" {
			r = fit(r, 44) + muted.Render(o.detail)
		}
		rows = append(rows, r)
	}
	if d.answered() {
		rows = append(rows, fg(green).Render("❯ ")+bright.Render(answerText(d)))
		if d.note != "" {
			rows = append(rows, "  "+muted.Render("# "+d.note))
		}
		rows = append(rows, "  "+faint.Render("aviral · "+d.when))
		return rows
	}
	lines := strings.Split(input, "\n")
	for i, l := range lines {
		p := "  "
		if i == 0 {
			p = key.Render("❯ ")
		}
		if i == len(lines)-1 {
			l = colorInput(l) + cursorBlock()
		} else {
			l = colorInput(l)
		}
		rows = append(rows, paint(p+l, w, solid))
	}
	rows = append(rows, "  "+inputHint)
	return rows
}

func colorInput(s string) string {
	body, note, ok := strings.Cut(s, "#")
	out := bright.Render(body)
	if ok {
		out += muted.Render("#" + note)
	}
	return out
}

func dFloat(items []decision, railCur int, railFocus bool, blocks [][]string, keys string) layer {
	w, rw := 140, 30
	tw := w - 4 - rw - 3
	var tr []string
	for _, b := range blocks {
		tr = append(tr, b...)
		tr = append(tr, "")
	}
	h := 33
	if len(tr) > h {
		tr = tr[len(tr)-h:]
	}
	for len(tr) < h {
		tr = append([]string{""}, tr...)
	}
	l := dRail(items, railCur, rw, railFocus)
	var body []string
	for i := 0; i < h; i++ {
		a := ""
		if i < len(l) {
			a = l[i]
		}
		body = append(body, fit(a, rw)+" "+fg(line).Render("│")+" "+fit(tr[i], tw))
	}
	body = append(body, keys)
	s := box(w, "Decisions", body, aqua, fgB, muted.Render("m/dotfiles/holotable-decisions · like e: rail left, transcript right"))
	_ = tw
	return layer{0, 2, s}
}

var dItems = []decision{keepAsk, storage, gates, emptyCopy}
var dItemsDone = []decision{keepAsk, storageDone, gatesDone, emptyCopy}

func init() {
	tw := 140 - 4 - 30 - 3
	screens["d1-single"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{dFloat(dItems, 1, false, [][]string{
			dBlock(keepAsk, tw, false, "", ""),
			dBlock(storage, tw, true, "2 # Keep the text fallback so mission read still shows the options.", muted.Render("2 = ")+text.Render("A JSON body on the post")+muted.Render(" · 1 more waits below")),
		}, hints("1-3", "pick", "o", "other", "#", "note", "enter", "send", "↑↓", "history", "tab", "rail", "ctrl+p", "explain", "esc", "close"))}
	}}
	screens["d2-multi"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{dFloat([]decision{keepAsk, storageDone, gates, emptyCopy}, 2, false, [][]string{
			dBlock(keepAsk, tw, false, "", ""),
			dBlock(storageDone, tw, false, "", ""),
			dBlock(gates, tw, true, "1 2 # Skip nix here; CI runs it.", muted.Render("1 2 = ")+text.Render("go test ./..., holo-drive tapes")+muted.Render(" · any of 1-4, space or comma between")),
		}, hints("1-4", "list picks", "#", "note", "enter", "send", "tab", "rail", "esc", "close"))}
	}}
	screens["d3-prose"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{dFloat([]decision{keepAsk, storageDone, gatesDone, emptyCopy}, 3, false, [][]string{
			dBlock(storageDone, tw, false, "", ""),
			dBlock(gatesDone, tw, false, "", ""),
			dBlock(emptyCopy, tw, true, "Nothing waits on you.\nAnswered decisions stay below.", muted.Render("prose · alt+enter new line · # starts a note")),
		}, hints("enter", "send", "alt+enter", "newline", "tab", "rail", "ctrl+p", "explain", "esc", "close"))}
	}}
	screens["d4-browse"] = screen{"desk-thread", 140, 40, func() []layer {
		b := dBlock(storageDone, tw, false, "", "")
		for i := range b {
			b[i] = fg(aqua).Render("▌") + b[i]
		}
		return []layer{dFloat(dItemsDone, 1, true, [][]string{
			dBlock(keepAsk, tw, false, "", ""),
			b,
			dBlock(gatesDone, tw, false, "", ""),
		}, hints("j/k", "move", "enter", "jump", "o", "thread", "y", "yank", "/", "search", "r", "re-ask", "esc", "close"))}
	}}
	screens["d5-recorded"] = screen{"desk-thread", 140, 40, func() []layer {
		rows := []string{
			"",
			" " + head("CAP", "captain", "08:33"),
			"       " + text.Render("Where should a decision keep"),
			"       " + text.Render("its options?  ") + chip(green, "✓ decided"),
			"",
			" " + head("AVI", "aviral", "08:41"),
			"       " + fg(green).Render("❯ ") + bright.Render("2 ") + text.Render("A JSON body on the post"),
			"       " + muted.Render("# Keep the text fallback so"),
			"       " + muted.Render("  mission read still shows them."),
			"",
			" " + fg(yellow).Render("◆ 1 waiting") + muted.Render(" · ") + key.Render("a") + muted.Render(" answer · ") + key.Render("gd") + muted.Render(" all"),
		}
		return []layer{{99, 25, pad(rows, 41)}}
	}}
}
