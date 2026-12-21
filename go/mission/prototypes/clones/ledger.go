package main

import (
	"fmt"
	"strings"
)

type row struct {
	n     *node
	depth int
}

func (a *app) rows() []row {
	var out []row
	var walk func(n *node, d int)
	walk = func(n *node, d int) {
		t := n.sum(a.window)
		if t.n == 0 {
			return
		}
		if a.runningOnly && t.running == 0 {
			return
		}
		out = append(out, row{n, d})
		if n.open || n.kind == kStep && a.sortBy > 0 {
			for _, c := range sortKids(n.kids, a.sortBy, a.window) {
				walk(c, d+1)
			}
		}
	}
	for _, r := range sortKids(a.roots, a.sortBy, a.window) {
		walk(r, 0)
	}
	return out
}

func (a *app) selected() *node {
	rs := a.rows()
	if len(rs) == 0 {
		return nil
	}
	a.cursor = min(a.cursor, len(rs)-1)
	return rs[a.cursor].n
}

func (a *app) ledgerKey(k string) {
	n := a.selected()
	if n == nil {
		return
	}
	switch k {
	case "enter", "space", "l", "h":
		if len(n.kids) > 0 {
			n.open = !n.open
		}
	case "E":
		var all func(*node)
		all = func(x *node) {
			x.open = true
			for _, c := range x.kids {
				all(c)
			}
		}
		for _, r := range a.roots {
			all(r)
		}
	}
}

func glyph(n *node) string {
	if len(n.kids) == 0 {
		return " "
	}
	if n.open {
		return "▾"
	}
	return "▸"
}

func nameStyle(n *node) string {
	switch n.kind {
	case kProject:
		return sBright.Render(n.label())
	case kMission:
		return fg(gbFg).Render(n.label())
	case kStep:
		if n.id == "" {
			return sText.Render(n.label())
		}
		return sAccent.Render(n.id) + "  " + sText.Render(n.title)
	}
	return fg(roleColor(n.agent)).Render(n.label())
}

func (a *app) ledger() string {
	if a.width < 80 {
		return a.ledgerPhone()
	}
	rs := a.rows()
	if a.cursor >= len(rs) {
		a.cursor = len(rs) - 1
	}
	cols := []struct {
		h string
		w int
	}{{"HARNESS", 8}, {"MODEL", 12}, {"WHERE", 15}, {"IN", 7}, {"OUT", 6}, {"CACHE R", 8}, {"CACHE W", 8}, {"COST", 9}, {"TIME", 7}, {"BURN", 9}}
	fixed := 0
	for _, c := range cols {
		fixed += c.w + 1
	}
	nameW := a.width - fixed - 4
	sortLabel := []string{"tree order", "cost ▾", "time ▾"}[a.sortBy]
	filt := ""
	if a.runningOnly {
		filt = sMuted.Render("  filter ") + sAccent.Render("running only")
	}
	body := []string{a.summary(), "", " " + sMuted.Render("sort ") + sText.Render(sortLabel) + filt}
	hdr := "   " + padR(sMuted.Render("PROJECT › MISSION › STEP › AGENT"), nameW)
	for i, c := range cols {
		if i >= 3 {
			hdr += " " + padL(sMuted.Render(c.h), c.w)
		} else {
			hdr += " " + padR(sMuted.Render(c.h), c.w)
		}
	}
	body = append(body, hdr, a.rule())
	for i, r := range rs {
		n := r.n
		t := n.sum(a.window)
		ind := strings.Repeat("  ", r.depth)
		name := ind + sMuted.Render(glyph(n)) + " " + nameStyle(n)
		if n.kind != kAttempt && n.kind != kProject {
			name += "  " + sFaint.Render(fmt.Sprintf("%d", t.n))
		}
		dot := " "
		if n.kind != kProject {
			dot = stateDot(n.state)
			if n.kind != kAttempt && t.running > 0 {
				dot = sAccent.Render("●")
			}
		}
		line := " " + dot + " " + padR(name, nameW)
		harness, model, where := "", "", ""
		if n.kind == kAttempt {
			harness, model, where = sGrey2.Render(n.harness), sGrey2.Render(n.model), sMuted.Render(n.where)
		}
		cw := tok(t.cw)
		if t.cwMissing && t.cw == 0 {
			cw = sFaint.Render("—")
		} else {
			cw = sText.Render(cw)
		}
		burn := ""
		if t.running > 0 && t.burn > 0 {
			burn = sAccent.Render(usd(t.burn) + "/h")
		}
		costStyle := sText
		if n.kind != kAttempt {
			costStyle = fg(gbFg).Bold(true)
		}
		vals := []string{harness, model, where,
			sText.Render(tok(t.in)), sText.Render(tok(t.out)), sText.Render(tok(t.cr)), cw,
			qmark(t.q) + costStyle.Render(usd(t.cost)), sText.Render(dur(t.dur)), burn}
		for j, c := range cols {
			if j >= 3 {
				line += " " + padL(vals[j], c.w)
			} else {
				line += " " + padR(vals[j], c.w)
			}
		}
		if i == a.cursor {
			line = selRow(line, a.width)
		}
		body = append(body, line)
	}
	body = append(body, "", " "+sWarn.Render("~")+sMuted.Render(" estimated (cloud turn still running: last checkpoint × burn)   ")+
		sFaint.Render("—")+sMuted.Render(" not recorded by the harness   ")+sFaint.Render("·")+sMuted.Render(" zero   TIME is agent time; parents sum their children"))
	sel := a.selected()
	if sel != nil {
		body = append(body, "", " "+sMuted.Render("selected ")+sText.Render(sel.path())+a.sessionHint(sel))
	}
	if a.popup && sel != nil {
		p := a.openPopup(sel, 76)
		body = overlay(body, p, a.width-76, len(body)-len(p)-1)
	}
	if a.sources {
		p := sourcesPopup(96)
		body = overlay(body, p, (a.width-96)/2, 6)
	}
	return a.frame(body, a.footer("j/k", "move", "⏎", "fold", "E", "expand all", "s", "sort", "w", "window", "f", "running only", "O", "open in Rex", "?", "data sources", "1·2·3", "prototype"))
}

func (a *app) sessionHint(n *node) string {
	at := n
	if n.kind != kAttempt {
		return ""
	}
	return sMuted.Render("   session ") + sLink.Render(at.harness+":"+at.session)
}

func target(n *node) *node {
	if n.kind == kAttempt {
		return n
	}
	var best *node
	var walk func(*node)
	walk = func(x *node) {
		if x.kind == kAttempt && x.state != "queued" {
			if best == nil || x.state == "running" && best.state != "running" || x.ago < best.ago {
				best = x
			}
		}
		for _, c := range x.kids {
			walk(c)
		}
	}
	walk(n)
	return best
}

func (a *app) openPopup(sel *node, width int) []string {
	t := target(sel)
	var lines []string
	if t == nil {
		return box("Open in Rex", []string{sMuted.Render(" nothing has run here yet")}, width, true)
	}
	who := fg(roleColor(t.agent)).Render(t.agent) + sMuted.Render(" · ") + sText.Render(t.path()) + sMuted.Render(" · ") + sGrey2.Render(t.harness)
	lines = append(lines, " "+who)
	if sel.kind != kAttempt {
		lines = append(lines, " "+sFaint.Render("a group opens its latest or running attempt"))
	}
	lines = append(lines, "")
	opt := func(k, verb, desc string) string {
		return " " + sKey.Render(k) + "  " + sBright.Render(padR(verb, 11)) + sText.Render(desc)
	}
	cmd := func(s string) string { return "     " + sFaint.Render("$ "+s) }
	cloud := strings.Contains(t.where, "modal")
	switch {
	case t.state == "running" && !cloud:
		lines = append(lines,
			opt("⏎", "focus", "its live pane: "+t.seat),
			cmd("mission open --actor "+t.agent),
			opt("z", "maximize", "the pane inside its tab"),
			opt("t", "transcript", "read-only pager, no input"))
	case t.state == "running" && cloud:
		lines = append(lines,
			" "+sWarn.Render("no pane: ")+sText.Render("this turn runs in Modal, "+t.seat),
			opt("⏎", "follow", "tail the turn's thread and checkpoints in a Rex float"),
			cmd("mission open --actor "+t.agent+"  → following"),
			opt("r", "revive", "after the turn ends: pull its state blob, resume here"),
			opt("t", "transcript", "last checkpoint, read-only"))
	case cloud:
		lines = append(lines,
			opt("⏎", "revive", "pull state blob, unpack, resume in a float on lab"),
			cmd("mission open --actor "+t.agent+" --session "+t.session+"  → revived"),
			opt("t", "transcript", "from the blob, read-only"),
			opt("y", "copy", t.harness+" --resume "+t.session))
	default:
		lines = append(lines,
			opt("⏎", "revive", "resume "+t.harness+" "+t.session+" in a float in the captain's tab"),
			cmd("mission open --actor "+t.agent+" --session "+t.session+"  → revived"),
			opt("t", "transcript", "read-only pager"),
			opt("y", "copy", "session id"))
	}
	return box("Open in Rex", lines, width, true)
}

func sourcesPopup(width int) []string {
	r := func(h, in, out, cr, cw, cost, t string) string {
		return " " + padR(sBright.Render(h), 16) + padR(in, 9) + padR(out, 9) + padR(cr, 11) + padR(cw, 11) + padR(cost, 14) + t
	}
	ok, est, no := sAccent.Render("✓"), sWarn.Render("~"), sAlert.Render("—")
	lines := []string{
		" " + sMuted.Render("what each harness records, per turn"),
		"",
		r("", sMuted.Render("input"), sMuted.Render("output"), sMuted.Render("cache read"), sMuted.Render("cache write"), sMuted.Render("cost"), sMuted.Render("time")),
		r("pi", ok, ok, ok, ok, ok+sMuted.Render(" its own"), ok+sMuted.Render(" per message")),
		r("claude", ok, ok, ok, ok, est+sMuted.Render(" rates"), ok+sMuted.Render(" per message")),
		r("codex", ok, ok, ok, no, est+sMuted.Render(" rates"), ok+sMuted.Render(" per event")),
		r("modal", est, est, est, est, est+sMuted.Render(" rates"), est+sMuted.Render(" blob")),
		"",
		" " + sMuted.Render("rates: ") + sText.Render("~/.config/mission/rates.yaml") + sMuted.Render("  model → $/Mtok in, out, cache r, cache w"),
		" " + sWarn.Render("every $ on this screen uses placeholder rates"),
	}
	return box("Data sources", lines, width, true)
}

func (a *app) ledgerPhone() string {
	rs := a.rows()
	if a.cursor >= len(rs) {
		a.cursor = len(rs) - 1
	}
	nameW := a.width - 18
	body := []string{a.summary(), " " + sMuted.Render("sort ") + sText.Render([]string{"tree", "cost ▾", "time ▾"}[a.sortBy]), a.rule()}
	for i, r := range rs {
		n := r.n
		t := n.sum(a.window)
		ind := strings.Repeat(" ", r.depth)
		label := nameStyle(n)
		if n.kind == kProject {
			label = sBright.Render(n.id)
		}
		dot := " "
		if n.kind != kProject {
			dot = stateDot(n.state)
			if n.kind != kAttempt && t.running > 0 {
				dot = sAccent.Render("●")
			}
		}
		line := dot + ind + sMuted.Render(glyph(n)) + padR(label, nameW-r.depth) + padL(qmark(t.q)+sText.Render(usd(t.cost)), 8) + padL(sMuted.Render(dur(t.dur)), 7)
		if i == a.cursor {
			body = append(body, selRow(line, a.width))
			det := "   " + sMuted.Render("in ") + sText.Render(tok(t.in)) + sMuted.Render(" out ") + sText.Render(tok(t.out)) + sMuted.Render(" cache ") + sText.Render(tok(t.cr))
			body = append(body, det)
			if n.kind == kAttempt {
				body = append(body, "   "+sGrey2.Render(n.harness+" · "+n.model)+sMuted.Render(" · "+n.where))
				if t.burn > 0 {
					body = append(body, "   "+sAccent.Render(usd(t.burn)+"/h burn"))
				}
				body = append(body, "   "+sKey.Render("O")+" "+sMuted.Render("open in Rex"))
			}
			continue
		}
		body = append(body, line)
	}
	if a.popup {
		if sel := a.selected(); sel != nil {
			p := a.openPopupPhone(sel)
			body = overlay(body, p, 0, a.height-2-len(p)-2)
		}
	}
	return a.frame(body, a.footer("⏎", "fold", "s", "sort", "O", "open", "w", "when"))
}

func (a *app) openPopupPhone(sel *node) []string {
	t := target(sel)
	if t == nil {
		return nil
	}
	cloud := strings.Contains(t.where, "modal")
	lines := []string{" " + fg(roleColor(t.agent)).Render(t.agent) + sMuted.Render(" · ") + sText.Render(t.parent.id) + sMuted.Render(" · ") + sGrey2.Render(t.harness)}
	switch {
	case t.state == "running" && !cloud:
		lines = append(lines, " "+sKey.Render("⏎")+" "+sBright.Render("focus")+sMuted.Render(" live pane"), " "+sKey.Render("t")+" "+sText.Render("transcript"))
	case cloud && t.state == "running":
		lines = append(lines, " "+sWarn.Render("in Modal, no pane"), " "+sKey.Render("⏎")+" "+sBright.Render("follow")+sMuted.Render(" the thread"))
	default:
		lines = append(lines, " "+sKey.Render("⏎")+" "+sBright.Render("revive")+sMuted.Render(" in a float"), " "+sKey.Render("t")+" "+sText.Render("transcript"))
	}
	return box("Open in Rex", lines, a.width, true)
}
