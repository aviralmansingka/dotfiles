package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	lg "charm.land/lipgloss/v2"
)

type lanesState struct {
	zoomSet  bool
	zoomIdx  int
	center   int
	expanded map[*node]bool
	turnSel  int
	gx, gy   int
	dayOn    bool
	dayAgo   int
	busy     bool
}

var spans = []int{60, 90, 120, 180, 240, 360, 480, 720, 1440}

type lrow struct {
	kind int
	m, n *node
	done []*node
}

func (a *app) busyDay() {
	if a.lz.busy {
		return
	}
	a.lz.busy = true
	a.lz.turnSel = -1
	a.lz.gx, a.lz.gy = 6, 2
	unf := a.roots[0].kids[2].kids[0]
	add := func(agent, model string, start, mins int, cost float64) {
		n := att(agent, "claude", model, "lab · dispatch", "done", int64(cost*40_000), int64(cost*3_000), int64(cost*300_000), 0, m(mins), 0, qComputed)
		if agent == "commander" {
			n.harness, n.q = "pi", qExact
		}
		n.startMin, n.session, n.title = start, fmt.Sprintf("d%04x", start*7), "dispatch"
		n.parent = unf
		r := placeholderRates[n.model]
		n.cost = float64(n.in)/1e6*r.in + float64(n.out)/1e6*r.out + float64(n.cr)/1e6*r.cr
		unf.kids = append(unf.kids, n)
	}
	add("commander", "kimi-fast", 8*60+15, 6, 0.6)
	add("captain", "sonnet", 8*60+40, 2, 0.3)
	add("captain", "sonnet", 9*60+5, 4, 0.5)
	add("captain", "sonnet", 9*60+30, 3, 0.4)
	add("captain", "sonnet", 9*60+58, 2, 0.3)
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt {
			synthTurns(n)
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range a.roots {
		walk(r)
	}
}

func synthTurns(n *node) {
	if len(n.turns) > 0 || n.dur == 0 {
		return
	}
	d := int(n.dur.Minutes())
	k := min(6, max(1, d/9))
	sw := float64(k * (k + 1) / 2)
	for i := 0; i < k; i++ {
		f := float64(i+1) / sw
		note := fmt.Sprintf("turn %d", i+1)
		if n.state == "running" && i == k-1 {
			note = "running"
		}
		if n.state == "failed" && i == k-1 {
			note = "exited 1"
		}
		n.turns = append(n.turns, turn{
			at: hhmm(n.startMin + i*d/k), in: int64(float64(n.in) * f), out: int64(float64(n.out) * f), cr: int64(float64(n.cr) * f),
			cost: n.cost * f, dur: time.Duration(d/k) * time.Minute, note: note, q: n.q,
		})
	}
}

func turnStart(t turn) int {
	var h, mm int
	fmt.Sscanf(t.at, "%d:%d", &h, &mm)
	return h*60 + mm
}

func (a *app) lanesDay() (int, bool) {
	if a.window == 0 {
		return 0, true
	}
	return a.lz.dayAgo, a.lz.dayOn
}

func (a *app) laneRows(day int) []lrow {
	var att []*node
	var queued []*node
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt {
			if n.state == "queued" && day == 0 {
				queued = append(queued, n)
			} else if n.ago == day && n.state != "queued" {
				att = append(att, n)
			}
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range a.roots {
		walk(r)
	}
	sort.SliceStable(att, func(i, j int) bool { return att[i].startMin < att[j].startMin })
	var ms []*node
	seen := map[*node]bool{}
	for _, n := range att {
		if mm := n.parent.parent; !seen[mm] {
			seen[mm] = true
			ms = append(ms, mm)
		}
	}
	var rows []lrow
	for _, mm := range ms {
		rows = append(rows, lrow{kind: 0, m: mm})
		var done, live []*node
		for _, n := range att {
			if n.parent.parent != mm {
				continue
			}
			if n.state == "running" {
				live = append(live, n)
			} else {
				done = append(done, n)
			}
		}
		if len(done) > 2 && !a.lz.expanded[mm] {
			rows = append(rows, lrow{kind: 2, m: mm, done: done})
		} else {
			for _, n := range done {
				rows = append(rows, lrow{kind: 1, m: mm, n: n})
			}
		}
		for _, n := range live {
			rows = append(rows, lrow{kind: 1, m: mm, n: n})
		}
		for _, q := range queued {
			if q.parent.parent == mm {
				rows = append(rows, lrow{kind: 3, m: mm, n: q})
			}
		}
	}
	return rows
}

func selectable(rows []lrow) []int {
	var out []int
	for i, r := range rows {
		if r.kind == 1 || r.kind == 2 {
			out = append(out, i)
		}
	}
	return out
}

func (a *app) laneSel(rows []lrow) (lrow, bool) {
	sel := selectable(rows)
	if len(sel) == 0 {
		return lrow{}, false
	}
	a.cursor = max(0, min(a.cursor, len(sel)-1))
	return rows[sel[a.cursor]], true
}

func (a *app) fit(day int, rows []lrow) (int, int) {
	lo, hi := 24*60, 0
	for _, r := range rows {
		ns := []*node{r.n}
		if r.kind == 2 {
			ns = r.done
		}
		for _, n := range ns {
			if n == nil || r.kind == 3 {
				continue
			}
			lo = min(lo, n.startMin)
			e := n.startMin + int(n.dur.Minutes())
			if n.state == "running" {
				e = nowMin
			}
			hi = max(hi, e)
		}
	}
	if day == 0 {
		hi = max(hi, nowMin+15)
	}
	lo -= 10
	hi += 10
	idx := len(spans) - 1
	for i, s := range spans {
		if s >= hi-lo {
			idx = i
			break
		}
	}
	return idx, (lo + hi) / 2
}

func (a *app) axis(day int, rows []lrow) (int, int) {
	if !a.lz.zoomSet {
		idx, c := a.fit(day, rows)
		return c - spans[idx]/2, spans[idx]
	}
	return a.lz.center - spans[a.lz.zoomIdx]/2, spans[a.lz.zoomIdx]
}

func (a *app) lanes2Key(k string) bool {
	if a.drill != nil || a.popup {
		return false
	}
	day, on := a.lanesDay()
	if !on {
		agents := heatAgents
		switch k {
		case "h", "left":
			a.lz.gx = max(0, a.lz.gx-1)
		case "l", "right":
			a.lz.gx = min(6, a.lz.gx+1)
		case "k", "up":
			a.lz.gy = max(0, a.lz.gy-1)
		case "j", "down":
			a.lz.gy = min(len(agents)-1, a.lz.gy+1)
		case "enter":
			a.lz.dayOn, a.lz.dayAgo, a.lz.zoomSet, a.cursor = true, 6-a.lz.gx, false, 0
		default:
			return false
		}
		return true
	}
	rows := a.laneRows(day)
	initZoom := func() {
		if !a.lz.zoomSet {
			a.lz.zoomIdx, a.lz.center = a.fit(day, rows)
			a.lz.zoomSet = true
		}
	}
	switch k {
	case "j", "down":
		a.cursor = min(a.cursor+1, len(selectable(rows))-1)
		a.lz.turnSel = -1
	case "k", "up":
		a.cursor = max(0, a.cursor-1)
		a.lz.turnSel = -1
	case "h", "left":
		initZoom()
		a.lz.center -= spans[a.lz.zoomIdx] / 4
	case "l", "right":
		initZoom()
		a.lz.center += spans[a.lz.zoomIdx] / 4
	case "+", "=":
		initZoom()
		a.lz.zoomIdx = max(0, a.lz.zoomIdx-1)
	case "-":
		initZoom()
		a.lz.zoomIdx = min(len(spans)-1, a.lz.zoomIdx+1)
	case "0":
		a.lz.zoomSet = false
	case "]", "[":
		r, ok := a.laneSel(rows)
		if !ok || r.kind != 1 || len(r.n.turns) == 0 {
			return true
		}
		if a.lz.turnSel < 0 {
			a.lz.turnSel = len(r.n.turns)
		}
		if k == "]" {
			a.lz.turnSel = min(len(r.n.turns)-1, a.lz.turnSel+1)
		} else {
			a.lz.turnSel = max(0, a.lz.turnSel-1)
		}
	case "enter":
		r, ok := a.laneSel(rows)
		if !ok {
			return true
		}
		if r.kind == 2 {
			if a.lz.expanded == nil {
				a.lz.expanded = map[*node]bool{}
			}
			a.lz.expanded[r.m] = true
			return true
		}
		a.drill = r.n
	case "c":
		if r, ok := a.laneSel(rows); ok && r.kind == 1 {
			delete(a.lz.expanded, r.m)
		}
	case "esc":
		if a.window != 0 && a.lz.dayOn {
			a.lz.dayOn = false
			a.lz.zoomSet = false
			return true
		}
		return false
	default:
		return false
	}
	return true
}

var heatAgents = []string{"captain", "commander", "trooper-1", "trooper-2", "judge", "Cody"}

func (a *app) lanes2() string {
	a.busyDay()
	if a.drill != nil {
		return a.rosterDrill()
	}
	day, on := a.lanesDay()
	if !on {
		return a.grid()
	}
	phone := a.width < 80
	rows := a.laneRows(day)
	sel, hasSel := a.laneSel(rows)
	nameW, rightW := 30, 18
	if phone {
		nameW, rightW = 12, 7
	}
	axisW := a.width - nameW - rightW - 2
	t0, span := a.axis(day, rows)
	t1 := t0 + span
	x := func(min int) int { return (min - t0) * axisW / span }
	nowX := -1
	if day == 0 && nowMin >= t0 && nowMin <= t1 {
		nowX = x(nowMin)
	}
	body := []string{a.summary()}
	dayLabel := "Today"
	if day > 0 {
		dayLabel = time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -day).Format("Mon 02 Jan") + sMuted.Render(" · from the grid, esc back")
	}
	view := sMuted.Render(fmt.Sprintf("  %s–%s · %s view", hhmm(t0), hhmm(t1), dur(time.Duration(span)*time.Minute)))
	keys := sKey.Render("h l") + sMuted.Render(" pan  ") + sKey.Render("- +") + sMuted.Render(" zoom  ") + sKey.Render("0") + sMuted.Render(" fit ")
	if phone {
		view, keys = sMuted.Render(" "+hhmm(t0)+"–"+hhmm(t1)), ""
	}
	head := " " + sBright.Render(dayLabel) + view
	body = append(body, "", head+strings.Repeat(" ", max(1, a.width-w(head)-w(keys)))+keys)
	step := 60
	switch {
	case span <= 60:
		step = 15
	case span <= 180:
		step = 30
	case span > 480:
		step = 120
	}
	ticks := []rune(strings.Repeat(" ", axisW))
	if axisW < 60 {
		step = max(step, 60)
	}
	lastEnd := -2
	nowLo, nowHi := -10, -10
	if nowX >= 0 {
		nowLo, nowHi = nowX-2, nowX+4
	}
	for t := (t0/step + 1) * step; t < t1; t += step {
		p := x(t)
		lbl := hhmm(t)
		if t%60 != 0 {
			lbl = fmt.Sprintf(":%02d", t%60)
		}
		if p <= lastEnd+1 || p+len(lbl) > axisW || p+len(lbl) > nowLo && p < nowHi {
			continue
		}
		lastEnd = p + len(lbl)
		for i, r := range []rune(lbl) {
			if p+i >= 0 && p+i < axisW {
				ticks[p+i] = r
			}
		}
	}
	tickLine := strings.Repeat(" ", nameW+1) + sMuted.Render(string(ticks))
	if nowX >= 0 {
		lbl := "now"
		if phone {
			lbl = "▾"
		}
		tickLine = overlay([]string{tickLine}, []string{sKey.Render(lbl)}, nameW+1+nowX-1, 0)[0]
	}
	body = append(body, tickLine)
	buckets := make([]float64, axisW)
	for _, r := range rows {
		ns := []*node{r.n}
		if r.kind == 2 {
			ns = r.done
		}
		for _, n := range ns {
			if n == nil || r.kind == 3 {
				continue
			}
			for _, sp := range spansOf(n) {
				s, e := x(sp.s), x(sp.e)
				for c := max(0, s); c <= min(axisW-1, e); c++ {
					buckets[c] += sp.cost / float64(e-s+1)
				}
			}
		}
	}
	hi := 0.0
	for _, b := range buckets {
		hi = max(hi, b)
	}
	var area strings.Builder
	for c, b := range buckets {
		if hi == 0 || nowX >= 0 && c > nowX {
			area.WriteString(" ")
			continue
		}
		area.WriteRune(sparkRunes[int(b/hi*float64(len(sparkRunes)-1))])
	}
	lbl := "spend rate"
	body = append(body, " "+padR(sMuted.Render(lbl), nameW)+fg(gbYelw).Render(area.String()))
	body = append(body, sLine.Render(strings.Repeat("─", a.width)))
	clipL, clipR := sFaint.Render("◂"), sFaint.Render("▸")
	nowCol := func(line []string) {}
	_ = nowCol
	axisRow := func(cells string, used int) string {
		post := ""
		if nowX >= 0 && used <= nowX {
			post = strings.Repeat(" ", nowX-used) + sKey.Render("┆")
			used = nowX + 1
		}
		return cells + post + strings.Repeat(" ", max(0, axisW-used))
	}
	for _, r := range rows {
		switch r.kind {
		case 0:
			t := r.m.sum(a.window)
			if a.window == 0 {
				t = r.m.sum(0)
			}
			title := sBright.Render(r.m.id + " " + r.m.title)
			if r.m.id == "—" {
				title = sBright.Render("dispatch") + sMuted.Render(" outside a mission")
			}
			lo, hi2 := 24*60, 0
			for _, rr := range rows {
				if rr.m != r.m || rr.kind == 0 || rr.kind == 3 {
					continue
				}
				ns := []*node{rr.n}
				if rr.kind == 2 {
					ns = rr.done
				}
				for _, n := range ns {
					lo = min(lo, n.startMin)
					e := n.startMin + int(n.dur.Minutes())
					if n.state == "running" {
						e = nowMin
					}
					hi2 = max(hi2, e)
				}
			}
			s, e := max(0, x(lo)), min(axisW, x(hi2))
			span := ""
			if e > s {
				span = strings.Repeat(" ", s) + sFaint.Render("╶"+strings.Repeat("─", max(0, e-s-2))+"╴")
				if t.running > 0 && !phone && e+12 < axisW {
					span += " " + sAccent.Render("▲"+usd(t.burn)+"/h")
				}
			}
			right := padL(sText.Render(dur(t.dur)), 7) + padL(fg(gbFg).Bold(true).Render(usd(t.cost)), 10)
			if phone {
				right = padL(fg(gbFg).Bold(true).Render(usd(t.cost)), 7)
			}
			body = append(body, " "+padR(title, nameW+axisW)[:0]+padR(title, nameW)+padR(span, axisW)+right)
			if phone {
				body[len(body)-1] = " " + padR(title, nameW+axisW) + right
			}
		case 1:
			n := r.n
			isSel := hasSel && sel.kind == 1 && sel.n == n
			name := "  " + pill(n.agent, roleColor(n.agent))
			if !phone && n.parent.id != "" {
				name += " " + sMuted.Render(n.parent.id)
			}
			if phone {
				name = " " + pill(n.agent, roleColor(n.agent))
			}
			cells, used := a.laneBar(n, x, axisW, nowX, isSel, phone)
			_ = clipL
			_ = clipR
			right := padL(sText.Render(dur(n.dur)), 7) + padL(qmark(n.q)+sText.Render(usd(n.cost)), 10)
			if phone {
				right = padL(sText.Render(usd(n.cost)), 7)
			}
			mark := " "
			if isSel {
				mark = fg(gbAqua).Render("▌")
			}
			body = append(body, mark+padR(name, nameW)+axisRow(cells, used)+right)
			if n.state == "running" && !phone {
				s := max(0, x(n.startMin))
				body = append(body, " "+padR("", nameW)+strings.Repeat(" ", s)+sFaint.Render("└ ")+phaseTag(n.phase)+sFaint.Render(" · "+n.activity))
			}
		case 2:
			isSel := hasSel && sel.kind == 2 && sel.m == r.m
			cnt := fmt.Sprintf("  ✓ %d done", len(r.done))
			cells := []rune(strings.Repeat(" ", axisW))
			for _, n := range r.done {
				s, e := x(n.startMin), x(n.startMin+int(n.dur.Minutes()))
				for c := max(0, s); c <= min(axisW-1, max(s, e-1)); c++ {
					cells[c] = '▬'
				}
			}
			strip := sGrey2.Render(string(cells))
			if nowX >= 0 && nowX < axisW && cells[nowX] == ' ' {
				strip = sGrey2.Render(string(cells[:nowX])) + sKey.Render("┆") + sGrey2.Render(string(cells[nowX+1:]))
			}
			var dsum time.Duration
			for _, n := range r.done {
				dsum += n.dur
			}
			right := padL(sMuted.Render(dur(dsum)), 7) + padL(sText.Render(usd(sumCost(r.done))), 10)
			if phone {
				right = padL(sText.Render(usd(sumCost(r.done))), 7)
			}
			mark := " "
			if isSel {
				mark = fg(gbAqua).Render("▌")
			}
			body = append(body, mark+padR(sMuted.Render(cnt)+sFaint.Render(" ⏎"), nameW)+strip+right)
		case 3:
			name := "  " + pill(r.n.agent, roleColor(r.n.agent))
			if !phone {
				name += " " + sMuted.Render(r.n.parent.id)
			}
			pos := max(0, nowX)
			body = append(body, " "+padR(name, nameW)+strings.Repeat(" ", pos)+sFaint.Render("○ queued after S02"))
		}
	}
	body = append(body, sLine.Render(strings.Repeat("─", a.width)))
	if hasSel {
		body = append(body, a.lane2Detail(sel, phone)...)
	}
	if a.popup && hasSel && sel.kind == 1 {
		p := a.openPopup(sel.n, min(76, a.width))
		body = overlay(body, p, a.width-min(76, a.width), 5)
	}
	if phone {
		return a.frame(body, a.footer("[ ]", "turn", "⏎", "open", "O", "Rex", "w", "when"))
	}
	return a.frame(body, a.footer("j/k", "lane", "[ ]", "turn", "h l", "pan", "- +", "zoom", "⏎", "details / unfold", "O", "open in Rex", "w", "window", "7", "this view"))
}

type tspan struct {
	s, e int
	cost float64
}

func spansOf(n *node) []tspan {
	if len(n.turns) == 0 {
		e := n.startMin + int(n.dur.Minutes())
		if n.state == "running" {
			e = nowMin
		}
		return []tspan{{n.startMin, e, n.cost}}
	}
	var out []tspan
	for _, t := range n.turns {
		s := turnStart(t)
		out = append(out, tspan{s, s + int(t.dur.Minutes()), t.cost})
	}
	return out
}

func (a *app) laneBar(n *node, x func(int) int, axisW, nowX int, isSel, phone bool) (string, int) {
	s := x(n.startMin)
	e := x(n.startMin + int(n.dur.Minutes()))
	if n.state == "running" {
		e = nowX
		if nowX < 0 {
			e = x(nowMin)
		}
	}
	if e <= 0 || s >= axisW {
		edge := sFaint.Render("◂")
		if s >= axisW {
			return strings.Repeat(" ", axisW-1) + sFaint.Render("▸"), axisW
		}
		return edge, 1
	}
	cs, ce := max(0, s), min(axisW, max(e, s+1))
	bw := ce - cs
	col := roleColor(n.agent)
	if n.state == "failed" {
		col = gbRed
	}
	label := usd(n.cost)
	if n.state == "running" && !phone {
		label = qmarkPlain(n.q) + usd(n.cost) + " ▲" + usd(n.burn) + "/h"
	}
	lr := []rune(" " + label)
	if bw < len(lr)+1 {
		lr = nil
	}
	ticks := map[int]bool{}
	selS, selE := -1, -1
	for i, t := range n.turns {
		ts := x(turnStart(t)) - cs
		if i > 0 && ts > 0 && ts < bw {
			ticks[ts] = true
		}
		if isSel && i == a.lz.turnSel {
			selS = ts
			selE = bw
			if i+1 < len(n.turns) {
				selE = x(turnStart(n.turns[i+1])) - cs
			}
		}
	}
	var b strings.Builder
	for i := 0; i < bw; i++ {
		ch := ' '
		if i < len(lr) {
			ch = lr[i]
		}
		st := lg.NewStyle().Background(lg.Color(col)).Foreground(lg.Color(gbBg0))
		if n.state == "running" {
			st = st.Bold(true)
		}
		if i >= selS && i < selE {
			st = lg.NewStyle().Background(lg.Color(gbFg)).Foreground(lg.Color(gbBg0)).Bold(true)
		}
		if ticks[i] && ch == ' ' {
			ch = '▏'
			st = st.Foreground(lg.Color(gbBg0))
		}
		b.WriteString(st.Render(string(ch)))
	}
	pre := ""
	if s < 0 {
		pre = ""
	}
	out := strings.Repeat(" ", cs) + pre + b.String()
	used := ce
	if n.state == "running" && ce < axisW {
		out += sAccent.Render("▶")
		used++
	}
	if e > axisW {
		out = out[:len(out)] + ""
	}
	return out, used
}

func (a *app) lane2Detail(r lrow, phone bool) []string {
	if r.kind == 2 {
		var parts []string
		for _, n := range r.done {
			parts = append(parts, fg(roleColor(n.agent)).Render(n.agent)+sMuted.Render(" "+hhmm(n.startMin)+" ")+sText.Render(usd(n.cost)))
		}
		lines := []string{" " + sText.Render(fmt.Sprintf("%d finished sessions folded", len(r.done))) + sMuted.Render(" · ") + sText.Render(usd(sumCost(r.done)))}
		row := " "
		for _, p := range parts {
			if w(row)+w(p)+3 > a.width {
				lines = append(lines, row)
				row = " "
			}
			row += p + sFaint.Render("  ·  ")
		}
		lines = append(lines, row, "", " "+sKey.Render("⏎")+sMuted.Render(" unfold into lanes   ")+sKey.Render("c")+sMuted.Render(" fold again"))
		return lines
	}
	n := r.n
	out := a.laneDetail(n, phone)
	if len(n.turns) == 0 {
		return out
	}
	i := a.lz.turnSel
	if i < 0 || i >= len(n.turns) {
		i = len(n.turns) - 1
	}
	t := n.turns[i]
	end := hhmm(turnStart(t) + int(t.dur.Minutes()))
	if n.state == "running" && i == len(n.turns)-1 {
		end = "now"
	}
	tl := " " + sBright.Render(fmt.Sprintf("turn %d/%d", i+1, len(n.turns))) + sMuted.Render("  "+t.at+" → "+end+"  ") + sText.Render(padR(t.note, 26)) +
		sMuted.Render("in ") + sText.Render(tok(t.in)) + sMuted.Render("  out ") + sText.Render(tok(t.out)) + sMuted.Render("  cache ") + sText.Render(tok(t.cr)) + "   " + fg(gbFg).Bold(true).Render(usd(t.cost))
	if phone {
		tl = " " + sBright.Render(fmt.Sprintf("turn %d/%d", i+1, len(n.turns))) + sMuted.Render(" "+t.at+" ") + sText.Render(t.note) + "  " + fg(gbFg).Bold(true).Render(usd(t.cost))
	}
	if phone {
		return append(out[:3], tl)
	}
	keys := " " + sKey.Render("[ ]") + sMuted.Render(" step through turns   ") + sKey.Render("⏎") + sMuted.Render(" details   ") + sKey.Render("O") + sMuted.Render(" open in Rex")
	return []string{out[0], out[1], out[2], tl, "", keys}
}

func (a *app) grid() string {
	days := 7
	cell := map[string][]float64{}
	cnt := map[string][]int{}
	for _, ag := range heatAgents {
		cell[ag] = make([]float64, days)
		cnt[ag] = make([]int, days)
	}
	hi := 0.0
	var walk func(*node)
	walk = func(n *node) {
		if n.kind == kAttempt && n.ago < days && n.state != "queued" {
			d := days - 1 - n.ago
			cell[n.agent][d] += n.cost
			cnt[n.agent][d]++
			hi = max(hi, cell[n.agent][d])
		}
		for _, c := range n.kids {
			walk(c)
		}
	}
	for _, r := range a.roots {
		walk(r)
	}
	today := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	cw, nameW := 14, 16
	body := []string{a.summary(), "", " " + sBright.Render("SPEND BY AGENT AND DAY") + sMuted.Render("  darker is more · placeholder rates"), ""}
	hdr := " " + padR("", nameW)
	for d := 0; d < days; d++ {
		label := today.AddDate(0, 0, d-(days-1)).Format("Mon 02")
		if d == days-1 {
			label = "today"
		}
		st := sMuted
		if d == a.lz.gx {
			st = sBright
		}
		hdr += padR(st.Render(" "+label), cw)
	}
	body = append(body, hdr+padL(sMuted.Render("TOTAL"), 10))
	shades := []string{"#3c3836", "#4b4a2c", "#5e6230", "#7b8235", "#98a03d", gbGreen}
	colT := make([]float64, days)
	for y, ag := range heatAgents {
		l := " " + padR(pill(ag, roleColor(ag)), nameW)
		tot := 0.0
		for d, v := range cell[ag] {
			tot += v
			colT[d] += v
			selCell := d == a.lz.gx && y == a.lz.gy
			txt := " ·"
			if v > 0 {
				txt = fmt.Sprintf(" %s ×%d", usd(v), cnt[ag][d])
			}
			if selCell {
				l += lg.NewStyle().Background(lg.Color(gbAqua)).Foreground(lg.Color(gbBg0)).Bold(true).Render(padR(txt, cw-1)) + " "
				continue
			}
			if v == 0 {
				l += padR(sFaint.Render(txt), cw)
				continue
			}
			i := 1 + int(v/hi*float64(len(shades)-2)+0.5)
			fgc := gbFg
			if i >= 4 {
				fgc = gbBg0
			}
			l += lg.NewStyle().Background(lg.Color(shades[i])).Foreground(lg.Color(fgc)).Render(padR(txt, cw-1)) + " "
		}
		body = append(body, l+padL(fg(gbFg).Bold(true).Render(usd(tot)), 10), "")
	}
	ft := " " + padR(sMuted.Render("all agents"), nameW)
	for _, v := range colT {
		ft += padR(sText.Render(" "+usd(v)), cw)
	}
	body = append(body, sLine.Render(strings.Repeat("─", a.width)), ft, "")
	ag := heatAgents[a.lz.gy]
	d := 6 - a.lz.gx
	label := today.AddDate(0, 0, -d).Format("Mon 02 Jan")
	body = append(body, " "+pill(ag, roleColor(ag))+sMuted.Render(" on ")+sText.Render(label)+sMuted.Render(fmt.Sprintf(": %d sessions, ", cnt[ag][a.lz.gx]))+sText.Render(usd(cell[ag][a.lz.gx])))
	body = append(body, " "+sKey.Render("⏎")+sMuted.Render(" open that day's lanes, every agent"))
	return a.frame(body, a.footer("h j k l", "move", "⏎", "open day", "w", "window", "7", "this view"))
}
