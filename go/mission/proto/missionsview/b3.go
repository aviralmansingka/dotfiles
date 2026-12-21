package main

import "strings"

func statusPill(st string) string {
	names := map[string]string{"checkpoint": "YOUR CALL", "running": "RUNNING", "ready": "READY", "done": "DONE"}
	return pill(names[st], statusColor(st))
}

func stepDots(ms mission) string {
	var b strings.Builder
	for _, s := range ms.Steps {
		b.WriteString(stepMark(s.Status))
		for _, g := range ms.Gates {
			if g.After == s.ID {
				c := tFaint
				switch g.Status {
				case "pending":
					c = tOrng
				case "accepted":
					c = tMuted
				}
				b.WriteString(c.Render("◇"))
			}
		}
	}
	return b.String()
}

func card3(ms mission, cw int, selected, showProject bool, pending int) []string {
	in := cw - 2
	var l []string
	l = append(l, " "+right(statusPill(ms.Status), trackerLink(ms), in-2))
	for _, t := range wrap(ms.Title, in-2) {
		l = append(l, " "+tBright.Bold(true).Render(t))
	}
	if showProject {
		l = append(l, " "+tMuted.Render(projectOf(ms.Project).Scope))
	}
	dots := stepDots(ms)
	if pending > 0 {
		dots = right(dots, tYelw.Render("●"+itoa(pending)+" edits"), in-2)
	}
	l = append(l, " "+dots)
	if c := current(ms); c != nil && ms.Status != "done" {
		m := c.Model
		if c.RunWith != "" {
			m = c.RunWith
		}
		l = append(l, " "+tMuted.Render(c.ID+" ")+paint(tYelw.Render(" "+m+" "), cSolid))
	}
	if ms.Status == "checkpoint" {
		for _, g := range ms.Gates {
			if g.Status == "pending" {
				for _, q := range wrap(g.ID+" "+g.Question, in-2) {
					l = append(l, " "+tOrng.Render(q))
				}
			}
		}
	}
	return frame(cw, len(l)+2, "", selected, l, "")
}

func board3(m model, n, h int) []string {
	cw := n / len(boardCols)
	names := map[string]string{"checkpoint": "your call", "running": "running", "ready": "ready", "done": "done"}
	var cols [][]string
	for _, st := range boardCols {
		col := []string{" " + tBright.Bold(true).Render(names[st]) + tFaint.Render(" "+itoa(countIn(m, st))), ""}
		for i, ms := range m.list() {
			if ms.Status == st {
				p := 0
				if ms.Handle == "dotfiles/tracker-sync" {
					p = pendingCount(m)
				}
				col = append(col, card3(ms, cw-1, i == m.cur, m.scope().Scope == "", p)...)
			}
		}
		cols = append(cols, pad(col, h, cw))
	}
	return hjoin(cols...)
}

func countIn(m model, st string) int {
	n := 0
	for _, ms := range m.list() {
		if ms.Status == st {
			n++
		}
	}
	return n
}

func pageTabs(m model) string {
	t := []string{"steps", "edits", "activity"}
	cur := 0
	if editing(m) {
		cur = 1
	}
	var parts []string
	for i, x := range t {
		label := x
		if x == "edits" {
			label += " " + "●" + itoa(pendingCount(m))
		}
		if i == cur {
			parts = append(parts, tGreen.Bold(true).Underline(true).Render(label))
		} else {
			parts = append(parts, tText.Render(label))
		}
	}
	return strings.Join(parts, tFaint.Render(" │ "))
}

func section(name string) string { return tFaint.Render(strings.ToUpper(name)) }

func inspector(m model, s step, n int) []string {
	out := []string{tBold.Render(s.ID+" · "+s.Title) + "  " + stepWord(s.Status), ""}
	out = append(out, section("runs on")+tFaint.Render("   m to change"))
	if m.mode == modelEdit {
		for _, r := range targetRows(m, n) {
			out = append(out, r)
		}
		out = append(out, "", tFaint.Render("harness ")+harnessRow(m.harnCur))
		for i, o := range harnessModels[harnesses[m.harnCur]] {
			out = append(out, optRow(o, m.targets()[m.target].Model, i == m.modelCur, n-2))
		}
		out = append(out, "", writeNote(m), keys("tab", "trooper/judge", "h/l", "harness", "j/k", "model", "↵", "save"))
		return out
	}
	tr := tBright.Render(fit("trooper", 12)) + tMuted.Render(s.Harness+" · ")
	if s.RunWith != "" {
		tr += tYelw.Render(s.RunWith) + tFaint.Render(" now")
		if s.RunWith != s.Model {
			tr += tOrng.Render(" ↻ ") + tBright.Render(s.Model) + tFaint.Render(" next")
		}
	} else {
		tr += tText.Render(s.Model)
	}
	out = append(out, tr)
	for _, c := range s.Checks {
		if c.Kind == "judge" {
			out = append(out, tPurp.Render("⚖ ")+tBright.Render(fit(c.Name, 10))+tMuted.Render(c.Harness+" · ")+tText.Render(c.Model))
		}
	}
	out = append(out, "", section("verifiers"))
	for _, c := range s.Checks {
		out = append(out, verdict(c.Verdict)+" "+checkLabel(c))
	}
	if s.Acceptance != "" {
		out = append(out, "", section("acceptance"))
		for _, l := range wrap(s.Acceptance, n) {
			out = append(out, tText.Render(l))
		}
	}
	if s.Attempt > 0 {
		out = append(out, "", section("attempts"))
		for a := 1; a <= s.Attempt; a++ {
			r := tMuted.Render("run-"+itoa(a)+"  ") + tText.Render(s.RunWith) + "  "
			if a < s.Attempt {
				r += tRed.Render("✗") + tMuted.Render(" TestConflict · 41m")
			} else if s.Status == "running" {
				r += tYelw.Render("◉") + tMuted.Render(" "+s.Agent+" · 12m")
			} else {
				r += tGreen.Render("✓")
			}
			out = append(out, r)
		}
	}
	if s.Ticket != "" {
		out = append(out, "", tFaint.Render("sub-issue ")+tLink.Render(s.Ticket)+tFaint.Render("   ")+keys("O", "agent tab"))
	}
	return out
}

func stepList3(m model, ms mission, n int) []string {
	var out []string
	for i, s := range ms.Steps {
		r := right(stepMark(s.Status)+" "+tMuted.Render(s.ID)+" "+tBright.Render(s.Title), verifierDots(s)+" ", n)
		r2 := "     " + tMuted.Render(s.Harness+" · ") + modelCell(s)
		if i == m.step {
			r, r2 = sel(r, n, true), sel(r2, n, true)
		}
		out = append(out, r, r2)
		for _, g := range ms.Gates {
			if g.After == s.ID {
				out = append(out, "  "+tOrng.Render("◇ "+g.ID)+" "+gateMark(g.Status))
			}
		}
	}
	return out
}

func viewB3(m model) []string {
	H := m.high
	if m.width < 80 {
		if m.proto == "b4" && !m.drill && !editing(m) && m.mode != modelEdit {
			return phoneB(m)
		}
		return phoneB3(m)
	}
	side := sidebar(H, "Missions", len(inProject(m.repo())))
	rw := m.width - 30
	if !m.drill && !editing(m) && m.mode != modelEdit {
		head := []string{" " + repoHeader(m, rw-3), rule(rw - 2), " " + scopeTabs(m)}
		right := append(frame(rw, 5, "", false, head, ""), boardFor(m, rw, H-6)...)
		right = append(right, " "+keys("h/j/k/l", "move", "↵", "open", "[ ]", "scope", "E", "edits"))
		return hjoin(side, right)
	}
	ms := m.sel()
	in := rw - 2
	body := []string{
		" " + right(statusPill(ms.Status)+"  "+tBold.Render(ms.Title), trackerLink(ms)+tFaint.Render(" · synced "+ms.Synced)+" ", in-1),
		" " + tMuted.Render(ms.Handle) + tFaint.Render("  ·  ") + stepDots(ms) + tFaint.Render("  ·  captain ") + tYelw.Render(ms.Captain),
		"",
	}
	for _, l := range goalLines(ms, in-2) {
		body = append(body, " "+l)
	}
	body = append(body, "", " "+pageTabs(m), " "+rule(in-2))
	room := H - 2 - len(body)
	if editing(m) {
		for _, l := range threadPane(m, ms, in-2, room, true) {
			body = append(body, " "+l)
		}
		return hjoin(side, frame(rw, H, "", true, body, threadKeys(m)))
	}
	lw := 58
	cols := hjoin(pad(stepList3(m, ms, lw-2), room, lw), append([]string{}, inspector(m, ms.Steps[m.step], in-lw-4)...))
	for _, l := range cols {
		body = append(body, " "+l)
	}
	return hjoin(side, frame(rw, H, "", true, body, keys("j/k", "step", "m", "models", "E", "edits", "A/V", "checkpoint", "esc", "board")))
}

func phoneB3(m model) []string {
	W, H := m.width, m.high
	ms := m.sel()
	if editing(m) {
		return frame(W, H, threadTitle(ms), true, threadPane(m, ms, W-2, H-2, true), "")
	}
	if m.drill || m.mode == modelEdit {
		body := []string{" " + statusPill(ms.Status) + " " + stepDots(ms), ""}
		for _, l := range inspector(m, ms.Steps[m.step], W-4) {
			body = append(body, " "+l)
		}
		return frame(W, H, tBold.Render(ms.ID()+" "+ms.Steps[m.step].ID), true, body, keys("j/k", "step", "m", "models", "E", "edits"))
	}
	out := frame(W, 4, "", false, []string{" " + right(tBold.Render("missions"), tGreen.Render("●")+" ", W-4), " " + tBright.Render(m.repo()) + tFaint.Render(" ⇠ tab · ") + scopeName(m)}, "")
	for _, st := range boardCols {
		for i, ms := range m.list() {
			if ms.Status == st {
				p := 0
				if ms.Handle == "dotfiles/tracker-sync" {
					p = pendingCount(m)
				}
				out = append(out, card3(ms, W, i == m.cur, false, p)...)
			}
		}
	}
	return out
}

func (ms mission) ID() string { return strings.Split(ms.Handle, "/")[1] }

func boardFor(m model, n, h int) []string {
	if m.proto == "b4" {
		return board(m, n, h)
	}
	return board3(m, n, h)
}
