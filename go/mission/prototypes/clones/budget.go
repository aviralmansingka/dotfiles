package main

import (
	"fmt"
	"sort"
	"strings"

	lg "charm.land/lipgloss/v2"
)

var metrics = []string{"cost", "time", "tokens"}

func (a *app) val(n *node) float64 {
	t := n.sum(a.window)
	switch a.metric {
	case 1:
		return t.dur.Minutes()
	case 2:
		return float64(t.in + t.out + t.cr + t.cw)
	}
	return t.cost
}

func (a *app) fmtVal(v float64) string {
	switch a.metric {
	case 1:
		return dur(timeMin(v))
	case 2:
		return tok(int64(v))
	}
	return usd(v)
}

func (a *app) budgetKids() []*node {
	var kids []*node
	if a.zoom == nil {
		kids = a.roots
	} else {
		kids = a.zoom.kids
	}
	var out []*node
	for _, k := range kids {
		t := k.sum(a.window)
		if t.n == 0 || a.runningOnly && t.running == 0 {
			continue
		}
		out = append(out, k)
	}
	if a.sortBy != 0 {
		sort.SliceStable(out, func(i, j int) bool { return a.val(out[i]) > a.val(out[j]) })
	}
	return out
}

func (a *app) budgetSel() *node {
	k := a.budgetKids()
	if len(k) == 0 {
		return nil
	}
	a.cursor = min(a.cursor, len(k)-1)
	return k[a.cursor]
}

func (a *app) budgetKey(k string) {
	if k == "enter" || k == "l" {
		if s := a.budgetSel(); s != nil && len(s.kids) > 0 {
			a.zoom = s
			a.cursor = 0
		}
	}
	if k == "h" && a.zoom != nil {
		a.zoom = a.zoom.parent
		a.cursor = 0
	}
}

var segColors = []string{gbBlue, gbAqua, gbPurp, gbYelw, gbGreen, gbOrng}

func (a *app) segments(n *node, width int, scale float64) string {
	if width <= 0 {
		return ""
	}
	if len(n.kids) == 0 {
		return a.seg(n, width, roleColor(n.agent), n.agent)
	}
	var b strings.Builder
	used := 0
	kids := n.kids
	for i, c := range kids {
		v := a.val(c)
		if v == 0 {
			continue
		}
		sw := int(v/scale*float64(width) + 0.5)
		if i == len(kids)-1 {
			sw = width - used
		}
		if sw <= 0 {
			continue
		}
		if used+sw > width {
			sw = width - used
		}
		col := segColors[i%len(segColors)]
		label := c.id
		if c.kind == kAttempt {
			col, label = roleColor(c.agent), c.agent
		}
		if c.kind == kStep && c.id == "" {
			label = c.title
		}
		b.WriteString(a.seg(c, sw, col, label))
		used += sw
	}
	return b.String()
}

func (a *app) seg(c *node, sw int, col, label string) string {
	t := c.sum(a.window)
	st := lg.NewStyle().Background(lg.Color(col)).Foreground(lg.Color(gbBg0))
	if t.running > 0 {
		st = st.Bold(true)
	}
	if c.state == "failed" {
		st = st.Background(lg.Color(gbRed))
	}
	txt := label
	if t.running > 0 {
		txt = "● " + label
	}
	if sw < 3 {
		txt = ""
	}
	s := padR(" "+txt, sw)
	if sw >= 2 {
		s = padR(" "+txt, sw-1) + " "
	}
	out := st.Render(s)
	if sw > 1 {
		out = st.Render(padR(" "+txt, sw-1)) + lg.NewStyle().Background(lg.Color(col)).Foreground(lg.Color(gbBg0)).Render("▕")
	}
	return out
}

func (a *app) crumb() string {
	parts := []string{sMuted.Render("all projects")}
	var chain []*node
	for p := a.zoom; p != nil; p = p.parent {
		chain = append([]*node{p}, chain...)
	}
	for _, p := range chain {
		parts = append(parts, sBright.Render(p.label()))
	}
	return " " + strings.Join(parts, sMuted.Render(" › "))
}

func (a *app) budget() string {
	if a.width < 80 {
		return a.budgetPhone()
	}
	kids := a.budgetKids()
	sel := a.budgetSel()
	detailW := 54
	leftW := a.width - detailW - 2
	total := 0.0
	for _, k := range kids {
		total += a.val(k)
	}
	hi := 0.0
	for _, k := range kids {
		hi = max(hi, a.val(k))
	}
	mchips := ""
	for i, s := range metrics {
		mchips += chip(s, i == a.metric)
	}
	body := []string{a.summary(), "", a.crumb() + strings.Repeat(" ", max(1, a.width-w(a.crumb())-w(mchips)-16)) + sMuted.Render("size by ") + mchips, ""}
	var left []string
	nameW := 26
	barW := leftW - nameW - 19
	whole := " " + padR(sMuted.Render("whole window"), nameW) + padL(fg(gbFg).Bold(true).Render(a.fmtVal(total)), 9) + "  "
	var wb strings.Builder
	used := 0
	for i, k := range kids {
		sw := int(a.val(k) / total * float64(barW))
		if i == len(kids)-1 {
			sw = barW - used
		}
		label := k.id
		if k.kind == kProject {
			label = k.id + " › " + k.title
		}
		if k.kind == kStep && k.id == "" {
			label = k.title
		}
		if k.kind == kAttempt {
			label = k.agent
		}
		wb.WriteString(a.seg(k, sw, segColors[i%len(segColors)], label))
		used += sw
	}
	left = append(left, whole+wb.String(), "")
	for _, k := range kids {
		v := a.val(k)
		label := nameStyle(k)
		t := k.sum(a.window)
		dot := stateDot(k.state)
		if t.running > 0 {
			dot = sAccent.Render("●")
		}
		if k.kind == kProject {
			dot = " "
		}
		more := ""
		if len(k.kids) > 0 {
			more = sMuted.Render(" ›")
		}
		bw := int(v / hi * float64(barW))
		line := dot + " " + padR(label+more, nameW-1) + padL(qmark(t.q)+sText.Render(a.fmtVal(v)), 9) + "  " + a.segments(k, bw, v) + strings.Repeat(" ", max(0, barW-bw))
		pct := sFaint.Render(fmt.Sprintf(" %2.0f%%", v/total*100))
		line = padR(line, leftW-5) + pct
		if k == sel {
			line = selRow(line, leftW)
		}
		left = append(left, line, "")
	}
	left = append(left, " "+sMuted.Render("bars: each row scaled to the largest; segments are its children   ")+sAccent.Render("●")+sMuted.Render(" running   ")+lg.NewStyle().Background(lg.Color(gbRed)).Render("  ")+sMuted.Render(" failed"))
	var right []string
	if sel != nil {
		right = a.details(sel, detailW)
	}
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
	return a.frame(body, a.footer("j/k", "move", "⏎/l", "zoom in", "esc/h", "zoom out", "m", "size by", "s", "sort", "w", "window", "f", "running", "O", "open in Rex", "1·2·3", "prototype"))
}

func (a *app) details(n *node, width int) []string {
	t := n.sum(a.window)
	row := func(k, v string) string { return " " + padR(sMuted.Render(k), 14) + v }
	hit := 0.0
	if t.in+t.cr > 0 {
		hit = float64(t.cr) / float64(t.in+t.cr) * 100
	}
	cw := sText.Render(tok(t.cw))
	if t.cwMissing {
		cw += sFaint.Render("  + codex: not recorded")
	}
	lines := []string{" " + sText.Render(n.path())}
	if n.kind == kAttempt {
		lines = append(lines, " "+fg(roleColor(n.agent)).Bold(true).Render(n.agent)+sMuted.Render(" · "+n.harness+" · "+n.model+" · "+n.where))
	} else {
		lines = append(lines, " "+sMuted.Render(fmt.Sprintf("%d attempts · ", t.n))+sAccent.Render(fmt.Sprintf("%d running", t.running)))
	}
	lines = append(lines, "",
		row("cost", qmark(t.q)+fg(gbFg).Bold(true).Render(usd(t.cost))+sFaint.Render("  placeholder rates")),
		row("agent time", sText.Render(dur(t.dur))),
		row("input", sText.Render(tok(t.in))),
		row("output", sText.Render(tok(t.out))),
		row("cache read", sText.Render(tok(t.cr))+sMuted.Render(fmt.Sprintf("  %.0f%% hit", hit))),
		row("cache write", cw),
	)
	if t.running > 0 {
		lines = append(lines, row("burn", sAccent.Render(usd(t.burn)+"/h")))
	}
	lines = append(lines, "", " "+tokenMix(t.in, t.out, t.cr, t.cw, width-4),
		" "+sFaint.Render("■ in ")+sLink.Render("■")+sFaint.Render(" out ")+sAccent.Render("■")+sFaint.Render(" cache r ")+sWarn.Render("■")+sFaint.Render(" cache w"))
	if n.kind != kAttempt {
		byModel := map[string]float64{}
		var walk func(*node)
		walk = func(x *node) {
			if x.kind == kAttempt && x.state != "queued" && inWindow(x.ago, a.window) {
				byModel[x.harness+" · "+x.model] += x.cost
			}
			for _, c := range x.kids {
				walk(c)
			}
		}
		walk(n)
		keys := make([]string, 0, len(byModel))
		for k := range byModel {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return byModel[keys[i]] > byModel[keys[j]] })
		lines = append(lines, "", " "+sMuted.Render("by harness · model"))
		for _, k := range keys {
			lines = append(lines, "   "+padR(sGrey2.Render(k), 30)+padL(sText.Render(usd(byModel[k])), 9))
		}
	}
	out := box("Details", lines, width, false)
	if a.popup {
		out = append(out, a.openPopup(n, width)...)
	} else if tg := target(n); tg != nil {
		verb := "revive"
		if tg.state == "running" {
			verb = "focus"
			if strings.Contains(tg.where, "modal") {
				verb = "follow"
			}
		}
		out = append(out, " "+sKey.Render("O")+sMuted.Render(" "+verb+" ")+fg(roleColor(tg.agent)).Render(tg.agent)+sMuted.Render(" in Rex · "+tg.where))
	}
	return out
}

func (a *app) budgetPhone() string {
	kids := a.budgetKids()
	sel := a.budgetSel()
	hi := 0.0
	for _, k := range kids {
		hi = max(hi, a.val(k))
	}
	crumb := sMuted.Render(" ‹ ")
	if a.zoom == nil {
		crumb = sMuted.Render(" all projects")
	} else {
		crumb += sBright.Render(a.zoom.label())
	}
	body := []string{a.summary(), crumb + sMuted.Render("  by ") + sText.Render(metrics[a.metric]), a.rule()}
	barW := a.width - 2
	for _, k := range kids {
		v := a.val(k)
		t := k.sum(a.window)
		dot := stateDot(k.state)
		if t.running > 0 {
			dot = sAccent.Render("●")
		}
		if k.kind == kProject {
			dot = " "
		}
		label := nameStyle(k)
		if k.kind == kProject {
			label = sBright.Render(k.id)
		}
		head := dot + " " + padR(label, a.width-12) + padL(qmark(t.q)+sText.Render(a.fmtVal(v)), 9)
		if k == sel {
			head = selRow(head, a.width)
		}
		body = append(body, head, " "+a.segments(k, int(v/hi*float64(barW)), v))
		if k == sel {
			body = append(body, " "+sMuted.Render("in ")+sText.Render(tok(t.in))+sMuted.Render(" out ")+sText.Render(tok(t.out))+sMuted.Render(" cache ")+sText.Render(tok(t.cr))+sMuted.Render(" · ")+sText.Render(dur(t.dur)))
		}
		body = append(body, "")
	}
	return a.frame(body, a.footer("⏎", "zoom", "‹", "out", "m", "by", "O", "open"))
}
