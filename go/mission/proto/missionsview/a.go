package main

import "strings"

func projectCrumb(p project) string {
	if p.Key == "all" {
		return tBright.Render("all projects")
	}
	s := tBright.Render(p.Repo)
	if p.Scope != "" {
		s += tFaint.Render(" › ") + tBright.Render(p.Scope)
	}
	return s
}

func listRows(m model, n int, focus bool) []string {
	var out []string
	order := []string{"checkpoint", "running", "ready", "done"}
	names := map[string]string{"checkpoint": "your call", "running": "running", "ready": "ready", "done": "done"}
	list := m.list()
	for _, st := range order {
		var group []int
		for i, ms := range list {
			if ms.Status == st {
				group = append(group, i)
			}
		}
		if len(group) == 0 {
			continue
		}
		out = append(out, " "+missionIcon(st)+" "+tFaint.Render(strings.ToUpper(names[st]))+" "+tFaint.Render(itoa(len(group))))
		for _, i := range group {
			ms := list[i]
			done, total := progress(ms)
			l1 := "   " + tBright.Render(ms.Title)
			sub := tMuted.Render(ms.Handle)
			if c := current(ms); c != nil && ms.Status != "ready" {
				sub = tMuted.Render(c.ID+" "+c.Harness+"·") + tYelw.Render(c.RunWith)
			}
			if ms.Status == "checkpoint" && len(ms.Gates) > 0 {
				sub = tOrng.Render(ms.Gates[0].ID + " " + ms.Gates[0].Question)
			}
			if ms.Status == "ready" {
				sub = tMuted.Render("not started · " + itoa(total) + " steps")
			}
			l2 := "   " + right(sub, bar(done, total, 6)+" "+tFaint.Render(fit(ms.Age, 3)), n-4)
			if i == m.cur {
				l1, l2 = sel(l1, n, focus), sel(l2, n, focus)
			}
			out = append(out, l1, l2)
		}
		out = append(out, "")
	}
	return out
}

func editing(m model) bool { return m.mode == thread || m.mode == compose || m.mode == feedback }

func pendingCount(m model) int {
	return boolInt(m.e7 == 0) + boolInt(m.e8 == 1 || m.e8 == 2)
}

func paneTabs(m model) string {
	ov := tText.Render("overview")
	ed := tText.Render("edits")
	if editing(m) {
		ed = tGreen.Bold(true).Underline(true).Render("edits")
	} else {
		ov = tGreen.Bold(true).Underline(true).Render("overview")
	}
	return ov + tFaint.Render(" │ ") + ed + " " + tYelw.Render("●"+itoa(pendingCount(m)))
}

func overviewA(m model, n, h int) []string {
	ms := m.sel()
	in := n - 2
	var body []string
	body = append(body, " "+headerLine(ms, in-2), "")
	if editing(m) {
		for _, l := range stepsBlock(ms, in-2, 2, false, false, true) {
			body = append(body, " "+l)
		}
		body = append(body, "")
		for _, l := range threadPane(m, ms, in-2, h-len(body)-1, true) {
			body = append(body, " "+l)
		}
		return body
	}
	for _, l := range goalLines(ms, in-2) {
		body = append(body, " "+l)
	}
	body = append(body, " "+rule(in-2))
	cur := m.step
	if m.focus == 0 {
		cur = stepIndex(ms)
	}
	for _, l := range stepsBlock(ms, in-2, cur, m.focus == 1, true, true) {
		body = append(body, " "+l)
	}
	if ms.Handle == "dotfiles/tracker-sync" {
		body = append(body, "", " "+rule(in-2))
		for _, l := range activityBlock(in - 2) {
			body = append(body, " "+l)
		}
	}
	return body
}

func footA(m model) string {
	if editing(m) {
		return threadKeys(m)
	}
	if m.focus == 1 {
		return keys("j/k", "step", "m", "models", "E", "edits", "O", "open agent", "o", "open issue")
	}
	return keys("j/k", "mission", "tab", "overview", "[ ]", "scope", "E", "edits")
}

func repoHeader(m model, n int) string {
	return right(tBold.Render("missions")+"  "+tBright.Render(m.repo())+tFaint.Render("  ⇠ follows tab ")+tBlue.Render(tabs[m.tab].Tab), tGreen.Render("●")+tText.Render(" live")+" ", n)
}

func scopeTabs(m model) string {
	var parts []string
	for i, p := range scopes(m.repo()) {
		name := "all " + p.Repo
		if p.Scope != "" {
			name = p.Scope
		}
		c := tFaint.Render(" " + itoa(len(inProject(p.Key))))
		if i == m.proj {
			parts = append(parts, tGreen.Bold(true).Underline(true).Render(name)+c)
		} else {
			parts = append(parts, tText.Render(name)+c)
		}
	}
	return strings.Join(parts, tFaint.Render(" │ "))
}

func viewA(m model) []string {
	if m.width < 80 {
		return phoneA(m)
	}
	H := m.high
	side := sidebar(H, "Missions", len(inProject(m.repo())))
	rw := m.width - 30
	head := []string{" " + repoHeader(m, rw-3), rule(rw - 2), " " + scopeTabs(m)}
	header := frame(rw, 5, "", false, head, "")
	listW := 44
	ovW := rw - listW
	rows := listRows(m, listW, m.focus == 0 && m.mode == browse)
	ms := m.sel()
	title := tBold.Render(ms.Title) + " " + missionMark(ms.Status) + tFaint.Render("  ") + paneTabs(m)
	ov := frame(ovW, H-5, title, m.focus == 1 || m.mode != browse, overviewA(m, ovW, H-7), footA(m))
	right := append(header, hjoin(pad(rows, H-5, listW), ov)...)
	out := hjoin(side, right)
	if m.mode == modelEdit {
		pop := modelPopup(m)
		out = overlay(out, pop, m.width-len([]rune(""))-w(pop[0])-3, 13)
	}
	return out
}

func phoneA(m model) []string {
	W, H := m.width, m.high
	ms := m.sel()
	if editing(m) {
		return frame(W, H, threadTitle(ms), true, threadPane(m, ms, W-2, H-2, true), "")
	}
	if m.phonePage == 0 {
		var out []string
		out = append(out, frame(W, 4, "", false, []string{
			" " + right(tBold.Render("missions"), tGreen.Render("●")+" ", W-4),
			" " + tBright.Render(m.repo()) + tFaint.Render(" ⇠ tab · ") + scopeName(m),
		}, "")...)
		out = append(out, listRows(m, W, true)...)
		out = pad(out, H-1, W)
		out[H-2] = " " + keys("↵", "open", "[ ]", "scope", "E", "edits")
		return out
	}
	in := W - 2
	var body []string
	body = append(body, " "+tMuted.Render(ms.Handle), " "+trackerLink(ms)+tFaint.Render(" · synced "+ms.Synced), " "+tYelw.Render("●"+itoa(pendingCount(m)))+tMuted.Render(" pending edits · E to review"), "")
	for _, l := range wrap(ms.Goal, in-2) {
		body = append(body, " "+tText.Render(l))
	}
	body = append(body, " "+rule(in-2))
	for i, s := range ms.Steps {
		row := stepMark(s.Status) + " " + tMuted.Render(s.ID) + " " + tBright.Render(s.Title)
		row2 := "     " + stepWord(s.Status) + "  " + verifierDots(s) + "  " + modelCell(s)
		if i == m.step {
			row, row2 = sel(" "+row, in, true), sel(row2, in, true)
		} else {
			row = " " + row
		}
		body = append(body, row, row2)
		if i == m.step {
			for _, l := range stepDetail(s, in) {
				body = append(body, l)
			}
		}
		for _, g := range ms.Gates {
			if g.After == s.ID {
				body = append(body, "  "+tOrng.Render(g.ID)+" "+gateMark(g.Status))
			}
		}
	}
	out := frame(W, H, tBold.Render(ms.Title), true, body, keys("esc", "back", "m", "models", "E", "edits"))
	if m.mode == modelEdit {
		pop := modelPopup(m)
		out = overlay(out, pop, 0, H-len(pop))
	}
	return out
}

func scopeName(m model) string {
	p := m.scope()
	if p.Scope == "" {
		return tText.Render("all")
	}
	return tText.Render(p.Scope)
}
