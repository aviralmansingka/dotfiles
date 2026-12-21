package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	lg "charm.land/lipgloss/v2"
)

const nowMin = 10*60 + 6

type extra struct {
	start, ctx int
	phase      string
}

func enrich(roots []*node) {
	set := map[string]extra{
		"M-112/S01/captain/0":   {8*60 + 20, 0, ""},
		"M-112/S02/trooper-1/0": {9*60 + 14, 61, "tool"},
		"M-112/S02/trooper-2/0": {9*60 + 49, 34, "tool"},
		"—//captain/0":          {7*60 + 50, 0, ""},
		"—//commander/1":        {21*60 + 40, 0, ""},
		"M-109/S01/trooper-1/2": {10*60 + 2, 0, ""},
		"M-109/S02/trooper-2/3": {14*60 + 10, 0, ""},
		"M-109/S03/judge/3":     {15*60 + 40, 0, ""},
		"M-31/S01/Cody/0":       {8*60 + 5, 0, ""},
		"M-31/S02/Cody/0":       {9*60 + 44, 48, "waiting"},
		"M-31/S03/trooper-1/1":  {11*60 + 5, 0, ""},
		"M-28/S01/Cody/5":       {9*60 + 30, 0, ""},
		"M-28/S02/judge/5":      {11*60 + 20, 0, ""},
	}
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt {
			k := fmt.Sprintf("%s/%s/%s/%d", n.parent.parent.id, n.parent.id, n.agent, n.ago)
			if e, ok := set[k]; ok {
				n.startMin, n.ctx, n.phase = e.start, e.ctx, e.phase
				if n.state == "done" && n.parent.id == "S01" && n.parent.parent.id == "M-109" && n.dur == m(44) {
					n.startMin = 11*60 + 30
				}
			}
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range roots {
		walk(r)
	}
}

func phaseTag(p string) string {
	c := gbGreen
	switch p {
	case "waiting":
		c = gbOrng
	case "thinking":
		c = gbBlue
	}
	return fg(c).Render(p)
}

func short(n *node) string {
	if n.parent.parent.id == "—" {
		return "dispatch"
	}
	return n.parent.parent.id + " › " + n.parent.id
}

func hhmm(min int) string { return fmt.Sprintf("%02d:%02d", (min/60)%24, min%60) }

func pill(text, bg string) string {
	return fg(bg).Render("\ue0b6") + lg.NewStyle().Background(lg.Color(bg)).Foreground(lg.Color(gbBg0)).Bold(true).Render(text) + fg(bg).Render("\ue0b4")
}

func whereStyle(where string) string {
	if strings.Contains(where, "modal") {
		return sWarn.Render(where)
	}
	return sMuted.Render(where)
}

func meter(pct, width int) string {
	c := gbGreen
	if pct >= 80 {
		c = gbRed
	} else if pct >= 60 {
		c = gbYelw
	}
	n := pct * width / 100
	return fg(c).Render(strings.Repeat("▰", n)) + sLine.Render(strings.Repeat("▱", width-n))
}

func stretch(v []float64, width int) []float64 {
	if len(v) == 0 || width <= 0 {
		return nil
	}
	out := make([]float64, width)
	for i := range out {
		out[i] = v[i*len(v)/width]
	}
	return out
}

func (a *app) mission(n *node) *node { return n.parent.parent }

func (a *app) order() []*node {
	run, hist := a.rosterList()
	switch a.proto {
	case 3:
		var out []*node
		seen := map[*node]bool{}
		var ms []*node
		for _, n := range append(append([]*node{}, run...), hist...) {
			if !seen[a.mission(n)] {
				seen[a.mission(n)] = true
				ms = append(ms, a.mission(n))
			}
		}
		for _, m := range ms {
			for _, n := range run {
				if a.mission(n) == m {
					out = append(out, n)
				}
			}
		}
		for _, m := range ms {
			for _, n := range hist {
				if a.mission(n) == m {
					out = append(out, n)
				}
			}
		}
		return out
	case 4:
		all := append(append([]*node{}, run...), hist...)
		sort.SliceStable(all, func(i, j int) bool {
			if all[i].ago != all[j].ago {
				return all[i].ago > all[j].ago
			}
			return all[i].startMin < all[j].startMin
		})
		return all
	}
	burning, needs, done := a.boardSections()
	return append(append(burning, needs...), done...)
}

func (a *app) cardBox(n *node, width int, sel bool) []string {
	iw := width - 2
	border := lg.RoundedBorder()
	col := gbBg5
	if sel {
		border = lg.ThickBorder()
		col = gbAqua
	}
	c := fg(col)
	line := func(left, right string) string {
		return padR(left, iw-w(right)) + right
	}
	cost := qmark(n.q) + fg(gbFg).Bold(true).Render(usd(n.cost))
	lines := []string{
		line(" "+pill(n.agent, roleColor(n.agent))+" "+sGrey2.Render(n.harness+" · "+n.model), whereStyle(n.where)+" "),
		"",
		line(" "+cost+"  "+sAccent.Render("▲ "+usd(n.burn)+"/h"), sText.Render(dur(n.dur))+sMuted.Render(" since "+hhmm(n.startMin))+" "),
		" " + spark(stretch(n.spark, iw-2)),
		line(" "+sMuted.Render("ctx ")+meter(n.ctx, 16)+sText.Render(fmt.Sprintf(" %d%%", n.ctx)), sMuted.Render(fmt.Sprintf("cache hit %.0f%% ", float64(n.cr)/float64(n.in+n.cr)*100))),
		" " + sFaint.Render("› ") + sText.Render(n.activity),
		line(" "+sAccent.Render(n.parent.id)+" "+sText.Render(n.parent.title), sKey.Render("O")+sMuted.Render(" open ")),
	}
	out := []string{c.Render(border.TopLeft + strings.Repeat(border.Top, iw) + border.TopRight)}
	for _, l := range lines {
		out = append(out, c.Render(border.Left)+padR(l, iw)+c.Render(border.Right))
	}
	out = append(out, c.Render(border.BottomLeft+strings.Repeat(border.Bottom, iw)+border.BottomRight))
	return out
}

func (a *app) cards() string {
	if a.drill != nil {
		return a.rosterDrill()
	}
	if a.width < 80 {
		return a.cardsPhone()
	}
	order := a.order()
	sel := a.rosterSel()
	run, hist := a.rosterList()
	body := []string{a.summary(), ""}
	cw := (a.width - 4) / 3
	var lastM *node
	var row [][]string
	flush := func() {
		if len(row) == 0 {
			return
		}
		for i := 0; i < len(row[0]); i++ {
			l := " "
			for _, c := range row {
				l += c[i] + " "
			}
			body = append(body, l)
		}
		row = nil
	}
	for _, n := range order {
		if n.state != "running" {
			continue
		}
		if m := a.mission(n); m != lastM {
			flush()
			lastM = m
			t := m.sum(a.window)
			left := " " + sBright.Render(m.id+"  "+m.title) + sMuted.Render("  "+m.parent.id+" › "+m.parent.title+"  ")
			right := sMuted.Render(" so far ") + fg(gbFg).Bold(true).Render(usd(t.cost)) + sMuted.Render(" · ") + sAccent.Render(usd(t.burn)+"/h") + " "
			body = append(body, left+sLine.Render(strings.Repeat("─", max(1, a.width-w(left)-w(right))))+right)
		}
		row = append(row, a.cardBox(n, cw, n == sel))
		if len(row) == 3 {
			flush()
		}
	}
	flush()
	body = append(body, "")
	head := " " + sBright.Render("FINISHED") + sMuted.Render(fmt.Sprintf(" · %s · %d sessions", windows[a.window], len(hist)))
	body = append(body, head+" "+sLine.Render(strings.Repeat("─", a.width-w(head)-2)))
	lastM = nil
	for _, n := range order {
		if n.state == "running" {
			continue
		}
		if m := a.mission(n); m != lastM {
			lastM = m
			sub := 0.0
			for _, h := range hist {
				if a.mission(h) == m {
					sub += h.cost
				}
			}
			label := " " + sText.Render(m.id+"  "+m.title) + sFaint.Render("  "+m.parent.id) + " "
			amt := " " + sText.Render(usd(sub)) + " "
			body = append(body, label+sFaint.Render(strings.Repeat("·", max(1, 96-w(label)-w(amt))))+amt)
		}
		l := "   " + stateDot(n.state) + " " + fg(roleColor(n.agent)).Render(padR(n.agent, 11)) + padR(sAccent.Render(n.parent.id)+" "+sText.Render(n.parent.title), 24) +
			padR(sGrey2.Render(n.harness+" · "+n.model), 22) + padR(whereStyle(n.where), 16) + padL(sMuted.Render(when(n.ago)), 10) + padL(sText.Render(dur(n.dur)), 7) + padL(sText.Render(usd(n.cost)), 10)
		if n == sel {
			l = selRow(l, 100)
		}
		body = append(body, l)
	}
	_ = run
	if a.popup && sel != nil {
		p := a.openPopup(sel, 76)
		body = overlay(body, p, a.width-76, a.height-len(p)-4)
	}
	return a.frame(body, a.footer("j/k", "move", "⏎", "details", "O", "open in Rex", "s", "sort", "w", "window", "4·5·6", "roster styles"))
}

func (a *app) cardsPhone() string {
	sel := a.rosterSel()
	body := []string{a.summary(), ""}
	var lastM *node
	for _, n := range a.order() {
		if n.state != "running" {
			continue
		}
		if m := a.mission(n); m != lastM {
			lastM = m
			t := m.sum(a.window)
			h := " " + sBright.Render(m.id) + sMuted.Render(" "+m.title)
			body = append(body, padR(h, a.width-9)+padL(sText.Render(usd(t.cost)), 8))
		}
		body = append(body, a.cardBox(n, a.width, n == sel)...)
	}
	_, hist := a.rosterList()
	body = append(body, " "+sBright.Render("FINISHED")+sMuted.Render(fmt.Sprintf(" · %d · ", len(hist)))+sText.Render(usd(sumCost(hist))))
	return a.frame(body, a.footer("⏎", "details", "O", "open", "w", "when"))
}

func sumCost(ns []*node) float64 {
	t := 0.0
	for _, n := range ns {
		t += n.cost
	}
	return t
}

func (a *app) lanes() string {
	if a.drill != nil {
		return a.rosterDrill()
	}
	if a.window != 0 {
		return a.heat()
	}
	phone := a.width < 80
	sel := a.rosterSel()
	nameW, rightW := 34, 18
	if phone {
		nameW, rightW = 13, 8
	}
	axisW := a.width - nameW - rightW - 2
	t0, t1 := 7*60+30, 10*60+30
	x := func(min int) int { return (min - t0) * axisW / (t1 - t0) }
	nowX := x(nowMin)
	body := []string{a.summary(), ""}
	ticks := []rune(strings.Repeat(" ", axisW))
	for h := 8; h <= 10; h++ {
		p := x(h * 60)
		for i, r := range []rune(hhmm(h * 60)) {
			if p+i < axisW {
				ticks[p+i] = r
			}
		}
	}
	tickLine := strings.Repeat(" ", nameW+1) + sMuted.Render(string(ticks))
	nowLbl := "now " + hhmm(nowMin)
	body = append(body, overlay([]string{tickLine}, []string{sKey.Render(nowLbl)}, nameW+1+nowX-w(nowLbl)/2, 0)[0])
	order := a.order()
	buckets := make([]float64, axisW)
	for _, n := range order {
		if n.ago != 0 || n.dur == 0 {
			continue
		}
		s, e := x(n.startMin), x(n.startMin+int(n.dur.Minutes()))
		for c := max(0, s); c <= min(axisW-1, e); c++ {
			buckets[c] += n.cost / float64(e-s+1)
		}
	}
	hi := 0.0
	for _, b := range buckets {
		hi = max(hi, b)
	}
	var area strings.Builder
	for c, b := range buckets {
		if c > nowX {
			area.WriteString(" ")
			continue
		}
		area.WriteRune(sparkRunes[int(b/hi*float64(len(sparkRunes)-1))])
	}
	lbl := "spend rate"
	if !phone {
		lbl = "spend rate, all clones"
	}
	body = append(body, " "+padR(sMuted.Render(lbl), nameW)+fg(gbYelw).Render(area.String()))
	body = append(body, sLine.Render(strings.Repeat("─", a.width)))
	for _, n := range order {
		if n.ago != 0 {
			continue
		}
		name := pill(n.agent, roleColor(n.agent))
		if !phone {
			name += " " + sMuted.Render(short(n))
		}
		s := x(n.startMin)
		e := x(n.startMin + int(n.dur.Minutes()))
		if n.state == "running" {
			e = nowX
		}
		bw := max(1, e-s)
		col := roleColor(n.agent)
		st := lg.NewStyle().Background(lg.Color(col)).Foreground(lg.Color(gbBg0))
		if n.state == "failed" {
			st = st.Background(lg.Color(gbRed))
		}
		label := usd(n.cost)
		if n.state == "running" {
			st = st.Bold(true)
			label = qmarkPlain(n.q) + usd(n.cost) + " ▲" + usd(n.burn) + "/h"
		}
		if phone {
			label = usd(n.cost)
		}
		if bw < w(label)+2 {
			label = ""
		}
		bar := st.Render(padR(" "+label, bw))
		tail := ""
		if n.state == "running" {
			tail = sAccent.Render("▶")
		}
		pre := strings.Repeat(" ", max(0, s))
		used := s + bw + w(tail)
		post := ""
		if used <= nowX {
			post = strings.Repeat(" ", nowX-used) + sKey.Render("┆")
			used = nowX + 1
		}
		post += strings.Repeat(" ", max(0, axisW-used))
		right := padL(sText.Render(dur(n.dur)), 7) + padL(qmark(n.q)+sText.Render(usd(n.cost)), 10)
		if phone {
			right = padL(sText.Render(dur(n.dur)), 7)
		}
		l := " " + padR(name, nameW) + pre + bar + tail + post + right
		if n == sel {
			l = sAccent.Render("›") + l[1:]
		}
		body = append(body, l)
		if n.state == "running" && !phone {
			body = append(body, " "+padR("", nameW)+strings.Repeat(" ", max(0, s))+sFaint.Render("└ ")+phaseTag(n.phase)+sFaint.Render(" · "+n.activity))
		}
	}
	body = append(body, " "+padR(pill("judge", gbPurp)+" "+sMuted.Render("M-112 › S03"), nameW)+strings.Repeat(" ", nowX)+sFaint.Render("○ queued: starts after S02"))
	body = append(body, sLine.Render(strings.Repeat("─", a.width)))
	if sel != nil {
		body = append(body, a.laneDetail(sel, phone)...)
	}
	if a.popup && sel != nil {
		p := a.openPopup(sel, min(76, a.width))
		body = overlay(body, p, a.width-min(76, a.width), 4)
	}
	if phone {
		return a.frame(body, a.footer("j/k", "move", "O", "open", "w", "when"))
	}
	return a.frame(body, a.footer("j/k", "move", "⏎", "details", "O", "open in Rex", "w", "window", "4·5·6", "roster styles"))
}

func qmarkPlain(q quality) string {
	if q == qEstimated {
		return "~"
	}
	return ""
}

func (a *app) laneDetail(n *node, phone bool) []string {
	end := hhmm(n.startMin + int(n.dur.Minutes()))
	if n.state == "running" {
		end = "now"
	}
	l1 := " " + pill(n.agent, roleColor(n.agent)) + " " + sText.Render(n.path()) + sMuted.Render("  "+hhmm(n.startMin)+" → "+end)
	l2 := " " + sGrey2.Render(n.harness+" · "+n.model) + sMuted.Render(" · ") + whereStyle(n.where) + sMuted.Render(" · session ") + sLink.Render(n.session)
	l3 := " " + sMuted.Render("in ") + sText.Render(tok(n.in)) + sMuted.Render("  out ") + sText.Render(tok(n.out)) + sMuted.Render("  cache r ") + sText.Render(tok(n.cr)) + sMuted.Render("  cache w ") + sText.Render(tok(n.cw)) + "   " + tokenMix(n.in, n.out, n.cr, n.cw, 30)
	l4 := " " + sKey.Render("⏎") + sMuted.Render(" details   ") + sKey.Render("O") + sMuted.Render(" open in Rex")
	if phone {
		l1 = " " + pill(n.agent, roleColor(n.agent)) + " " + sText.Render(short(n)) + sMuted.Render(" "+hhmm(n.startMin)+"→"+end)
		l2 = " " + sGrey2.Render(n.harness+" · "+n.model) + sMuted.Render(" · ") + whereStyle(n.where)
		l3 = " " + sMuted.Render("in ") + sText.Render(tok(n.in)) + sMuted.Render(" out ") + sText.Render(tok(n.out)) + sMuted.Render(" cache ") + sText.Render(tok(n.cr))
		return []string{l1, l2, l3, " " + tokenMix(n.in, n.out, n.cr, n.cw, a.width-3)}
	}
	return []string{l1, l2, l3, "", l4}
}

func (a *app) heat() string {
	agents := []string{"captain", "commander", "trooper-1", "trooper-2", "judge", "Cody"}
	days := 7
	if a.window == 2 {
		days = 7
	}
	cell := map[string][]float64{}
	for _, ag := range agents {
		cell[ag] = make([]float64, days)
	}
	hi := 0.0
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt && n.ago < days {
			cell[n.agent][days-1-n.ago] += n.cost
			hi = max(hi, cell[n.agent][days-1-n.ago])
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range a.roots {
		walk(r)
	}
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	cw := 14
	nameW := 16
	body := []string{a.summary(), "", " " + sBright.Render("SPEND BY AGENT AND DAY") + sMuted.Render("  darker is more · placeholder rates"), ""}
	hdr := " " + padR("", nameW)
	for d := 0; d < days; d++ {
		day := today.AddDate(0, 0, d-(days-1))
		label := day.Format("Mon 02")
		if d == days-1 {
			label = "today"
		}
		hdr += padR(sMuted.Render(" "+label), cw)
	}
	hdr += padL(sMuted.Render("TOTAL"), 10)
	body = append(body, hdr)
	shades := []string{"#3c3836", "#4b4a2c", "#5e6230", "#7b8235", "#98a03d", gbGreen}
	colT := make([]float64, days)
	for _, ag := range agents {
		l := " " + padR(pill(ag, roleColor(ag)), nameW)
		tot := 0.0
		for d, v := range cell[ag] {
			tot += v
			colT[d] += v
			if v == 0 {
				l += padR(sFaint.Render(" ·"), cw)
				continue
			}
			i := 1 + int(v/hi*float64(len(shades)-2)+0.5)
			fgc := gbFg
			if i >= 4 {
				fgc = gbBg0
			}
			l += lg.NewStyle().Background(lg.Color(shades[i])).Foreground(lg.Color(fgc)).Render(padR(" "+usd(v), cw-1)) + " "
		}
		l += padL(fg(gbFg).Bold(true).Render(usd(tot)), 10)
		body = append(body, l, "")
	}
	ft := " " + padR(sMuted.Render("all agents"), nameW)
	for _, v := range colT {
		ft += padR(sText.Render(" "+usd(v)), cw)
	}
	body = append(body, sLine.Render(strings.Repeat("─", a.width)), ft)
	body = append(body, "", " "+sMuted.Render("Today shows the timeline. 7 days and All roll up into this grid. ⏎ on a cell lists its sessions."))
	return a.frame(body, a.footer("w", "window", "⏎", "sessions in cell", "4·5·6", "roster styles"))
}

func (a *app) boardSections() (burning, needs, done []*node) {
	run, hist := a.rosterList()
	burning = append(burning, run...)
	sort.SliceStable(burning, func(i, j int) bool { return burning[i].burn > burning[j].burn })
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt && n.state == "queued" {
			needs = append(needs, n)
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range a.roots {
		walk(r)
	}
	for _, h := range hist {
		if h.state == "failed" {
			needs = append(needs, h)
		} else {
			done = append(done, h)
		}
	}
	sort.SliceStable(done, func(i, j int) bool { return done[i].cost > done[j].cost })
	return
}

func stat(label, value, sub string, width int, accent string) []string {
	return box(label, []string{
		" " + fg(accent).Bold(true).Render(value),
		" " + sMuted.Render(sub),
	}, width, false)
}

func (a *app) board() string {
	if a.drill != nil {
		return a.receipt()
	}
	phone := a.width < 80
	burning, needs, done := a.boardSections()
	sel := a.rosterSel()
	spent, burn := 0.0, 0.0
	var crTok int64
	for _, r := range a.roots {
		t := r.sum(a.window)
		spent += t.cost
		burn += t.burn
		crTok += t.cr
	}
	saved := 0.0
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt && inWindow(n.ago, a.window) {
			r := placeholderRates[n.model]
			saved += float64(n.cr) / 1e6 * (r.in - r.cr)
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range a.roots {
		walk(r)
	}
	proj := spent + burn*float64(18*60-nowMin)/60
	var body []string
	if phone {
		body = append(body,
			" "+sMuted.Render("spent ")+fg(gbFg).Bold(true).Render(usd(spent))+sMuted.Render("  burning ")+sAccent.Render(usd(burn)+"/h"),
			" "+sMuted.Render("by 18:00 ")+sWarn.Render("~"+usd(proj))+sMuted.Render("  cache saved ")+sLink.Render(usd(saved)), "")
	} else {
		sw := (a.width - 6) / 4
		cols := [][]string{
			stat("Spent · "+windows[a.window], usd(spent), "placeholder rates", sw, gbFg),
			stat("Burning now", usd(burn)+"/h", fmt.Sprintf("%d clones running", len(burning)), sw, gbGreen),
			stat("If they keep going", "~"+usd(proj), "by 18:00 at today's burn", sw, gbOrng),
			stat("Cache saved", usd(saved), tok(crTok)+" read from cache, not input", sw, gbBlue),
		}
		for i := range cols[0] {
			l := " "
			for _, c := range cols {
				l += c[i] + " "
			}
			body = append(body, l)
		}
		body = append(body, "")
	}
	maxBurn, maxCost := 0.0, 0.0
	for _, n := range burning {
		maxBurn = max(maxBurn, n.burn)
	}
	for _, n := range done {
		maxCost = max(maxCost, n.cost)
	}
	barW := 28
	if phone {
		barW = a.width - 4
	}
	section := func(title, color string, ns []*node, sub string) {
		h := " " + fg(color).Bold(true).Render(title) + sMuted.Render(fmt.Sprintf("  %d", len(ns)))
		body = append(body, h+" "+sLine.Render(strings.Repeat("─", max(1, a.width-w(h)-w(sub)-3)))+" "+sub+" ")
	}
	row := func(n *node, tag, tagColor, bar, right, note string) {
		var l string
		if phone {
			l = " " + pill(padR(tag, 7), tagColor) + " " + fg(roleColor(n.agent)).Render(padR(n.agent, 10)) + padR(sText.Render(short(n)), 11) + padL(right, a.width-35)
			if n == sel {
				l = fg(gbAqua).Render("▌") + l[1:]
			}
			body = append(body, l)
			if bar != "" {
				body = append(body, "   "+bar)
			}
			return
		}
		l = " " + pill(padR(tag, 8), tagColor) + "  " + fg(roleColor(n.agent)).Bold(true).Render(padR(n.agent, 11)) + padR(sText.Render(n.path()), 36) +
			padR(sGrey2.Render(n.harness+" · "+n.model), 21) + padR(whereStyle(n.where), 16) + padR(bar, barW+2) + padL(right, 24)
		if n == sel {
			l = fg(gbAqua).Render("▌") + l[1:]
		}
		body = append(body, l)
		if note != "" {
			body = append(body, "              "+sFaint.Render("└ ")+note)
		}
	}
	section("BURNING", gbGreen, burning, sAccent.Render(usd(burn)+"/h"))
	for _, n := range burning {
		bw := int(n.burn / maxBurn * float64(barW))
		bar := sAccent.Render(strings.Repeat("━", bw)) + sLine.Render(strings.Repeat("─", barW-bw))
		right := sAccent.Render(usd(n.burn)+"/h") + "  " + qmark(n.q) + sText.Render(usd(n.cost)) + "  " + sMuted.Render(dur(n.dur))
		if phone {
			right = sAccent.Render(usd(n.burn) + "/h")
		}
		row(n, "BURNING", gbGreen, bar, right, phaseTag(n.phase)+sFaint.Render(" · "+n.activity))
	}
	body = append(body, "")
	section("NEEDS YOU", gbRed, needs, sMuted.Render("failed and queued"))
	for _, n := range needs {
		if n.state == "queued" {
			row(n, "QUEUED", gbGrey1, sFaint.Render("waits on S02 · no spend yet"), sMuted.Render("·"), "")
			continue
		}
		right := sAlert.Render(usd(n.cost)) + sMuted.Render(" spent  ") + sMuted.Render(dur(n.dur))
		if phone {
			right = sAlert.Render(usd(n.cost))
		}
		row(n, "FAILED", gbRed, sAlert.Render("exited 1")+sMuted.Render(" · "+when(n.ago)), right, "")
	}
	body = append(body, "")
	section("DONE", gbGrey2, done, sText.Render(usd(sumCost(done))))
	for _, n := range done {
		bw := int(n.cost / maxCost * float64(barW))
		bar := sLink.Render(strings.Repeat("━", bw)) + sLine.Render(strings.Repeat("─", barW-bw))
		right := sText.Render(usd(n.cost)) + "  " + sMuted.Render(padL(dur(n.dur), 6)) + "  " + sMuted.Render(padL(when(n.ago), 9))
		if phone {
			right = sText.Render(usd(n.cost))
			bar = ""
		}
		row(n, "DONE", gbBg5, bar, right, "")
	}
	if a.popup && sel != nil {
		p := a.openPopup(sel, min(76, a.width))
		body = overlay(body, p, a.width-min(76, a.width), a.height-len(p)-4)
	}
	if phone {
		return a.frame(body, a.footer("⏎", "receipt", "O", "open", "w", "when"))
	}
	return a.frame(body, a.footer("j/k", "move", "⏎", "receipt", "O", "open in Rex", "w", "window", "4·5·6", "roster styles"))
}

func (a *app) receipt() string {
	n := a.drill
	phone := a.width < 80
	rw := 66
	if phone {
		rw = a.width
	}
	iw := rw - 4
	r := placeholderRates[n.model]
	lead := func(left, right string) string {
		gap := iw - w(left) - w(right) - 2
		return " " + left + " " + sFaint.Render(strings.Repeat("·", max(1, gap))) + " " + right
	}
	end := hhmm(n.startMin + int(n.dur.Minutes()))
	if n.state == "running" {
		end = "still running"
	}
	lines := []string{
		" " + pill(n.agent, roleColor(n.agent)) + "  " + sText.Render(n.path()),
		" " + sGrey2.Render(n.harness+" · "+n.model) + sMuted.Render(" · ") + whereStyle(n.where),
		" " + sMuted.Render("session ") + sLink.Render(n.session),
		" " + sMuted.Render(hhmm(n.startMin)+" → "+end+" · "+dur(n.dur)),
		" " + sLine.Render(strings.Repeat("┄", iw-2)),
	}
	if len(n.turns) > 0 {
		for _, t := range n.turns {
			lines = append(lines, lead(sMuted.Render(t.at)+" "+sText.Render(t.note), sText.Render(usd(t.cost))))
		}
	} else {
		lines = append(lines, lead(sText.Render("1 session"), sText.Render(usd(n.cost))))
	}
	lines = append(lines, " "+sLine.Render(strings.Repeat("┄", iw-2)))
	price := func(label string, v int64, rate float64) string {
		return lead(sMuted.Render(padR(label, 12))+sText.Render(padL(tok(v), 6))+sFaint.Render(fmt.Sprintf(" × $%.2f/M", rate)), sText.Render(usd(float64(v)/1e6*rate)))
	}
	lines = append(lines,
		price("input", n.in, r.in),
		price("output", n.out, r.out),
		price("cache read", n.cr, r.cr))
	if n.cwMissing {
		lines = append(lines, lead(sMuted.Render(padR("cache write", 12))+sFaint.Render("  not recorded by "+n.harness), sFaint.Render("—")))
	} else {
		lines = append(lines, price("cache write", n.cw, r.cw))
	}
	lines = append(lines, " "+sLine.Render(strings.Repeat("═", iw-2)),
		lead(sBright.Render("TOTAL"), qmark(n.q)+fg(gbFg).Bold(true).Render(usd(n.cost))),
		lead(sMuted.Render("step "+n.parent.id+" so far"), sText.Render(usd(n.parent.sum(2).cost))),
		lead(sMuted.Render("mission "+n.parent.parent.id+" so far"), sText.Render(usd(n.parent.parent.sum(2).cost))),
		"",
		" "+sWarn.Render("placeholder rates")+sFaint.Render(" · ~/.config/mission/rates.yaml"))
	rec := box("Receipt", lines, rw, true)
	var body []string
	body = append(body, " "+sMuted.Render("Clones › ")+sText.Render(n.path())+sMuted.Render(" › ")+fg(roleColor(n.agent)).Bold(true).Render(n.agent), "")
	if phone {
		body = append(body, rec...)
		body = append(body, a.openPopupPhone(n)...)
		return a.frame(body, a.footer("esc", "back", "O", "open"))
	}
	open := a.openPopup(n, 70)
	gap := 4
	left := (a.width - rw - 70 - gap) / 2
	for i := 0; i < max(len(rec), len(open)); i++ {
		l, rr := "", ""
		if i < len(rec) {
			l = rec[i]
		}
		if i < len(open) {
			rr = open[i]
		}
		body = append(body, strings.Repeat(" ", left)+padR(l, rw+gap)+rr)
	}
	return a.frame(body, a.footer("esc", "back", "⏎", "focus / revive", "t", "transcript", "y", "copy session", "4·5·6", "roster styles"))
}
