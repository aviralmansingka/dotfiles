package main

import (
	"strings"

	lg "charm.land/lipgloss/v2"
)

var boardCols = []string{"checkpoint", "running", "ready", "done"}

func columnOf(m model) (int, int) {
	l := m.list()
	if len(l) == 0 {
		return 0, 0
	}
	ms := l[min(m.cur, len(l)-1)]
	for ci, st := range boardCols {
		if ms.Status == st {
			row := 0
			for i := 0; i < min(m.cur, len(l)-1); i++ {
				if l[i].Status == st {
					row++
				}
			}
			return ci, row
		}
	}
	return 0, 0
}

func nextColumn(m model, d int) int {
	l := m.list()
	ci, row := columnOf(m)
	for c := ci + d; c >= 0 && c < len(boardCols); c += d {
		var idx []int
		for i, ms := range l {
			if ms.Status == boardCols[c] {
				idx = append(idx, i)
			}
		}
		if len(idx) > 0 {
			return idx[min(row, len(idx)-1)]
		}
	}
	return m.cur
}

func projectTabs(m model, n int) string {
	var parts []string
	for i, p := range projects {
		name := "all"
		if p.Key != "all" {
			name = p.Repo
			if p.Scope != "" {
				name += " › " + p.Scope
			}
		}
		count := tFaint.Render(" " + itoa(len(inProject(p.Key))))
		if i == m.proj {
			parts = append(parts, tGreen.Bold(true).Underline(true).Render(name)+count)
		} else {
			parts = append(parts, tText.Render(name)+count)
		}
	}
	return strings.Join(parts, tFaint.Render(" │ "))
}

func card(ms mission, cw int, selected, showProject bool) []string {
	in := cw - 2
	done, total := progress(ms)
	var l []string
	for _, t := range wrap(ms.Title, in-2)[:min(2, len(wrap(ms.Title, in-2)))] {
		l = append(l, " "+tBright.Bold(true).Render(t))
	}
	if showProject {
		p := projectOf(ms.Project)
		name := p.Repo
		if p.Scope != "" {
			name += " › " + p.Scope
		}
		l = append(l, " "+chip(name))
	}
	l = append(l, " "+bar(done, total, 8)+tMuted.Render(" "+itoa(done)+"/"+itoa(total))+"  "+trackerLink(ms))
	switch ms.Status {
	case "running":
		if c := current(ms); c != nil {
			l = append(l, " "+stepMark(c.Status)+" "+tMuted.Render(c.ID+" ")+tYelw.Render(c.Harness+"·"+c.RunWith)+tFaint.Render(" "+itoa(c.Attempt)+"/"+itoa(c.Budget)))
			l = append(l, " "+verifierDots(*c)+tFaint.Render(" verifiers"))
		}
	case "checkpoint":
		for _, g := range ms.Gates {
			if g.Status == "pending" {
				l = append(l, " "+tOrng.Render("◆ "+g.ID+" after "+g.After))
				for _, q := range wrap(g.Question, in-3) {
					l = append(l, "   "+tText.Render(q))
				}
			}
		}
	case "ready":
		mix := map[string]int{}
		for _, s := range ms.Steps {
			mix[s.Harness+"·"+s.Model]++
		}
		var keys []string
		for _, k := range []string{"codex·base", "claude·big", "pi·fast", "pi·base", "codex·fast"} {
			if mix[k] > 0 {
				keys = append(keys, itoa(mix[k])+"× "+k)
			}
		}
		l = append(l, " "+tMuted.Render(strings.Join(keys, "  ")))
		l = append(l, " "+tGreen.Render("○ ")+tMuted.Render("waiting for a sortie"))
	case "done":
		l = append(l, " "+tMuted.Render("closed "+ms.Age+" ago"))
	}
	f := frame(cw, len(l)+2, "", selected, l, "")
	if selected {
		for i := range f {
			f[i] = f[i]
		}
	}
	return f
}

func board(m model, n, h int) []string {
	cw := n / len(boardCols)
	list := m.list()
	var cols [][]string
	for _, st := range boardCols {
		var col []string
		names := map[string]string{"checkpoint": "YOUR CALL", "running": "RUNNING", "ready": "READY", "done": "DONE"}
		cnt := 0
		for _, ms := range list {
			if ms.Status == st {
				cnt++
			}
		}
		col = append(col, " "+missionIcon(st)+" "+tFaint.Render(names[st]+" "+itoa(cnt)), "")
		for i, ms := range list {
			if ms.Status != st {
				continue
			}
			col = append(col, card(ms, cw-1, i == m.cur, projects[m.proj].Key == "all")...)
		}
		cols = append(cols, pad(col, h, cw))
	}
	return hjoin(cols...)
}

func pipeline(ms mission, cur int) string {
	var parts []string
	for i, s := range ms.Steps {
		label := stepMark(s.Status) + " " + tBright.Render(s.ID)
		if i == cur {
			label = paint(" "+stepMark(s.Status)+" "+tBold.Render(s.ID)+" ", cBg5)
		}
		parts = append(parts, label)
		for _, g := range ms.Gates {
			if g.After == s.ID {
				c := tFaint
				if g.Status == "pending" {
					c = tOrng
				}
				if g.Status == "accepted" {
					c = tMuted
				}
				parts = append(parts, c.Render("◇"+g.ID))
			}
		}
	}
	return strings.Join(parts, tFaint.Render(" ── "))
}

func matrix(m model, ms mission, n int) []string {
	head := tFaint.Render(fit("  step", 40) + fit("status", 13) + fit("harness", 9) + fit("now", 7) + fit("next", 9) + fit("tries", 7) + "verifiers")
	out := []string{head, rule(n)}
	for i, s := range ms.Steps {
		now := tFaint.Render("—")
		if s.RunWith != "" {
			now = tYelw.Render(s.RunWith)
		}
		next := tBright.Render(s.Model)
		harn := tText.Render(s.Harness)
		if m.mode == modelEdit && i == m.step {
			harn = lg.NewStyle().Background(lg.Color(cSolid)).Render(tKey.Render("‹") + tBright.Render(harnesses[m.harnCur]) + tKey.Render("›"))
			next = lg.NewStyle().Background(lg.Color(cSolid)).Render(tKey.Render("‹") + tBright.Bold(true).Render(models[m.modelCur].Name) + tKey.Render("›"))
		}
		tries := tFaint.Render("—")
		if s.Attempt > 0 {
			tries = tText.Render(itoa(s.Attempt) + "/" + itoa(s.Budget))
		} else if s.Budget > 0 {
			tries = tFaint.Render("0/" + itoa(s.Budget))
		}
		var ver []string
		for _, c := range s.Checks {
			name := c.Name
			if c.Kind == "check" {
				name = shortCheck(name)
			}
			ver = append(ver, verdict(c.Verdict)+" "+kindMark(c)+tText.Render(name))
		}
		row := fit(stepMark(s.Status)+" "+tMuted.Render(s.ID)+" "+tBright.Render(s.Title), 39) + " " + fit(stepWord(s.Status), 13) + fit(harn, 9) + fit(now, 7) + fit(next, 9) + fit(tries, 7) + strings.Join(ver, "  ")
		if i == m.step && m.mode != modelEdit {
			row = sel(row, n, true)
		}
		out = append(out, fit(row, n))
		for _, g := range ms.Gates {
			if g.After == s.ID {
				out = append(out, "  "+fg(cLine).Render("┊ ")+tOrng.Render(g.ID)+" "+tText.Render(fit(g.Question, 60))+" "+gateMark(g.Status))
			}
		}
	}
	return out
}

func kindMark(c check) string {
	if c.Kind == "judge" {
		return tPurp.Render("⚖ ")
	}
	return ""
}

func shortCheck(s string) string {
	s = strings.TrimPrefix(s, "go test ")
	s = strings.ReplaceAll(s, "./internal/", "")
	return s
}

func missionPage(m model, n, h int) []string {
	ms := m.sel()
	var out []string
	out = append(out, " "+tFaint.Render("missions › "+projectOf(ms.Project).Repo+" › ")+tBold.Render(ms.Title)+"  "+missionMark(ms.Status))
	out = append(out, " "+headerLine(ms, n-2), "")
	for _, l := range goalLines(ms, n-2) {
		out = append(out, " "+l)
	}
	out = append(out, "", " "+pipeline(ms, m.step), "")
	for _, l := range matrix(m, ms, n-2) {
		out = append(out, " "+l)
	}
	out = append(out, "")
	s := ms.Steps[m.step]
	if m.mode == modelEdit {
		out = append(out, " "+tKey.Render("✎ ")+tBright.Render(s.ID+" model")+tMuted.Render("  writes ")+tText.Render("harness:"+harnesses[m.harnCur]+" model:"+models[m.modelCur].Name)+tMuted.Render(" to sub-issue ")+tLink.Render(s.Ticket))
		if s.RunWith != "" {
			out = append(out, "   "+tYelw.Render("◉ ")+tMuted.Render(s.Agent+" keeps "+s.Harness+"·"+s.RunWith+" for attempt "+itoa(s.Attempt)+"; attempt "+itoa(s.Attempt+1)+" starts on the new model"))
		}
		out = append(out, "   "+tMuted.Render("models  ")+tText.Render("fast")+tFaint.Render(" quick edits, tapes · ")+tText.Render("base")+tFaint.Render(" default trooper · ")+tText.Render("big")+tFaint.Render(" hard steps, judges, retries"))
		return out
	}
	left := []string{tFaint.Render("SELECTED ") + tBright.Render(s.ID+" · "+s.Title)}
	if s.Acceptance != "" {
		for _, l := range wrap("accept: "+s.Acceptance, 60) {
			left = append(left, tText.Render(l))
		}
	}
	left = append(left, tFaint.Render("sub-issue ")+tLink.Render(s.Ticket))
	if s.Agent != "" {
		left = append(left, tFaint.Render("agent ")+tBlue.Render(s.Agent)+tFaint.Render(" · ")+tKey.Render("O")+tMuted.Render(" open its Rex tab"))
	}
	right := []string{tFaint.Render("VERIFIERS")}
	for _, c := range s.Checks {
		right = append(right, verdict(c.Verdict)+" "+checkLabel(c))
	}
	if s.Attempt > 0 {
		left = append(left, "", tFaint.Render("ATTEMPTS"))
		for a := 1; a <= s.Attempt; a++ {
			r := tMuted.Render("run-"+itoa(a)+"  ") + tText.Render(s.Harness+"·"+s.RunWith) + "  "
			if a < s.Attempt {
				r += tRed.Render("✗ failed") + tMuted.Render("  TestConflict · 41m")
			} else if s.Status == "running" {
				r += tYelw.Render("◉ running") + tMuted.Render("  "+s.Agent+" · 12m · heartbeat 8s")
			} else {
				r += tGreen.Render("✓ passed")
			}
			left = append(left, r)
		}
	}
	cols := hjoin(pad(left, max(len(left), len(right)), 66), right)
	for _, l := range cols {
		out = append(out, " "+l)
	}
	if ms.Handle == "dotfiles/tracker-sync" {
		out = append(out, "", " "+rule(n-2))
		for _, l := range activityBlock(n - 2) {
			out = append(out, " "+l)
		}
	}
	return out
}

func reviewPage(m model, n, h int) []string {
	ms := m.sel()
	lw := 46
	var chat []string
	chat = append(chat, youSaid(m, lw-2)...)
	chat = append(chat, "")
	if m.mode == compose {
		chat = append(chat, composer(m, lw-2, ms.Captain)...)
	} else {
		chat = append(chat, captainSaid(ms, lw-2)...)
		chat = append(chat, "")
		if m.mode == accepted {
			chat = append(chat, wrap("", 1)...)
			for _, l := range acceptedNote(ms, lw-2, keptCount(m)) {
				chat = append(chat, l)
			}
		} else {
			chat = append(chat, paint(fit(tKey.Render(" › ")+tFaint.Render("reply to "+ms.Captain+"…"), lw-2), cSolid))
		}
	}
	left := frame(lw, h, tBold.Render("m/"+strings.Split(ms.Handle, "/")[1])+tFaint.Render(" · captain"), m.mode == compose, chat, "")
	rw := n - lw
	var d []string
	if m.mode == compose {
		d = append(d, "", tFaint.Render("   the proposed spec diff appears here"))
	} else {
		d = append(d, tMuted.Render(" spec rev 14 → 15 · ")+trackerLink(ms)+tMuted.Render(" · "+itoa(keptCount(m))+" of 3 hunks kept"), "")
		d = append(d, diffBlock(m, rw-4, false)...)
	}
	foot := keys("A", "accept kept", "d", "drop hunk", "j/k", "hunk", "V", "ask again", "x", "discard")
	if m.mode == accepted {
		foot = keys("esc", "back to mission")
	}
	r := frame(rw, h, tBold.Render("proposed change")+" "+tYelw.Render("◉ "+ms.Captain), m.mode == proposal, d, foot)
	return hjoin(left, r)
}

func viewB(m model) []string {
	H := m.high
	if m.width < 80 {
		return phoneB(m)
	}
	side := sidebar(H, "Missions", 9)
	rw := m.width - 30
	if m.mode == compose || m.mode == proposal || m.mode == accepted {
		return hjoin(side, reviewPage(m, rw, H))
	}
	if m.drill {
		page := frame(rw, H, "", true, missionPage(m, rw-2, H-2), footB(m))
		return hjoin(side, page)
	}
	head := []string{
		" " + right(tBold.Render("missions")+"  "+tMuted.Render("board"), tGreen.Render("●")+tText.Render(" live")+" ", rw-3),
		rule(rw - 2),
		" " + projectTabs(m, rw-4),
	}
	header := frame(rw, 5, "", false, head, "")
	b := board(m, rw, H-6)
	b = append(b, " "+keys("h/j/k/l", "move", "↵", "open", "[ ]", "project", "E", "edit with captain"))
	return hjoin(side, append(header, b...))
}

func footB(m model) string {
	if m.mode == modelEdit {
		return keys("h/l", "harness", "j/k", "model", "↵", "save", "esc", "cancel")
	}
	return keys("j/k", "step", "m", "model", "E", "edit with captain", "A/V", "checkpoint", "o", "open issue", "esc", "board")
}

func phoneB(m model) []string {
	W := m.width
	var out []string
	out = append(out, frame(W, 4, "", false, []string{" " + right(tBold.Render("missions"), tGreen.Render("●")+" ", W-4), " " + tText.Render(projectCrumb(projects[m.proj])) + tFaint.Render(" ▾")}, "")...)
	for _, st := range boardCols {
		for i, ms := range m.list() {
			if ms.Status == st {
				out = append(out, card(ms, W, i == m.cur, false)...)
			}
		}
	}
	return out
}

func inColumn(m model, d int) int {
	l := m.list()
	st := l[min(m.cur, len(l)-1)].Status
	for i := m.cur + d; i >= 0 && i < len(l); i += d {
		if l[i].Status == st {
			return i
		}
	}
	return m.cur
}
