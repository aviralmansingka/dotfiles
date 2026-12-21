package main

import (
	"strings"
)

func gPrompt(input, hint string, w int) []string {
	var rows []string
	lines := strings.Split(input, "\n")
	for i, l := range lines {
		p := "  "
		if i == 0 {
			p = key.Render("❯ ")
		}
		body := colorInput(l)
		if l == "" && len(lines) == 1 {
			body = ph("2 · 1 2 · o your own · # note")
		}
		if i == len(lines)-1 {
			body += cursorBlock()
		}
		rows = append(rows, paint(p+body, w, solid))
	}
	return append(rows, "  "+hint)
}

func gHistory(blocks [][]string, h int) []string {
	var tr []string
	for _, b := range blocks {
		tr = append(tr, b...)
		tr = append(tr, "")
	}
	if len(tr) > h {
		tr = tr[len(tr)-h:]
	}
	return tr
}

func gRight(tab int, body []string, prompt []string) []string {
	r := []string{tabs([]string{"Question", "Context 3", "History 3"}, tab), ""}
	r = append(r, body...)
	if prompt == nil {
		return r
	}
	for len(r) < 26-len(prompt) {
		r = append(r, "")
	}
	r = r[:26-len(prompt)]
	return append(r, prompt...)
}

func pendingBody(d decision, cur int, checked map[int]bool, w int) []string {
	r := detail(d, cur, checked, nil, w)
	return r[:len(r)-2]
}

func init() {
	const w, rw = 124, 38
	dw := w - 4 - rw - 3
	float := func(cur string, railFocus bool, groups []group, answered int, right []string, keys, title string) layer {
		return eFloat(8, 3, w, rw, "Decisions", muted.Render(title), eRail(groups, cur, rw, railFocus, answered), right, 27, keys)
	}
	all := muted.Render("every mission · 4 waiting")
	_ = all
	screens["g1-single"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float("holotable-decisionsS02where options live", false, eGroups, 3,
			gRight(0, pendingBody(storage, 1, map[int]bool{1: true}, dw),
				gPrompt("2 # Keep the text fallback so mission read still shows the options.", muted.Render("2 = ")+text.Render("A JSON body on the post")+muted.Render(" · j/k and 1-4 fill the prompt too"), dw)),
			hints("j/k", "option", "1-4", "pick", "#", "note", "enter", "send", "[ ]", "tabs", "h", "rail", "ctrl+p", "explain", "esc", "close"),
			"every mission · 4 waiting")}
	}}
	screens["g2-multi-context"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float("holotable-decisionsS03merge gates", false, eGroups, 3,
			gRight(1, contextRows(dw),
				gPrompt("1 2 # Skip nix here; CI runs it.", muted.Render("1 2 = ")+text.Render("go test ./..., holo-drive tapes")+muted.Render(" · multi-select, any of 1-4"), dw)),
			hints("[ ]", "tabs", "1-4", "toggle", "#", "note", "enter", "send 2", "h", "rail", "esc", "close"),
			"every mission · 4 waiting")}
	}}
	screens["g3-prose"] = screen{"desk-thread", 140, 40, func() []layer {
		return []layer{float("holotable-decisionsS02empty view copy", false, eGroups, 3,
			gRight(0, pendingBody(emptyCopy, -1, nil, dw),
				gPrompt("Nothing waits on you.\nAnswered decisions stay below.", muted.Render("prose · alt+enter new line · # starts a note"), dw)),
			hints("enter", "send", "alt+enter", "newline", "[ ]", "tabs", "h", "rail", "ctrl+p", "explain", "esc", "close"),
			"every mission · 4 waiting")}
	}}
	screens["g4-history-while-answering"] = screen{"desk-thread", 140, 40, func() []layer {
		hist := gHistory([][]string{dBlock(keepAsk, dw, false, "", ""), dBlock(storageDone, dw, false, "", "")}, 19)
		return []layer{float("holotable-decisionsS03merge gates", false,
			[]group{{"holotable-decisions", []decision{gates, emptyCopy}}, {"pi-harness", []decision{retry}}}, 4,
			gRight(2, hist, gPrompt("1 2", muted.Render("1 2 = ")+text.Render("go test ./..., holo-drive tapes")+muted.Render(" · the prompt stays while you read"), dw)),
			hints("[ ]", "tabs", "j/k", "scroll", "enter", "send 2", "h", "rail", "esc", "close"),
			"every mission · 3 waiting")}
	}}
	screens["g5-browse"] = screen{"desk-thread", 140, 40, func() []layer {
		b := dBlock(storageDone, dw-1, false, "", "")
		for i := range b {
			b[i] = fg(aqua).Render("▌") + b[i]
		}
		groups := []group{
			{"holotable-decisions", []decision{emptyCopy, keepAsk, storageDone, gatesDone}},
			{"pi-harness", []decision{retry}},
		}
		hist := gHistory([][]string{dBlock(keepAsk, dw, false, "", ""), b, dBlock(gatesDone, dw, false, "", "")}, 26)
		return []layer{float("holotable-decisionsS02where options live", true, groups, 0,
			gRight(2, hist, nil),
			hints("j/k", "move", "A", "hide answered", "o", "thread", "y", "yank", "/", "search", "esc", "close"),
			"every mission · answered shown")}
	}}
	screens["g6-recorded"] = screens["d5-recorded"]
	screens["g7-phone-answer"] = screen{"phone-thread", 50, 30, func() []layer {
		body := pendingBody(storage, 1, map[int]bool{1: true}, 44)
		p := gPrompt("2 # Keep the text fallback.", muted.Render("2 = A JSON body on the post"), 46)
		return []layer{fDrawer(0, 50, 29, fItems, 0, append(body, p[len(p)-1]), []string{key.Render("❯ ") + colorInput("2 # Keep the text fallback.") + cursorBlock()}, "answer",
			hints("h/l", "next", "1-4", "pick", "⏎", "send"))}
	}}
	screens["g8-phone-history"] = screen{"phone-thread", 50, 30, func() []layer {
		hist := gHistory([][]string{dBlock(keepAsk, 44, false, "", ""), dBlock(storageDone, 44, false, "", "")}, 17)
		body := append([]string{tabs([]string{"Question", "Context", "History"}, 2), ""}, hist...)
		return []layer{fDrawer(0, 50, 29, []decision{gates, emptyCopy, storageDone, keepAsk}, 0, body, []string{key.Render("❯ ") + ph("1 2 # note")}, "answer S03",
			hints("[ ]", "tabs", "h/l", "next", "⏎", "send"))}
	}}
}
