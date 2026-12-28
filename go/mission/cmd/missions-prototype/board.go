package main

import (
	"fmt"
	"slices"
	"strconv"
)

// Floor: every step is a card, and agents carry the cards between four lanes.

var laneNames = []string{"Next", "Working", "Your call", "Done"}
var laneCols = []rgb{muted, blue, yelw, green}

type item struct {
	s *step
	m *mission // a merged mission folded into one card
}

func (it item) id() string {
	if it.m != nil {
		return "m:" + it.m.id
	}
	return "s:" + it.s.key()
}

func (v *view) laneItems() (out [4][]item) {
	for _, m := range v.missions() {
		if m.merged {
			out[3] = append(out[3], item{m: m})
			continue
		}
		for _, s := range m.steps {
			l := map[state]int{waiting: 0, working: 1, checking: 1, call: 2, done: 3}[s.st]
			out[l] = append(out[l], item{s: s})
		}
	}
	when := func(it item) int {
		if it.m != nil {
			return it.m.moved
		}
		return it.s.moved
	}
	slices.SortStableFunc(out[0], func(a, b item) int {
		r := func(i item) int {
			if i.s.after() == "" {
				return 0
			}
			return i.s.depth
		}
		return r(a) - r(b)
	})
	for _, l := range []int{1, 2} {
		slices.SortStableFunc(out[l], func(a, b item) int { return when(a) - when(b) })
	}
	slices.SortStableFunc(out[3], func(a, b item) int { return when(b) - when(a) })
	return
}

func (v *view) panelW() int {
	if v.open != "" || v.phone() {
		return 0
	}
	return 47
}

func (v *view) laneRect(i int) rect {
	a := v.area
	if v.phone() {
		return rect{0, a.y + 14, v.w, a.h - 14}
	}
	x := a.x + v.panelW()
	w := (a.x + a.w - x) / 4
	return rect{x + i*w, a.y + 2, w, a.h - 2}
}

const cardH = 4

func (v *view) board(a rect) {
	k := v.k
	items := v.laneItems()
	tabs := 0
	if v.phone() {
		off := v.off[fmt.Sprint("lane", v.lane)]
		tabs = a.y + max(0, 10-off)
		k.in(rect{0, a.y, v.w, tabs - a.y}, func() { v.pulse(rect{1, a.y - off, v.w - 2, 9}) })
		cw := v.w / 4
		for i, n := range laneNames {
			r := rect{i * cw, tabs, cw, 3}
			bg, fg := bg1, laneCols[i]
			if i == v.lane {
				bg, fg = laneCols[i], bgHard
			}
			k.fill(rect{r.x, r.y, r.w - 1, 3}, bg)
			k.str(r.x+(cw-1-size(n))/2, r.y, n, fg, keep, true)
			c := strconv.Itoa(len(items[i]))
			k.str(r.x+(cw-1-size(c))/2, r.y+1, c, fg, keep, true)
			k.hit(r, "lane:"+strconv.Itoa(i))
		}
	} else if v.panelW() > 0 {
		v.panel(rect{a.x + 1, a.y, v.panelW() - 2, a.h})
		k.vline(a.x+v.panelW()-1, a.y, a.h, bg3)
	}
	for i := range 4 {
		if v.phone() && i != v.lane {
			continue
		}
		r := v.laneRect(i)
		if !v.phone() {
			x := k.bold(r.x+1, a.y, "● "+laneNames[i], laneCols[i])
			k.put(x+1, a.y, strconv.Itoa(len(items[i])), faint)
			if n := len(v.mine(v.approvable())); i == 2 && n > 0 {
				k.btn(rect{r.x + r.w - 12, a.y, 11, 1}, fmt.Sprintf("Approve %d", n), "okall", yelw, true)
			}
		}
		key := fmt.Sprint("lane", i)
		off := v.limit(key, v.laneH(items[i], i), r.h)
		clip := r
		if v.phone() {
			clip = rect{0, tabs + 4, v.w, a.y + a.h - tabs - 4}
		}
		k.in(clip, func() {
			y := r.y
			if len(items[i]) == 0 {
				k.put(r.x+2, y+1-off, []string{"Nothing is waiting", "Nobody is working", "Nothing needs you", "Nothing yet"}[i], faint)
			}
			for _, it := range items[i] {
				h := v.cardH(it, i)
				x, cy, fly := v.move(it.id(), r.x+1, y, i)
				c := rect{x, cy - off, r.w - 2, h}
				if fly && !v.phone() {
					v.over = append(v.over, func() { k.in(v.area, func() { v.card(it, c, true) }) })
				} else {
					v.card(it, c, false)
				}
				y += h + 1
			}
		})
	}
}

func (v *view) cardH(it item, lane int) int {
	if lane == 2 && v.phone() {
		n := len(wrap(it.s.gate.q, v.w-8))
		if len(it.s.gate.opts) > 0 {
			return cardH + n + len(it.s.gate.opts)*4
		}
		return cardH + n + 4
	}
	if lane == 3 && it.s != nil {
		return 3
	}
	return cardH
}
func (v *view) laneH(its []item, lane int) (n int) {
	for _, it := range its {
		n += v.cardH(it, lane) + 1
	}
	return
}

func (v *view) card(it item, r rect, fly bool) {
	k := v.k
	bg := bg1
	if it.m != nil {
		m := it.m
		bg = mix(bg1, green, .18)
		if v.sel == it.id() {
			bg = mix(bg, aqua, .3)
		}
		k.fill(r, bg)
		k.vline(r.x, r.y, r.h, m.col)
		k.put(r.x+2, r.y, fmt.Sprintf("#%d", m.num), faint)
		k.right(r.x+r.w-1, r.y, m.pr, blue)
		k.bold(r.x+2, r.y+1, cut("✓ "+m.title, r.w-3), brite)
		k.put(r.x+2, r.y+2, fmt.Sprintf("merged, %d steps", len(m.steps)), green)
		x := r.x + 2
		for range m.steps {
			x = k.put(x, r.y+3, "━━ ", green)
		}
		k.hit(r, it.id())
		return
	}
	s := it.s
	hot := s.by != nil && s.st != waiting
	switch {
	case fly && s.by != nil:
		bg = mix(bg1, s.by.col, .35)
	case s.st == done:
		bg = mix(bg1, green, .1)
	case v.now-s.moved < 40 && hot:
		bg = mix(bg1, s.by.col, .3*(1-float64(v.now-s.moved)/40))
	}
	if v.sel == it.id() {
		bg = mix(bg, aqua, .28)
	}
	if fly {
		k.fill(rect{r.x + 1, r.y + 1, r.w, r.h}, bgHard)
	}
	k.fill(r, bg)
	for y := range r.h {
		k.set(r.x, r.y+y, '▌', s.m.col, keep, false)
	}
	k.hit(r, it.id())
	k.put(r.x+2, r.y, fmt.Sprintf("#%d %s", s.m.num, s.id), faint)
	k.right(r.x+r.w-1, r.y, s.m.project, mix(faint, bg, .2))
	tc := brite
	if s.st == waiting && s.after() != "" {
		tc = muted
	}
	k.bold(r.x+2, r.y+1, cut(s.title, r.w-3), tc)
	switch s.st {
	case waiting:
		n := s.after()
		if n == "" {
			n = "Next free agent takes it"
		}
		if s.m.paused {
			n = "Paused"
		}
		k.put(r.x+2, r.y+2, cut(n, r.w-3), faint)
	case working:
		w := r.w - 9
		k.put(r.x+2, r.y+2, cut(s.phase(), w), muted)
		k.bar(r.x+2, r.y+3, w-1, s.prog, s.by.col, bg3)
		if !fly {
			k.sprite(r.x+r.w-6, r.y+2, s.by, v.now)
		}
	case checking:
		v.votes(r.x+2, r.y+2, s)
		k.put(r.x+6, r.y+2, "verifiers", purp)
		k.bar(r.x+2, r.y+3, r.w-10, 1, s.by.col, bg3)
		if !fly {
			k.sprite(r.x+r.w-6, r.y+2, s.by, v.now)
		}
	case done:
		v.votes(r.x+2, r.y+2, s)
		k.right(r.x+r.w-1, r.y+2, fmt.Sprintf("+%d −%d", s.add, s.del), green)
	case call:
		if v.phone() {
			y := r.y + 3
			for _, l := range wrap(s.gate.q, r.w-6) {
				k.put(r.x+2, y, l, yelw)
				y++
			}
			v.votes(r.x+2, r.y+2, s)
			k.right(r.x+r.w-1, r.y+2, fmt.Sprintf("+%d −%d", s.add, s.del), green)
			v.call(s, r.x+2, y+1, r.w-4, 3)
			return
		}
		if len(s.gate.opts) > 0 {
			k.put(r.x+2, r.y+2, cut(s.gate.q, r.w-3), yelw)
			k.put(r.x+2, r.y+3, fmt.Sprintf("%d choices, open to pick", len(s.gate.opts)), muted)
			return
		}
		v.votes(r.x+2, r.y+2, s)
		k.put(r.x+6, r.y+2, fmt.Sprintf("+%d −%d", s.add, s.del), green)
		v.call(s, r.x+2, r.y+3, r.w-3, 1)
	}
	if fly && s.by != nil {
		k.sprite(r.x+r.w/2-2, r.y+r.h, s.by, v.now)
	}
}

var turnCols = map[byte]rgb{'w': blue, 'd': green, 'x': orng}

// grid is one square for each agent turn, newest last.
func (v *view) grid(r rect) {
	k := v.k
	cols := r.w / 2
	var ts []*turn
	for _, t := range v.turns {
		if v.shown(t.s.m) {
			ts = append(ts, t)
		}
	}
	room := cols * r.h
	start := 0
	if len(ts) > room-cols/2 {
		start = (len(ts) - room + cols - 1 + cols/2) / cols * cols
	}
	for i := range room {
		x, y := r.x+i%cols*2, r.y+i/cols
		if start+i >= len(ts) {
			k.put(x, y, "■", bg1)
			continue
		}
		t := ts[start+i]
		c := turnCols[t.kind]
		if t.kind == 'w' && t.s.st == working && t == t.s.turns[len(t.s.turns)-1] && v.now/8%2 == 0 {
			c = brite
		} else if t.kind == 'd' {
			c = mix(c, bg0, float64((start+i)*7%5)*.07)
		}
		id := "turn:" + strconv.Itoa(slices.Index(v.turns, t))
		if v.square == id {
			c = brite
		}
		k.put(x, y, "■", c)
		k.hit(rect{x, y, 2, 1}, id)
	}
}

func (v *view) legend(x, y int) {
	k := v.k
	for _, l := range []struct {
		n string
		c rgb
	}{{"live", blue}, {"kept", green}, {"sent back", orng}} {
		x = k.put(x, y, "■  ", l.c)
		x = k.put(x, y, l.n+"  ", muted)
	}
}

func (v *view) turnLine(w int) string {
	if n, err := strconv.Atoi(trim(v.square, "turn:")); err == nil && n < len(v.turns) {
		t := v.turns[n]
		return cut(fmt.Sprintf("%s · #%d %s · %s · %s", t.who, t.s.m.num, t.s.id, t.at, map[byte]string{'w': "live", 'd': "kept", 'x': "sent back"}[t.kind]), w)
	}
	return ""
}

func trim(s, p string) string {
	if len(s) > len(p) && s[:len(p)] == p {
		return s[len(p):]
	}
	return ""
}

func (v *view) pulse(r rect) {
	k := v.k
	c := r.w / 3
	for i, s := range [][2]string{{"Working", fmt.Sprint(v.working())}, {"Merged", fmt.Sprint(v.merged)}, {"Spent", fmt.Sprintf("$%.0f", v.spend[len(v.spend)-1])}} {
		x := r.x + i*c
		k.put(x, r.y, s[0], muted)
		k.bold(x, r.y+1, s[1], brite)
		k.trend(x+4, r.y+1, c-6, [][]float64{v.busy, v.mergedAt, v.spend}[i], []rgb{blue, green, orng}[i])
	}
	v.grid(rect{r.x, r.y + 4, r.w, r.h - 5})
	if t := v.turnLine(r.w); t != "" {
		k.put(r.x, r.y+r.h-1, t, brite)
	} else {
		v.legend(r.x, r.y+r.h-1)
	}
}

func (v *view) panel(r rect) {
	k := v.k
	c := r.w / 3
	for i, s := range [][2]string{{"Working", fmt.Sprintf("%d", v.working())}, {"Merged", fmt.Sprint(v.merged)}, {"Spent", fmt.Sprintf("$%.0f", v.spend[len(v.spend)-1])}} {
		x := r.x + i*c
		k.fill(rect{x, r.y, c - 1, 4}, bg1)
		k.put(x+1, r.y, s[0], muted)
		k.bold(x+1, r.y+1, s[1], brite)
		k.put(x+1, r.y+3, []string{"of 12", "today", "today"}[i], faint)
		k.trend(x+6, r.y+1, c-8, [][]float64{v.busy, v.mergedAt, v.spend}[i], []rgb{blue, green, orng}[i])
	}
	y := r.y + 5
	k.bold(r.x, y, "Turns", brite)
	k.put(r.x+7, y, "1 square = 1 agent turn", faint)
	crewY := r.y + r.h - 13
	gh := max(5, crewY-y-12)
	v.grid(rect{r.x, y + 1, r.w, gh})
	y += gh + 1
	if t := v.turnLine(r.w); t != "" {
		k.put(r.x, y, t, brite)
	} else {
		v.legend(r.x, y)
	}
	y += 2
	k.bold(r.x, y, "Cards moved", brite)
	at := k.put(r.x+14, y, "■ ", purp)
	at = k.put(at, y, "agents  ", muted)
	at = k.put(at, y, "■ ", yelw)
	k.put(at, y, "you", muted)
	n := r.w / 2
	fl := v.flow[max(0, len(v.flow)-n):]
	k.bars(r.x, y+1, 5, 2, fl, purp, yelw)
	k.hline(r.x, y+6, r.w, '─', bg3)
	y = crewY
	k.bold(r.x, y, "Crew", brite)
	k.put(r.x+6, y, "free agents take the next card", faint)
	v.roster(rect{r.x, y + 2, r.w, 11}, 6)
}

func (v *view) roster(r rect, cols int) {
	k := v.k
	cw := r.w / cols
	for i, a := range v.crew {
		x, y := r.x+i%cols*cw, r.y+i/cols*5
		if a.step == nil {
			if v.now-a.freed > 26 {
				k.sprite(x, y, a, v.now)
			}
			k.put(x, y+2, a.name, muted)
			continue
		}
		k.put(x, y, fmt.Sprintf("#%d", a.step.m.num), mix(a.col, bg0, .25))
		k.bar(x, y+1, 5, a.step.prog, a.col, bg3)
		k.put(x, y+2, a.name, a.col)
		k.hit(rect{x, y, cw, 3}, "s:"+a.step.key())
	}
}
