package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
)

func treeSidebar(m model, height int) []string {
	const in = 28
	var body []string
	body = append(body, " "+tText.Render("@ Inbox"), " "+tText.Render("↳ Tags"), right(" "+tText.Render("◉ Tasks"), tMuted.Render("6")+" ", in))
	body = append(body, right(" "+tBright.Render("◆ Missions"), tMuted.Render("9")+" ", in))
	for i, p := range projects[1:] {
		pi := i + 1
		name := p.Repo
		if p.Scope != "" {
			name += " › " + p.Scope
		}
		open := pi == m.proj
		arrow := tFaint.Render("▸ ")
		if open {
			arrow = tGreen.Render("▾ ")
		}
		row := right("   "+arrow+tBright.Render(name), tFaint.Render(itoa(len(inProject(p.Key))))+" ", in)
		body = append(body, row)
		if !open {
			continue
		}
		for j, ms := range inProject(p.Key) {
			r := "     " + missionIcon(ms.Status) + " " + tText.Render(ms.Title)
			if j == m.cur {
				r = sel(r, in, m.mode == browse && m.focus == 0)
			}
			body = append(body, r)
		}
	}
	head := []string{" " + tBold.Render("holotable"), " " + pill("AVI", cGreen) + " " + tText.Render("aviral"), ""}
	bc := fg(cBg5)
	out := []string{bc.Render("╭" + strings.Repeat("─", in) + "╮")}
	for _, l := range head {
		out = append(out, bc.Render("│")+fit(l, in)+bc.Render("│"))
	}
	out = append(out, bc.Render("├"+strings.Repeat("─", in)+"┤"))
	for i := 0; i < height-6; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		out = append(out, bc.Render("│")+fit(l, in)+bc.Render("│"))
	}
	out = append(out, bc.Render("╰"+strings.Repeat("─", 19)+" ")+tMuted.Render("? help")+bc.Render(" ─╯"))
	return out
}

func h1(s string) string { return tBold.Render(s) }
func h2(s string) string { return tGreen.Bold(true).Render(s) }

func mark(changed bool) string {
	if changed {
		return tYelw.Render("▌")
	}
	return " "
}

func ins(s string, n int) string { return paint(fit(tGreen.Render(s), n), cAddBg) }
func del(s string, n int) string {
	return paint(fit(fg(cRed).Strikethrough(true).Render(s), n), cDelBg)
}

func docC(m model, n int) []string {
	ms := m.sel()
	tracked := m.mode == proposal
	done := m.mode == accepted
	var out []string
	out = append(out, " "+tFaint.Render(projectCrumbPlain(projectOf(ms.Project))+" › "+strings.Split(ms.Handle, "/")[1]))
	out = append(out, " "+h1(ms.Title))
	meta := missionMark(ms.Status) + tFaint.Render(" · ") + trackerLink(ms) + tFaint.Render(" "+trackerName(ms.Tracker)+" · rev 14 · synced "+ms.Synced)
	if done {
		meta = missionMark(ms.Status) + tFaint.Render(" · ") + trackerLink(ms) + tFaint.Render(" "+trackerName(ms.Tracker)+" · ") + tGreen.Render("rev 15") + tFaint.Render(" · synced now")
	}
	if ms.Captain != "" {
		meta += tFaint.Render(" · ") + tYelw.Render(ms.Captain)
	}
	out = append(out, " "+meta, "")
	out = append(out, " "+h2("Goal"))
	for _, l := range wrap(ms.Goal, n-4) {
		out = append(out, "  "+tText.Render(l))
	}
	out = append(out, "", " "+right(h2("Steps"), tFaint.Render("model  now → next")+" ", n-2))
	for i, s := range ms.Steps {
		hl := i == m.step && m.focus == 1
		head := stepMark(s.Status) + " " + tMuted.Render(s.ID) + " " + tBright.Bold(true).Render(s.Title)
		mc := modelCell(s)
		if done && s.ID == "S03" {
			mc = tMuted.Render(fit(s.Harness, 7)) + tYelw.Render(s.RunWith) + tFaint.Render(" → ") + tBright.Render(s.Model)
		}
		row := right(head, mc+" ", n-2)
		if hl && m.mode == browse {
			row = sel(row, n-2, true)
		}
		out = append(out, " "+row)
		if m.mode == modelEdit && i == m.step {
			out = append(out, inlineModel(m, s, n)...)
		}
		show := ms.Status != "done" && (s.Status != "passed" || hl)
		if s.Acceptance != "" && show {
			if tracked && s.ID == "S03" && !m.rejected[1] {
				for _, l := range wrap("accept: "+s.Acceptance, n-8) {
					out = append(out, mark(true)+"    "+del(l, n-6))
				}
				for _, l := range wrap("accept: "+strings.TrimPrefix(hunks[1].Lines[1], "+ ")+" "+strings.TrimPrefix(hunks[1].Lines[2], "+ "), n-8) {
					out = append(out, mark(true)+"    "+ins(l, n-6))
				}
			} else if done && s.ID == "S03" && !m.rejected[1] {
				for _, l := range wrap("accept: A step edit lands on the bus within one poll. An edit to a running step is refused, and the issue body is restored byte for byte.", n-8) {
					out = append(out, "     "+tMuted.Render(l))
				}
			} else {
				for _, l := range wrap("accept: "+s.Acceptance, n-8) {
					out = append(out, "     "+tMuted.Render(l))
				}
			}
		}
		if show || s.Status == "passed" {
			var cs []string
			for _, c := range s.Checks {
				cs = append(cs, verdict(c.Verdict)+" "+checkLabel(c))
			}
			if s.Status == "passed" && !hl {
				line := "     " + strings.Join(cs, "   ")
				out = append(out, fit(line, n))
			} else {
				for _, c := range cs {
					out = append(out, "     "+c)
				}
			}
			if (tracked || done) && s.ID == "S03" && !m.rejected[0] {
				c := tFaint.Render("· ") + tFaint.Render("$ ") + tText.Render("go test -run TestRefusedEditReverts ./internal/app/trackersync/...")
				if tracked {
					out = append(out, mark(true)+"    "+ins("+ $ go test -run TestRefusedEditReverts ./internal/app/trackersync/...", n-6))
					out = append(out, mark(true)+"    "+del("attempts 3", 10)+" "+ins("attempts 4", 10))
				} else {
					out = append(out, "     "+c)
				}
			}
		}
		for _, g := range ms.Gates {
			if g.After == s.ID {
				q := tOrng.Render("◆ "+g.ID) + " " + tText.Render(g.Question) + "  " + gateMark(g.Status)
				if g.Status == "accepted" {
					q += tFaint.Render(" by aviral")
				}
				if g.Status == "pending" {
					q += "  " + keys("A", "approve", "V", "changes")
				}
				out = append(out, "   "+q)
			}
		}
		if s.ID == "S03" && !m.rejected[2] {
			if tracked {
				out = append(out, mark(true)+"  "+ins("◆ C03 Does a refused edit restore the issue exactly?", n-4))
			}
			if done {
				out = append(out, "   "+tOrng.Render("◆ C03")+" "+tText.Render("Does a refused edit restore the issue exactly?")+"  "+gateMark("not_reached"))
			}
		}
	}
	return out
}

func projectCrumbPlain(p project) string {
	if p.Scope == "" {
		return p.Repo
	}
	return p.Repo + " › " + p.Scope
}

func inlineModel(m model, s step, n int) []string {
	var out []string
	h := "     " + tFaint.Render("harness ")
	for i, x := range harnesses {
		if i == m.harnCur {
			h += lg.NewStyle().Background(lg.Color(cBg5)).Foreground(lg.Color(cFg)).Bold(true).Render(" "+x+" ") + " "
		} else {
			h += tMuted.Render(" "+x+" ") + " "
		}
	}
	out = append(out, h)
	for i, x := range models {
		dot := "  "
		if x.Name == s.Model {
			dot = tGreen.Render("● ")
		}
		lead := "     " + tFaint.Render("model   ")
		if i > 0 {
			lead = "             "
		}
		row := dot + tBright.Render(fit(x.Name, 6)) + tMuted.Render(x.Note)
		if i == m.modelCur {
			row = paint(fit(dot+tBright.Bold(true).Render(fit(x.Name, 6))+tText.Render(x.Note), 40), cBg5)
		}
		out = append(out, lead+row)
	}
	if s.RunWith != "" {
		out = append(out, "     "+tYelw.Render("◉ ")+tMuted.Render(s.Agent+" stays on "+s.Harness+"·"+s.RunWith+"; attempt "+itoa(s.Attempt+1)+" uses the new model"))
	}
	out = append(out, "     "+keys("h/l", "harness", "j/k", "model", "↵", "write to "+s.Ticket, "esc", "cancel"))
	return out
}

func agentPanel(m model, n, h int) []string {
	ms := m.sel()
	var l []string
	switch m.mode {
	case compose, proposal, accepted:
		l = append(l, youSaid(m, n-2)...)
		l = append(l, "")
		if m.mode == compose {
			break
		}
		l = append(l, captainSaid(ms, n-2)...)
		l = append(l, "")
		if m.mode == accepted {
			for _, x := range acceptedNote(ms, n-2, keptCount(m)) {
				for _, y := range wrap(x, n+40) {
					l = append(l, y)
				}
			}
			break
		}
		l = append(l, tFaint.Render("CHANGES IN THE DOC"))
		for i, hk := range hunks {
			mk := tGreen.Render("✓ ")
			if m.rejected[i] {
				mk = tRed.Render("✗ ")
			}
			r := mk + tText.Render(hk.Where)
			if i == m.hunk {
				r = sel(r, n-2, true)
			}
			l = append(l, r)
			for _, w := range wrap(hk.Why, n-6) {
				l = append(l, "    "+tMuted.Italic(true).Render(w))
			}
		}
	default:
		l = append(l, tYelw.Render("▐CAP▌")+" "+tBright.Render(ms.Captain)+tFaint.Render("  12:05"))
		for _, x := range wrap("S03 failed TestConflict on attempt 1 and is retrying on base. I can propose a spec change if you want a tighter acceptance.", n-4) {
			l = append(l, "  "+tText.Render(x))
		}
		l = append(l, "")
		l = append(l, tFaint.Render("SUGGESTED"))
		for _, x := range []string{"Tighten S03 acceptance", "Move S05 to pi·base", "Add a checkpoint before S04"} {
			l = append(l, tKey.Render("› ")+tText.Render(x))
		}
	}
	body := pad(l, h-2-3, n-2)
	var comp []string
	if m.mode == compose {
		comp = composer(m, n-2, ms.Captain)
	} else {
		comp = []string{paint(fit(tKey.Render(" › ")+tFaint.Render("ask "+ms.Captain+" to change this mission…"), n-2), cSolid)}
	}
	body = append(body[:h-2-1-len(comp)], append([]string{""}, comp...)...)
	foot := ""
	if m.mode == proposal {
		foot = keys("A", "accept", "d", "drop", "x", "discard")
	}
	return frame(n, h, tBold.Render("m/"+strings.Split(ms.Handle, "/")[1])+tFaint.Render(" · edit with captain"), m.mode != browse && m.mode != modelEdit, body, foot)
}

func viewC(m model) []string {
	if m.width < 80 {
		return phoneC(m)
	}
	H := m.high
	side := treeSidebar(m, H)
	aw := 46
	dw := m.width - 30 - aw
	foot := keys("j/k", "step", "m", "model", "E", "ask captain", "o", "issue")
	if m.focus == 0 {
		foot = keys("j/k", "mission", "tab", "doc", "↵", "expand project", "E", "ask captain")
	}
	doc := frame(dw, H, "", m.focus == 1 && m.mode == browse || m.mode == modelEdit, docC(m, dw-2), foot)
	return hjoin(side, doc, agentPanel(m, aw, H))
}

func phoneC(m model) []string {
	W, H := m.width, m.high
	ms := m.sel()
	doc := docC(m, W-2)
	if m.mode == proposal || m.mode == accepted {
		sheetH := 13
		start := 1
		for i, l := range doc {
			if strings.Contains(l, "S03") {
				start = i
				break
			}
		}
		top := frame(W, H-sheetH, tBold.Render(ms.Title), false, doc[start:], "")
		var l []string
		l = append(l, tYelw.Render("▐CAP▌")+" "+tBright.Render(ms.Captain)+tMuted.Render(" proposes 3 changes"))
		if m.mode == accepted {
			for _, x := range acceptedNote(ms, W-4, keptCount(m)) {
				l = append(l, x)
			}
		} else {
			for i, hk := range hunks {
				mk := tGreen.Render("✓ ")
				if m.rejected[i] {
					mk = tRed.Render("✗ ")
				}
				r := mk + tText.Render(hk.Where)
				if i == m.hunk {
					r = sel(r, W-4, true)
				}
				l = append(l, r)
			}
			l = append(l, "", tMuted.Render("changes are marked ")+tYelw.Render("▌")+tMuted.Render(" in the doc"))
		}
		sheet := frame(W, sheetH, tBold.Render("captain"), true, l, keys("A", "accept", "d", "drop", "x", "no"))
		return append(top, sheet...)
	}
	return frame(W, H, "", true, doc, keys("j/k", "step", "m", "model", "E", "ask"))
}
