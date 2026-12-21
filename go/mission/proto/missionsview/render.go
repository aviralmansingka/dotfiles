package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
)

func headerLine(ms mission, n int) string {
	l := tMuted.Render(ms.Handle) + tFaint.Render("  ·  ") + trackerLink(ms) + tFaint.Render(" · synced "+ms.Synced)
	r := ""
	if ms.Captain != "" {
		r = tYelw.Render("▐CAP▌") + " " + tText.Render(ms.Captain)
	}
	return right(l, r, n)
}

func verifierDots(s step) string {
	var b strings.Builder
	for _, c := range s.Checks {
		b.WriteString(verdict(c.Verdict))
	}
	return b.String()
}

func stepRow(s step, n int, showChecks bool) string {
	title := stepMark(s.Status) + " " + tMuted.Render(s.ID) + " " + tBright.Render(s.Title)
	status := stepWord(s.Status)
	if s.Status == "running" {
		status += tFaint.Render(" " + itoa(s.Attempt) + "/" + itoa(s.Budget))
	}
	cols := fit(status, 13)
	if showChecks {
		cols += fit(verifierDots(s), 6)
	}
	cols += fit(modelCell(s), 20)
	return fit(title, n-w(cols)-1) + " " + cols
}

func stepHead(n int, showChecks bool) string {
	cols := fit("status", 13)
	if showChecks {
		cols += fit("verif", 6)
	}
	cols += fit("model  now → next", 20)
	return tFaint.Render(fit("  step", n-w(cols)-1) + " " + cols)
}

func gateRow(g gate, n int) string {
	return "   " + fg(cLine).Render("┊ ") + tOrng.Render(g.ID) + " " + tText.Render(fit(g.Question, n-w(gateMark(g.Status))-12)) + " " + gateMark(g.Status)
}

func stepDetail(s step, n int) []string {
	var out []string
	ind := "     "
	out = append(out, ind+tFaint.Render("model   ")+tBright.Render(s.Harness+"·"+s.Model)+tFaint.Render("  configured"))
	if s.RunWith != "" {
		run := tYelw.Render(s.Harness+"·"+s.RunWith) + tFaint.Render("  running now")
		if s.Agent != "" {
			run += tFaint.Render(" · ") + tBlue.Render(s.Agent) + tFaint.Render(" · attempt "+itoa(s.Attempt)+"/"+itoa(s.Budget))
		}
		if s.RunWith != s.Model {
			run += tFaint.Render(" · next attempt uses ") + tBright.Render(s.Model)
		}
		out = append(out, ind+"        "+run)
	}
	if s.Acceptance != "" {
		for i, l := range wrap(s.Acceptance, n-18) {
			lead := tFaint.Render("accept  ")
			if i > 0 {
				lead = "        "
			}
			out = append(out, ind+lead+tText.Render(l))
		}
	}
	for _, c := range s.Checks {
		out = append(out, ind+verdict(c.Verdict)+" "+checkLabel(c))
	}
	if s.Ticket != "" {
		out = append(out, ind+tFaint.Render("sub-issue ")+tLink.Render(s.Ticket))
	}
	return out
}

func stepsBlock(ms mission, n, cur int, focus, expand, showChecks bool) []string {
	out := []string{stepHead(n, showChecks)}
	for i, s := range ms.Steps {
		row := stepRow(s, n, showChecks)
		if i == cur && focus {
			row = sel(row, n, true)
		}
		out = append(out, row)
		if i == cur && expand {
			out = append(out, stepDetail(s, n)...)
		}
		for _, g := range ms.Gates {
			if g.After == s.ID {
				out = append(out, gateRow(g, n))
			}
		}
	}
	return out
}

func goalLines(ms mission, n int) []string {
	var out []string
	for i, l := range wrap(ms.Goal, n-7) {
		lead := tFaint.Render("goal   ")
		if i > 0 {
			lead = "       "
		}
		out = append(out, lead+tText.Render(l))
	}
	return out
}

func modelPopup(m model) []string {
	s := m.sel().Steps[m.step]
	in := 46
	var l []string
	l = append(l, tFaint.Render(" harness"))
	h := " "
	for i, x := range harnesses {
		if i == m.harnCur {
			h += lg.NewStyle().Background(lg.Color(cBg5)).Foreground(lg.Color(cFg)).Bold(true).Render(" "+x+" ") + " "
		} else {
			h += tMuted.Render(" "+x+" ") + " "
		}
	}
	l = append(l, h, "", tFaint.Render(" model"))
	for i, x := range models {
		mark := "  "
		if x.Name == s.Model {
			mark = tGreen.Render("● ")
		}
		row := " " + mark + tBright.Render(fit(x.Name, 6)) + tMuted.Render(x.Note)
		if i == m.modelCur {
			row = sel(row, in, true)
		}
		l = append(l, row)
	}
	l = append(l, "")
	if s.RunWith != "" {
		l = append(l, " "+tYelw.Render("◉ ")+tText.Render(s.Agent+" runs "+s.Harness+"·"+s.RunWith+" now"))
		l = append(l, "   "+tMuted.Render("a change applies from the next attempt"))
	}
	l = append(l, " "+tMuted.Render("writes ")+tText.Render("model:"+models[m.modelCur].Name)+tMuted.Render(" to ")+tLink.Render(s.Ticket))
	l = append(l, "", " "+keys("h/l", "harness", "j/k", "model", "↵", "save", "esc", "cancel"))
	return frame(in+2, len(l)+2, tBold.Render(s.ID+" model"), true, l, "")
}

func pickerPopup(m model) []string {
	in := 50
	var l []string
	for i, p := range projects {
		name := "all projects"
		tr := ""
		if p.Key != "all" {
			name = p.Repo
			if p.Scope != "" {
				name += tFaint.Render(" › ") + tBright.Render(p.Scope)
			}
			tr = tFaint.Render(trackerName(p.Tracker))
		}
		counts := tYelw.Render(itoa(countStatus(p.Key, "running"))+"◉") + " " + tGreen.Render(itoa(countStatus(p.Key, "ready"))+"○") + " " + tOrng.Render(itoa(countStatus(p.Key, "checkpoint"))+"◆")
		row := right(" "+tBright.Render(name)+"  "+tr, counts+" ", in)
		if i == m.pickCur {
			row = sel(row, in, true)
		}
		l = append(l, row)
	}
	l = append(l, "", " "+keys("j/k", "move", "↵", "filter", "[ ]", "cycle without opening"))
	return frame(in+2, len(l)+2, tBold.Render("project"), true, l, "")
}

func diffLine(s string, n int) string {
	switch {
	case strings.HasPrefix(s, "+"):
		return paint(fit(tGreen.Render(s), n), cAddBg)
	case strings.HasPrefix(s, "-"):
		return paint(fit(tRed.Render(s), n), cDelBg)
	}
	return tMuted.Render(s)
}

func diffBlock(m model, n int, compact bool) []string {
	var out []string
	for i, h := range hunks {
		head := tFaint.Render("@@ ") + tBright.Render(h.Where)
		if m.rejected[i] {
			head += tRed.Render("  dropped")
		}
		if i == m.hunk {
			head = sel(tKey.Render("▸ ")+head, n, true)
		} else {
			head = "  " + head
		}
		out = append(out, head)
		for _, l := range h.Lines {
			if m.rejected[i] {
				out = append(out, "  "+tFaint.Render(fit(l, n-2)))
				continue
			}
			out = append(out, "  "+diffLine(l, n-2))
		}
		if !compact {
			for _, l := range wrap(h.Why, n-6) {
				out = append(out, "    "+tMuted.Italic(true).Render(l))
			}
		}
		out = append(out, "")
	}
	return out
}

func youSaid(m model, n int) []string {
	text := m.draft
	if text == "" {
		text = askText
	}
	out := []string{tGreen.Render("▐AVI▌") + " " + tBright.Render("aviral") + tFaint.Render("  now")}
	for _, l := range wrap(text, n-2) {
		out = append(out, "  "+tText.Render(l))
	}
	return out
}

func captainSaid(ms mission, n int) []string {
	out := []string{tYelw.Render("▐CAP▌") + " " + tBright.Render(ms.Captain) + tFaint.Render("  now")}
	msg := "Attempt 1 failed TestConflict, and attempt 2 is failing it the same way: neither agrees on what \"reverted\" means. I propose three spec changes. Nothing changes until you accept; on accept I write sub-issue " + "#915" + " and add C03 to " + ms.Ticket + "."
	for _, l := range wrap(msg, n-2) {
		out = append(out, "  "+tText.Render(l))
	}
	return out
}

func composer(m model, n int, who string) []string {
	text := m.draft
	cursor := lg.NewStyle().Background(lg.Color(cYelw)).Render(" ")
	box := lg.NewStyle().Background(lg.Color(cSolid))
	lines := wrap(text, n-6)
	var out []string
	for i, l := range lines {
		lead := "   "
		if i == 0 {
			lead = tKey.Render(" › ")
		}
		if i == len(lines)-1 {
			l = tBright.Render(l) + cursor
		} else {
			l = tBright.Render(l)
		}
		out = append(out, paint(fit(lead+l, n), cSolid))
	}
	if text == "" {
		out = []string{paint(fit(tKey.Render(" › ")+cursor+tFaint.Render(" ask "+who+" to change this mission…"), n), cSolid)}
	}
	_ = box
	return out
}

func acceptedNote(ms mission, n int, kept int) []string {
	return []string{
		tGreen.Render("✓ ") + tBright.Render("spec updated") + tMuted.Render(" · "+itoa(kept)+" of 3 changes · revision 14 → 15"),
		"  " + tMuted.Render("wrote ") + tLink.Render("#915") + tMuted.Render(" body and labels, created ") + tLink.Render("#931") + tMuted.Render(" C03"),
		"  " + tMuted.Render("S03 attempt 2 keeps running on base; attempt 3 starts on ") + tBright.Render("big"),
	}
}

func keptCount(m model) int {
	n := 0
	for i := range hunks {
		if !m.rejected[i] {
			n++
		}
	}
	return n
}

var activity = []string{
	"12:04  trooper-4  S03 attempt 2 started on claude·base",
	"12:03  you        S03 model base → big (from next attempt)",
	"11:58  check      S03 go test ./internal/app/trackersync/... failed: TestConflict",
	"11:20  you        accepted C01 · \"granular enough\"",
}

func activityBlock(n int) []string {
	out := []string{tFaint.Render("recent")}
	for _, a := range activity {
		out = append(out, tMuted.Render(fit(a[:7], 7))+tBlue.Render(fit(strings.TrimSpace(a[7:17]), 11))+tText.Render(fit(a[18:], n-18)))
	}
	return out
}
