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

func overviewA(m model, n int) []string {
	ms := m.sel()
	in := n - 2
	var body []string
	body = append(body, " "+headerLine(ms, in-2), "")
	if m.mode == browse || m.mode == modelEdit || m.mode == picker {
		for _, l := range goalLines(ms, in-2) {
			body = append(body, " "+l)
		}
		body = append(body, " "+rule(in-2))
	}
	switch m.mode {
	case compose, proposal, accepted:
		steps := stepsBlock(ms, in-2, 2, false, false, true)
		for _, l := range steps {
			body = append(body, " "+l)
		}
		body = append(body, " "+rule(in-2))
		for _, l := range youSaid(m, in-2) {
			body = append(body, " "+l)
		}
		if m.mode == compose {
			body = append(body, "")
			for _, l := range composer(m, in-2, ms.Captain) {
				body = append(body, " "+l)
			}
			break
		}
		body = append(body, "")
		for _, l := range captainSaid(ms, in-2) {
			body = append(body, " "+l)
		}
		body = append(body, "")
		if m.mode == accepted {
			for _, l := range acceptedNote(ms, in-2, keptCount(m)) {
				body = append(body, " "+l)
			}
			break
		}
		for _, l := range diffBlock(m, in-2, true) {
			body = append(body, " "+l)
		}
	default:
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
	}
	return body
}

func footA(m model) string {
	switch m.mode {
	case proposal:
		return keys("A", "accept", "d", "drop hunk", "j/k", "hunk", "x", "discard")
	case compose:
		return keys("↵", "send", "esc", "cancel")
	}
	if m.focus == 1 {
		return keys("j/k", "step", "m", "model", "E", "edit with captain", "O", "open agent", "o", "open issue")
	}
	return keys("j/k", "mission", "tab", "overview", "p", "project", "E", "edit with captain")
}

func viewA(m model) []string {
	if m.width < 80 {
		return phoneA(m)
	}
	H := m.high
	side := sidebar(H, "Missions", 9)
	rw := m.width - 30
	p := projects[m.proj]
	head := []string{
		" " + right(tBold.Render("missions")+"  "+projectCrumb(p)+tFaint.Render(" ▾")+"   "+keys("p", "project", "[ ]", "cycle"), tGreen.Render("●")+tText.Render(" live")+" ", rw-3),
		rule(rw - 2),
		" " + statusTabs(p.Key),
	}
	header := frame(rw, 5, "", false, head, "")
	listW := 44
	ovW := rw - listW
	rows := listRows(m, listW, m.focus == 0 && m.mode == browse)
	ms := m.sel()
	title := tBold.Render(ms.Title) + " " + missionMark(ms.Status)
	ov := frame(ovW, H-5, title, m.focus == 1 || m.mode != browse, overviewA(m, ovW), footA(m))
	right := append(header, hjoin(pad(rows, H-5, listW), ov)...)
	out := hjoin(side, right)
	switch m.mode {
	case picker:
		out = overlay(out, pickerPopup(m), 32, 3)
	case modelEdit:
		out = overlay(out, modelPopup(m), 30+listW+ovW-50, 14+m.step)
	}
	return out
}

func statusTabs(p string) string {
	parts := []string{
		tGreen.Bold(true).Underline(true).Render("all") + tFaint.Render(" "+itoa(len(inProject(p)))),
		tOrng.Render("◆") + tText.Render(" your call ") + tFaint.Render(itoa(countStatus(p, "checkpoint"))),
		tYelw.Render("◉") + tText.Render(" running ") + tFaint.Render(itoa(countStatus(p, "running"))),
		tGreen.Render("○") + tText.Render(" ready ") + tFaint.Render(itoa(countStatus(p, "ready"))),
		tMuted.Render("✓ done ") + tFaint.Render(itoa(countStatus(p, "done"))),
	}
	return strings.Join(parts, tFaint.Render(" │ "))
}

func phoneA(m model) []string {
	W, H := m.width, m.high
	p := projects[m.proj]
	if m.phonePage == 0 && m.mode != compose && m.mode != proposal && m.mode != accepted {
		var out []string
		out = append(out, frame(W, 4, "", false, []string{
			" " + right(tBold.Render("missions"), tGreen.Render("●")+" ", W-4),
			" " + projectCrumb(p) + tFaint.Render(" ▾") + "  " + tFaint.Render(itoa(len(inProject(p.Key)))),
		}, "")...)
		out = append(out, listRows(m, W, true)...)
		out = pad(out, H-1, W)
		out[H-2] = " " + keys("↵", "open", "p", "project", "[ ]", "cycle")
		if m.mode == picker {
			pop := pickerPopup(m)
			for i := range pop {
				pop[i] = fit(pop[i], W)
			}
			out = overlay(out, pop, 0, 4)
		}
		return out
	}
	ms := m.sel()
	in := W - 2
	var body []string
	body = append(body, " "+tMuted.Render(ms.Handle), " "+trackerLink(ms)+tFaint.Render(" · synced "+ms.Synced))
	if ms.Captain != "" {
		body = append(body, " "+tYelw.Render("▐CAP▌")+" "+tText.Render(ms.Captain))
	}
	body = append(body, "")
	for _, l := range wrap(ms.Goal, in-2) {
		body = append(body, " "+tText.Render(l))
	}
	body = append(body, " "+rule(in-2))
	if m.mode == compose || m.mode == proposal || m.mode == accepted {
		for _, l := range youSaid(m, in-2) {
			body = append(body, " "+l)
		}
		if m.mode == compose {
			body = append(body, "")
			for _, l := range composer(m, in-2, ms.Captain) {
				body = append(body, " "+l)
			}
		} else {
			body = append(body, "")
			for _, l := range captainSaid(ms, in-2) {
				body = append(body, " "+l)
			}
			body = append(body, "")
			if m.mode == accepted {
				for _, l := range acceptedNote(ms, in-2, keptCount(m)) {
					body = append(body, " "+l)
				}
			} else {
				for _, l := range diffBlock(m, in-2, true) {
					body = append(body, " "+l)
				}
			}
		}
		body = body[min(len(body), 6):]
	} else {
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
	}
	foot := keys("esc", "back", "m", "model", "E", "edit")
	if m.mode == proposal {
		foot = keys("A", "accept", "d", "drop", "x", "discard")
	}
	if m.mode == compose {
		foot = keys("↵", "send", "esc", "cancel")
	}
	out := frame(W, H, tBold.Render(ms.Title), true, body, foot)
	if m.mode == modelEdit {
		pop := modelPopup(m)
		out = overlay(out, pop, 0, H-len(pop))
	}
	return out
}
