package main

import "strings"

func statusColor(st string) string {
	switch st {
	case "running":
		return cYelw
	case "ready":
		return cGreen
	case "checkpoint":
		return cOrng
	}
	return cGrey0
}

func ledgerItem(ms mission, n int, selected, showProject bool) []string {
	bar := fg(statusColor(ms.Status)).Render("▌")
	done, total := progress(ms)
	l1 := tBright.Bold(true).Render(ms.Title)
	where := trackerLink(ms)
	if showProject {
		p := projectOf(ms.Project)
		where = tMuted.Render(p.Scope) + tFaint.Render(" · ") + where
	}
	l2 := where + tFaint.Render("  "+itoa(done)+"/"+itoa(total))
	var l3 string
	switch ms.Status {
	case "running":
		if c := current(ms); c != nil {
			l3 = tMuted.Render(c.ID+" ") + modelCell(*c) + tFaint.Render(" ") + verifierDots(*c)
		}
	case "checkpoint":
		for _, g := range ms.Gates {
			if g.Status == "pending" {
				l3 = tOrng.Render(g.ID+" ") + tText.Render(g.Question)
			}
		}
	case "ready":
		if c := current(ms); c != nil {
			l3 = tMuted.Render(c.ID+" ") + tText.Render(c.Model)
		}
	default:
		l3 = tMuted.Render("closed " + ms.Age + " ago")
	}
	out := []string{bar + " " + l1, bar + " " + l2, bar + " " + l3}
	for i := range out {
		out[i] = fit(out[i], n)
		if selected {
			out[i] = paint(out[i], cBg3)
		}
	}
	return append(out, "")
}

func ledger(m model, n, h int) []string {
	cw := n / len(boardCols)
	names := map[string]string{"checkpoint": "YOUR CALL", "running": "RUNNING", "ready": "READY", "done": "DONE"}
	var cols [][]string
	for _, st := range boardCols {
		cnt := 0
		for _, ms := range m.list() {
			if ms.Status == st {
				cnt++
			}
		}
		head := paint(fit(" "+fg(statusColor(st)).Render(strings.SplitN(missionMark(st), " ", 2)[0])+" "+tBright.Bold(true).Render(names[st])+tMuted.Render(" "+itoa(cnt)), cw-2), cSolid)
		col := []string{head, ""}
		for i, ms := range m.list() {
			if ms.Status == st {
				col = append(col, ledgerItem(ms, cw-2, i == m.cur, m.scope().Scope == "")...)
			}
		}
		cols = append(cols, pad(col, h, cw))
	}
	return hjoin(cols...)
}

func rail(m model, ms mission, n int) []string {
	var out []string
	line := fg(cLine).Render("│")
	for i, s := range ms.Steps {
		head := stepMark(s.Status) + " " + tMuted.Render(s.ID) + " " + tBright.Bold(true).Render(s.Title)
		r := right(head, tMuted.Render(s.Harness+" · ")+modelCell(s)+" ", n)
		if i == m.step {
			r = paint(fit(r, n), cBg3)
		}
		out = append(out, r)
		var checks []string
		for _, c := range s.Checks {
			name := c.Name
			if c.Kind == "check" {
				name = shortCheck(name)
			}
			checks = append(checks, verdict(c.Verdict)+" "+kindMark(c)+tText.Render(name))
		}
		if i == m.step {
			runs := chip(s.Harness + " · " + s.Model)
			if s.RunWith != "" {
				runs = paint(tYelw.Render(" "+s.Harness+" · "+s.RunWith+" "), cSolid) + tFaint.Render(" now")
				if s.RunWith != s.Model {
					runs += tOrng.Render("  ↻ next ") + paint(tBright.Render(" "+s.Model+" "), cSolid)
				}
				runs += tFaint.Render("   attempt "+itoa(s.Attempt)+"/"+itoa(s.Budget)+" · ") + tBlue.Render(s.Agent)
			}
			out = append(out, line+"  "+tFaint.Render("trooper  ")+runs)
			for _, c := range s.Checks {
				if c.Kind == "judge" {
					out = append(out, line+"  "+tFaint.Render("judge    ")+paint(tPurp.Render(" ⚖ ")+tText.Render(c.Name+" · "+c.Harness+" · "+c.Model+" "), cSolid))
				}
			}
			for _, c := range s.Checks {
				out = append(out, line+"  "+tFaint.Render("verify   ")+verdict(c.Verdict)+" "+checkLabel(c))
			}
			if s.Acceptance != "" {
				for j, l := range wrap(s.Acceptance, n-14) {
					lead := tFaint.Render("accept   ")
					if j > 0 {
						lead = "         "
					}
					out = append(out, line+"  "+lead+tText.Render(l))
				}
			}
		} else {
			out = append(out, line+"    "+strings.Join(checks, "  "))
		}
		for _, g := range ms.Gates {
			if g.After == s.ID {
				out = append(out, tOrng.Render("◇ ")+tOrng.Render(g.ID)+" "+tText.Render(g.Question)+"  "+gateMark(g.Status))
			}
		}
	}
	return out
}

func pageB2(m model, n int) []string {
	ms := m.sel()
	out := []string{
		" " + right(tFaint.Render("missions › "+ms.Project+" › ")+tBold.Render(ms.Title)+"  "+missionMark(ms.Status), tYelw.Render("●"+itoa(pendingCount(m)))+tMuted.Render(" pending edits · ")+tKey.Render("E")+" ", n-2),
		" " + headerLine(ms, n-2), "",
	}
	for _, l := range goalLines(ms, n-2) {
		out = append(out, " "+l)
	}
	out = append(out, "")
	for _, l := range rail(m, ms, n-2) {
		out = append(out, " "+l)
	}
	return out
}

func viewB2(m model) []string {
	H := m.high
	if m.width < 80 {
		return phoneB2(m)
	}
	side := sidebar(H, "Missions", len(inProject(m.repo())))
	rw := m.width - 30
	var right []string
	if m.drill || editing(m) || m.mode == modelEdit {
		foot := keys("j/k", "step", "m", "models", "E", "edits", "o", "open issue", "esc", "board")
		right = frame(rw, H, "", !editing(m), pageB2(m, rw-2), foot)
	} else {
		head := []string{" " + repoHeader(m, rw-3), rule(rw - 2), " " + scopeTabs(m)}
		right = append(frame(rw, 5, "", false, head, ""), ledger(m, rw, H-6)...)
		right = append(right, " "+keys("h/j/k/l", "move", "↵", "open", "[ ]", "scope", "E", "edits"))
	}
	out := hjoin(side, right)
	if editing(m) {
		dw := 72
		d := frame(dw, H, threadTitle(m.sel()), true, threadPane(m, m.sel(), dw-2, H-2, true), threadKeys(m))
		out = overlay(out, d, m.width-dw, 0)
	}
	if m.mode == modelEdit {
		pop := modelPopup(m)
		out = overlay(out, pop, m.width-w(pop[0])-4, 12+m.step)
	}
	return out
}

func phoneB2(m model) []string {
	W, H := m.width, m.high
	if editing(m) {
		return frame(W, H, threadTitle(m.sel()), true, threadPane(m, m.sel(), W-2, H-2, true), "")
	}
	if m.drill {
		return frame(W, H, tBold.Render(m.sel().Title), true, rail(m, m.sel(), W-2), keys("m", "models", "E", "edits"))
	}
	out := frame(W, 4, "", false, []string{" " + right(tBold.Render("missions"), tGreen.Render("●")+" ", W-4), " " + tBright.Render(m.repo()) + tFaint.Render(" ⇠ tab · ") + scopeName(m)}, "")
	names := map[string]string{"checkpoint": "YOUR CALL", "running": "RUNNING", "ready": "READY", "done": "DONE"}
	for _, st := range boardCols {
		first := true
		for i, ms := range m.list() {
			if ms.Status != st {
				continue
			}
			if first {
				out = append(out, paint(fit(" "+tBright.Bold(true).Render(names[st]), W), cSolid))
				first = false
			}
			out = append(out, ledgerItem(ms, W, i == m.cur, false)...)
		}
	}
	return out
}
