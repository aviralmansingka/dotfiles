package main

import (
	"strings"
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

func card(ms mission, cw int, selected, showProject bool, pending ...int) []string {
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
	if len(pending) > 0 && pending[0] > 0 {
		l = append(l, " "+tYelw.Render("● "+itoa(pending[0])+" pending edit")+tFaint.Render(" from cody"))
	}
	switch ms.Status {
	case "running":
		if c := current(ms); c != nil {
			l = append(l, " "+stepMark(c.Status)+" "+tMuted.Render(c.ID+" ")+tYelw.Render(c.RunWith)+tFaint.Render(" "+itoa(c.Attempt)+"/"+itoa(c.Budget)))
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
		if c := current(ms); c != nil {
			l = append(l, " "+tGreen.Render("○ ")+tMuted.Render(c.ID+" ")+tText.Render(c.Model))
		}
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
			col = append(col, card(ms, cw-1, i == m.cur, m.scope().Scope == "", pendingFor(m, ms))...)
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
	vw := n - 34 - 12 - 8 - 19 - 19 - 6
	head := tFaint.Render(fit("  step", 34) + fit("status", 12) + fit("harness", 8) + fit("now", 19) + fit("next", 19) + fit("tries", 6) + "verifiers")
	out := []string{head, rule(n)}
	for i, s := range ms.Steps {
		now := tFaint.Render("—")
		if s.RunWith != "" {
			now = tYelw.Render(s.RunWith)
		}
		next := tBright.Render(s.Model)
		if s.RunWith != "" && s.RunWith != s.Model {
			next = tOrng.Render("↻ ") + tBright.Render(s.Model)
		}
		harn := tText.Render(s.Harness)
		if m.mode == modelEdit && i == m.step && m.target == 0 {
			harn = paint(tKey.Render("‹")+tBright.Render(harnesses[m.harnCur])+tKey.Render("›"), cSolid)
			next = paint(tKey.Render("‹")+tBright.Bold(true).Render(harnessModels[harnesses[m.harnCur]][m.modelCur].Name)+tKey.Render("›"), cSolid)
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
		row := fit(stepMark(s.Status)+" "+tMuted.Render(s.ID)+" "+tBright.Render(s.Title), 33) + " " + fit(stepWord(s.Status), 12) + fit(harn, 8) + fit(now, 19) + fit(next, 19) + fit(tries, 6) + fit(strings.Join(ver, " "), vw)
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
	out = append(out, " "+right(tFaint.Render("missions › "+projectOf(ms.Project).Repo+" › ")+tBold.Render(ms.Title)+"  "+missionMark(ms.Status), tYelw.Render("●"+itoa(pendingCount(m)))+tMuted.Render(" pending edits")+" ", n-2))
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
		out = append(out, " "+tKey.Render("✎ ")+tBright.Render(s.ID+" models")+tFaint.Render("   tab switches between the trooper and each judge"))
		for _, r := range targetRows(m, 70) {
			out = append(out, "   "+r)
		}
		out = append(out, "", "   "+tFaint.Render("harness ")+harnessRow(m.harnCur))
		for i, o := range harnessModels[harnesses[m.harnCur]] {
			out = append(out, "   "+optRow(o, m.targets()[m.target].Model, i == m.modelCur, 60))
		}
		out = append(out, "", "   "+writeNote(m))
		if s.RunWith != "" && m.target == 0 {
			out = append(out, "   "+tYelw.Render("◉ ")+tMuted.Render(s.Agent+" keeps "+s.RunWith+" for attempt "+itoa(s.Attempt)+"; attempt "+itoa(s.Attempt+1)+" starts on the new model"))
		}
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
		r := verdict(c.Verdict) + " " + checkLabel(c)
		if c.Kind == "judge" {
			r += tFaint.Render("  " + c.Harness + " · " + c.Model)
		}
		right = append(right, r)
	}
	if s.Attempt > 0 {
		left = append(left, "", tFaint.Render("ATTEMPTS"))
		for a := 1; a <= s.Attempt; a++ {
			r := tMuted.Render("run-"+itoa(a)+"  ") + tText.Render(s.RunWith) + "  "
			if a < s.Attempt {
				r += tRed.Render("✗ failed") + tMuted.Render("  TestConflict · 41m")
			} else if s.Status == "running" {
				r += tYelw.Render("◉ running") + tMuted.Render("  "+s.Agent+" · 12m")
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

func focusedEdit(m model) (string, []hunk, string) {
	switch {
	case m.edit == 8 && m.e8 == 1:
		return "#8 v1 · S03 conflict case", hunks8v1, "pending"
	case m.edit == 8 && m.e8 == 2:
		return "#8 v2 · S03 conflict case", hunks8v2, "pending"
	case m.edit == 7 && m.e7 == 0:
		return "#7 · S05 on pi · claude-haiku-5-5", hunks7, "pending"
	}
	return "", nil, ""
}

func reviewPage(m model, n, h int) []string {
	ms := m.sel()
	lw := 62
	left := frame(lw, h, threadTitle(ms), m.mode != thread, threadPane(m, ms, lw-2, h-2, false), "")
	rw := n - lw
	var d []string
	name, hs, _ := focusedEdit(m)
	if hs == nil {
		d = append(d, "", "  "+tGreen.Render("✓ ")+tMuted.Render("nothing pending · spec rev "+itoa(14+m.e7+boolInt(m.e8 == 3))))
	} else {
		d = append(d, " "+tBold.Render("edit "+name), " "+tMuted.Render("applies to spec rev "+itoa(14+m.e7)+" · ")+trackerLink(ms)+tMuted.Render(" · all or nothing"), "")
		for _, l := range diffOf(hs, rw-6) {
			d = append(d, "  "+l)
		}
		d = append(d, "", " "+tMuted.Render("A writes the whole edit to the tracker. R asks for feedback,"), " "+tMuted.Render("and cody answers with a revised version in the thread."))
	}
	r := frame(rw, h, tBold.Render("pending edit"), m.mode == thread, d, threadKeys(m))
	return hjoin(left, r)
}

func viewB(m model) []string {
	switch m.proto {
	case "b2":
		return viewB2(m)
	case "b3", "b4":
		return viewB3(m)
	}
	H := m.high
	if m.width < 80 {
		return phoneB(m)
	}
	side := sidebar(H, "Missions", len(inProject(m.repo())))
	rw := m.width - 30
	if editing(m) {
		return hjoin(side, reviewPage(m, rw, H))
	}
	if m.drill {
		page := frame(rw, H, "", true, missionPage(m, rw-2, H-2), footB(m))
		return hjoin(side, page)
	}
	head := []string{" " + repoHeader(m, rw-3), rule(rw - 2), " " + scopeTabs(m)}
	header := frame(rw, 5, "", false, head, "")
	b := board(m, rw, H-6)
	b = append(b, " "+keys("h/j/k/l", "move", "↵", "open", "[ ]", "scope", "E", "edits"))
	return hjoin(side, append(header, b...))
}

func footB(m model) string {
	if m.mode == modelEdit {
		return keys("tab", "trooper/judge", "h/l", "harness", "j/k", "model", "↵", "save", "esc", "cancel")
	}
	return keys("j/k", "step", "m", "models", "E", "edits", "A/V", "checkpoint", "o", "open issue", "esc", "board")
}

func phoneB(m model) []string {
	W := m.width
	if editing(m) {
		return frame(W, m.high, threadTitle(m.sel()), true, threadPane(m, m.sel(), W-2, m.high-2, true), "")
	}
	if m.drill {
		return frame(W, m.high, tBold.Render(m.sel().Title), true, rail(m, m.sel(), W-2), keys("m", "models", "E", "edits"))
	}
	var out []string
	out = append(out, frame(W, 4, "", false, []string{" " + right(tBold.Render("missions"), tGreen.Render("●")+" ", W-4), " " + tBright.Render(m.repo()) + tFaint.Render(" ⇠ tab · ") + scopeName(m)}, "")...)
	for _, st := range boardCols {
		for i, ms := range m.list() {
			if ms.Status == st {
				out = append(out, card(ms, W, i == m.cur, false, pendingFor(m, ms))...)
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

func pendingFor(m model, ms mission) int {
	if ms.Handle == "dotfiles/tracker-sync" {
		return pendingCount(m)
	}
	return 0
}
