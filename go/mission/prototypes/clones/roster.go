package main

import (
	"fmt"
	"sort"
	"strings"
)

func (a *app) rosterList() (run, hist []*node) {
	run = running(a.roots)
	hist = finished(a.roots, a.window)
	sort.SliceStable(hist, func(i, j int) bool {
		switch a.sortBy {
		case 1:
			return hist[i].cost > hist[j].cost
		case 2:
			return hist[i].dur > hist[j].dur
		}
		return hist[i].ago < hist[j].ago
	})
	return
}

func (a *app) rosterSel() *node {
	run, hist := a.rosterList()
	all := append(run, hist...)
	if a.proto >= 3 {
		all = a.order()
	}
	if len(all) == 0 {
		return nil
	}
	a.cursor = min(a.cursor, len(all)-1)
	return all[a.cursor]
}

func (a *app) rosterKey(k string) {
	if k == "enter" {
		if a.drill == nil {
			a.drill = a.rosterSel()
		}
	}
}

func when(ago int) string {
	switch ago {
	case 0:
		return "today"
	case 1:
		return "yesterday"
	}
	return fmt.Sprintf("%dd ago", ago)
}

func (a *app) roster() string {
	if a.drill != nil {
		return a.rosterDrill()
	}
	if a.width < 80 {
		return a.rosterPhone()
	}
	run, hist := a.rosterList()
	burn := 0.0
	for _, r := range run {
		burn += r.burn
	}
	body := []string{a.summary(), ""}
	body = append(body, " "+sAccent.Render("● RUNNING NOW")+sMuted.Render(fmt.Sprintf("  %d clones  ", len(run)))+sAccent.Render(usd(burn)+"/h")+sMuted.Render("  combined burn"))
	body = append(body, a.rule())
	pathW := 37
	for i, n := range run {
		name := fg(roleColor(n.agent)).Bold(true).Render(padR(n.agent, 11))
		where := n.where
		ws := sMuted
		if strings.Contains(where, "modal") {
			ws = sWarn
		}
		l1 := " " + sAccent.Render("●") + " " + name + padR(sText.Render(n.path()), pathW) + padR(sGrey2.Render(n.harness+" · "+n.model), 22) + padR(ws.Render(where), 16) +
			padL(sText.Render(dur(n.dur)), 7) + padL(qmark(n.q)+fg(gbFg).Bold(true).Render(usd(n.cost)), 10) + padL(sAccent.Render(usd(n.burn)+"/h"), 10) + "  " + spark(n.spark)
		l2 := "     " + sFaint.Render("└ ") + padR(sText.Render(n.activity), pathW+9) +
			sMuted.Render("in ") + sText.Render(tok(n.in)) + sMuted.Render("  out ") + sText.Render(tok(n.out)) + sMuted.Render("  cache ") + sText.Render(tok(n.cr)) +
			sMuted.Render(fmt.Sprintf("  hit %.0f%%", float64(n.cr)/float64(n.in+n.cr)*100))
		if i == a.cursor {
			l1, l2 = selRow(l1, a.width), selRow(l2, a.width)
		}
		body = append(body, l1, l2)
	}
	body = append(body, "")
	sortLabel := []string{"newest", "cost ▾", "time ▾"}[a.sortBy]
	body = append(body, " "+sBright.Render("HISTORY")+sMuted.Render(fmt.Sprintf("  %s · %d sessions · sort ", windows[a.window], len(hist)))+sText.Render(sortLabel))
	body = append(body, a.rule())
	hdr := "   " + padR(sMuted.Render("WHEN"), 10) + padR(sMuted.Render("AGENT"), 11) + padR(sMuted.Render("PROJECT › MISSION › STEP"), pathW) + padR(sMuted.Render("HARNESS · MODEL"), 22) + padR(sMuted.Render("WHERE"), 16) +
		padL(sMuted.Render("TIME"), 7) + padL(sMuted.Render("COST"), 10) + padL(sMuted.Render("TOKENS"), 10) + "  " + sMuted.Render("SHARE OF WINDOW")
	body = append(body, hdr)
	tot := 0.0
	for _, h := range hist {
		tot += h.cost
	}
	for i, n := range hist {
		share := 0.0
		if tot > 0 {
			share = n.cost / tot
		}
		bar := sLink.Render(strings.Repeat("━", int(share*30))) + sLine.Render(strings.Repeat("─", 30-int(share*30)))
		l := " " + stateDot(n.state) + " " + padR(sMuted.Render(when(n.ago)), 10) + fg(roleColor(n.agent)).Render(padR(n.agent, 11)) + padR(sText.Render(n.path()), pathW) +
			padR(sGrey2.Render(n.harness+" · "+n.model), 22) + padR(sMuted.Render(n.where), 16) + padL(sText.Render(dur(n.dur)), 7) +
			padL(qmark(n.q)+sText.Render(usd(n.cost)), 10) + padL(sText.Render(tok(n.in+n.out+n.cr+n.cw)), 10) + "  " + bar
		if i+len(run) == a.cursor {
			l = selRow(l, a.width)
		}
		body = append(body, l)
	}
	if a.popup {
		if sel := a.rosterSel(); sel != nil {
			p := a.openPopup(sel, 76)
			body = overlay(body, p, a.width-76, 3)
		}
	}
	return a.frame(body, a.footer("j/k", "move", "⏎", "drill in", "O", "open in Rex", "s", "sort", "w", "window", "1·2·3", "prototype"))
}

func (a *app) rosterDrill() string {
	n := a.drill
	if a.width < 80 {
		return a.rosterDrillPhone()
	}
	step := n.parent
	mission := step.parent
	st, mt := step.sum(2), mission.sum(2)
	body := []string{
		" " + sMuted.Render("Clones › ") + sText.Render(n.path()) + sMuted.Render(" › ") + fg(roleColor(n.agent)).Bold(true).Render(n.agent),
		"",
	}
	leftW := a.width - 60
	var left []string
	left = append(left, " "+stateDot(n.state)+" "+fg(roleColor(n.agent)).Bold(true).Render(n.agent)+sMuted.Render("  "+n.harness+" · "+n.model+" · "+n.where+" · session ")+sLink.Render(n.session))
	left = append(left, "")
	left = append(left, "   "+padR(sMuted.Render("TURN"), 7)+padR(sMuted.Render("WHAT"), 32)+padL(sMuted.Render("IN"), 7)+padL(sMuted.Render("OUT"), 7)+padL(sMuted.Render("CACHE"), 8)+padL(sMuted.Render("COST"), 8)+padL(sMuted.Render("TIME"), 6)+"  "+sMuted.Render("COST PER TURN"))
	hi := 0.0
	for _, t := range n.turns {
		hi = max(hi, t.cost)
	}
	for i, t := range n.turns {
		bw := int(t.cost / hi * 18)
		dot := sFaint.Render("✓")
		if i == len(n.turns)-1 && n.state == "running" {
			dot = sAccent.Render("●")
		}
		left = append(left, " "+dot+" "+padR(sMuted.Render(t.at), 7)+padR(sText.Render(t.note), 32)+padL(sText.Render(tok(t.in)), 7)+padL(sText.Render(tok(t.out)), 7)+padL(sText.Render(tok(t.cr)), 8)+padL(sText.Render(usd(t.cost)), 8)+padL(sText.Render(dur(t.dur)), 6)+"  "+sLink.Render(strings.Repeat("█", bw)))
	}
	left = append(left, "", "   "+sMuted.Render("cache read grows each turn: the context is re-read; ")+sText.Render("hit "+fmt.Sprintf("%.0f%%", float64(n.cr)/float64(n.in+n.cr)*100)))
	left = append(left, "", " "+sBright.Render("SIBLINGS IN "+step.id))
	for _, s := range step.kids {
		mark := "  "
		if s == n {
			mark = sAccent.Render("› ")
		}
		left = append(left, " "+mark+stateDot(s.state)+" "+fg(roleColor(s.agent)).Render(padR(s.agent, 11))+padR(sGrey2.Render(s.harness), 8)+padL(sText.Render(usd(s.cost)), 8)+padL(sMuted.Render(dur(s.dur)), 7))
	}
	right := box("Rolls up to", []string{
		" " + padR(sMuted.Render("this clone"), 16) + padL(qmark(n.q)+fg(gbFg).Bold(true).Render(usd(n.cost)), 9) + padL(sText.Render(dur(n.dur)), 8),
		" " + padR(sMuted.Render("step "+step.id), 16) + padL(sText.Render(usd(st.cost)), 9) + padL(sText.Render(dur(st.dur)), 8),
		" " + padR(sMuted.Render("mission "+mission.id), 16) + padL(sText.Render(usd(mt.cost)), 9) + padL(sText.Render(dur(mt.dur)), 8),
		" " + padR(sMuted.Render("project"), 16) + padL(sText.Render(usd(mission.parent.sum(a.window).cost)), 9) + sMuted.Render("  "+windows[a.window]),
		"",
		" " + sMuted.Render("burn ") + sAccent.Render(usd(n.burn)+"/h") + "  " + spark(n.spark),
		" " + sMuted.Render("tokens ") + tokenMix(n.in, n.out, n.cr, n.cw, 30),
		" " + sFaint.Render("■ in ") + sLink.Render("■") + sFaint.Render(" out ") + sAccent.Render("■") + sFaint.Render(" cache r ") + sWarn.Render("■") + sFaint.Render(" cache w"),
	}, 58, false)
	open := a.openPopup(n, 58)
	right = append(right, open...)
	for i := 0; i < max(len(left), len(right)); i++ {
		l, r := "", ""
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		body = append(body, padR(l, leftW)+"  "+r)
	}
	return a.frame(body, a.footer("esc", "back", "⏎", "focus / revive", "t", "transcript", "y", "copy session", "1·2·3", "prototype"))
}

func tokenMix(in, out, cr, cw int64, width int) string {
	total := float64(in + out + cr + cw)
	seg := func(v int64, c string) string {
		n := int(float64(v) / total * float64(width))
		if v > 0 && n == 0 {
			n = 1
		}
		return fg(c).Render(strings.Repeat("■", n))
	}
	return seg(in, gbFg0) + seg(out, gbBlue) + seg(cr, gbGreen) + seg(cw, gbOrng)
}

func (a *app) rosterPhone() string {
	run, hist := a.rosterList()
	burn := 0.0
	for _, r := range run {
		burn += r.burn
	}
	body := []string{a.summary(), "", " " + sAccent.Render("● RUNNING") + sMuted.Render(fmt.Sprintf(" %d · ", len(run))) + sAccent.Render(usd(burn)+"/h"), a.rule()}
	for i, n := range run {
		l1 := " " + fg(roleColor(n.agent)).Bold(true).Render(padR(n.agent, 10)) + padR(sText.Render(n.parent.parent.id+" › "+n.parent.id), 14) + padL(qmark(n.q)+fg(gbFg).Bold(true).Render(usd(n.cost)), 8) + padL(sMuted.Render(dur(n.dur)), 6)
		ws := sMuted
		if strings.Contains(n.where, "modal") {
			ws = sWarn
		}
		l2 := " " + spark(n.spark) + " " + sAccent.Render(usd(n.burn)+"/h") + "  " + ws.Render(n.where)
		l3 := " " + sFaint.Render(padR(n.activity, a.width-2))
		if i == a.cursor {
			l1, l2, l3 = selRow(l1, a.width), selRow(l2, a.width), selRow(l3, a.width)
		}
		body = append(body, l1, l2, l3, "")
	}
	body = append(body, " "+sBright.Render("HISTORY")+sMuted.Render(" · "+windows[a.window]), a.rule())
	for i, n := range hist {
		l := " " + stateDot(n.state) + " " + fg(roleColor(n.agent)).Render(padR(n.agent, 10)) + padR(sText.Render(n.parent.parent.id+" › "+n.parent.id), 14) + padL(qmark(n.q)+sText.Render(usd(n.cost)), 8) + padL(sMuted.Render(dur(n.dur)), 7)
		if i+len(run) == a.cursor {
			l = selRow(l, a.width)
		}
		body = append(body, l)
	}
	return a.frame(body, a.footer("⏎", "details", "O", "open", "w", "when"))
}

func (a *app) rosterDrillPhone() string {
	n := a.drill
	body := []string{
		" " + sMuted.Render("‹ ") + sText.Render(n.parent.parent.id+" › "+n.parent.id) + sMuted.Render(" › ") + fg(roleColor(n.agent)).Bold(true).Render(n.agent),
		" " + sGrey2.Render(n.harness+" · "+n.model) + sMuted.Render(" · "+n.where),
		"",
		" " + fg(gbFg).Bold(true).Render(usd(n.cost)) + sMuted.Render(" · ") + sText.Render(dur(n.dur)) + sMuted.Render(" · ") + sAccent.Render(usd(n.burn)+"/h") + " " + spark(n.spark),
		" " + tokenMix(n.in, n.out, n.cr, n.cw, a.width-4),
		" " + sMuted.Render("in ") + sText.Render(tok(n.in)) + sMuted.Render(" out ") + sText.Render(tok(n.out)) + sMuted.Render(" cache ") + sText.Render(tok(n.cr)),
		"", " " + sBright.Render("TURNS"), a.rule(),
	}
	hi := 0.0
	for _, t := range n.turns {
		hi = max(hi, t.cost)
	}
	for _, t := range n.turns {
		body = append(body, " "+sMuted.Render(t.at)+" "+padR(sText.Render(t.note), a.width-24)+padL(sText.Render(usd(t.cost)), 7)+" "+sLink.Render(strings.Repeat("█", int(t.cost/hi*6))))
	}
	body = append(body, "")
	body = append(body, a.openPopupPhone(n)...)
	return a.frame(body, a.footer("‹", "back", "⏎", "focus", "t", "transcript"))
}
