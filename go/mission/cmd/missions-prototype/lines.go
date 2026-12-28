package main

import (
	"fmt"
	"strconv"
)

// Lines: every mission is a metro line, its steps are the stations, and the
// crew stand where they work.

func (v *view) lines(a rect) {
	k := v.k
	top := a.y
	if !v.phone() {
		x := k.put(a.x+1, a.y+1, "Free crew ", muted)
		for _, c := range v.crew {
			if c.step == nil && x < a.x+a.w-8 {
				k.sprite(x+1, a.y, c, v.now)
				x += 8
			}
		}
		if v.open == "" {
			v.trends(a.x+a.w-62, a.y)
		}
		top += 3
	} else {
		v.trends(1, a.y)
		top += 4
	}
	room := rect{a.x, top, a.w, a.y + a.h - top}
	off := v.off["main"]
	total := 0
	k.in(room, func() {
		y := top - off
		for _, m := range v.missions() {
			_, my, _ := v.move("line:"+m.id, 0, y+off, 0)
			if v.phone() {
				y += v.phoneLine(m, my-off)
			} else {
				y += v.line(m, rect{a.x, my - off, a.w, 0})
			}
		}
		total = y + off - top
	})
	v.limit("main", total, room.h)
}

func (v *view) trends(x, y int) {
	k := v.k
	c := 20
	if v.phone() {
		c = 15
	}
	for i, s := range []string{fmt.Sprint(v.working(), " working"), fmt.Sprint(v.merged, " merged"), fmt.Sprintf("$%.0f", v.spend[len(v.spend)-1])} {
		k.bold(x+i*c, y, s, []rgb{blue, green, orng}[i])
		k.trend(x+i*c, y+1, c-3, [][]float64{v.busy, v.mergedAt, v.spend}[i], []rgb{blue, green, orng}[i])
	}
}

func (v *view) line(m *mission, r rect) int {
	k := v.k
	tracks, depth := 1, 0
	for _, s := range m.steps {
		tracks, depth = max(tracks, s.track+1), max(depth, s.depth)
	}
	h := tracks*5 + 1
	if m.merged {
		h = 3
	}
	id := "m:" + m.id
	if v.sel == id || v.open == m.id {
		k.fill(rect{r.x, r.y, r.w, h - 1}, bg1)
	}
	k.hit(rect{r.x, r.y, r.w, h}, id)
	const head = 31
	base := r.y + 2
	if m.merged {
		base = r.y
	}
	k.fill(rect{r.x + 1, base, 6, 1}, m.col)
	k.str(r.x+2, base, strconv.Itoa(m.num), bgHard, keep, true)
	tc := brite
	if m.merged {
		tc = muted
	}
	k.bold(r.x+8, base, cut(m.title, head-10), tc)
	sub, sc := m.project, faint
	switch {
	case m.paused:
		sub, sc = "paused", orng
	case m.merged:
		sub = m.project + " · " + m.pr
	}
	k.put(r.x+8, base+1, sub, sc)
	sw := (r.w - head - 4) / 5
	if v.open != "" {
		sw = (r.w - head - 2) / max(3, depth+1)
	}
	sx := func(s *step) int { return r.x + head + s.depth*sw }
	sy := func(s *step) int {
		if m.merged {
			return base
		}
		return base + s.track*5
	}
	seg := func(on bool) rgb {
		if on {
			return m.col
		}
		return bg3
	}
	// Tracks not yet reached go first, so the lit ones cross over them.
	for pass := range 2 {
		for _, s := range m.steps {
			for _, n := range s.needs {
				if (n.st == done) != (pass == 1) {
					continue
				}
				c := seg(n.st == done)
				x0, y0, x1, y1 := sx(n)+1, sy(n), sx(s), sy(s)
				bend := x1 - 1
				if y0 == y1 || m.merged {
					k.hline(x0, y0, x1-x0, '━', c)
					continue
				}
				k.hline(x0, y0, bend-x0, '━', c)
				k.hline(bend+1, y1, x1-bend-1, '━', c)
				lo, hi := min(y0, y1), max(y0, y1)
				for y := lo + 1; y < hi; y++ {
					k.set(bend, y, '┃', c, keep, false)
				}
				if y1 > y0 {
					k.set(bend, y0, '┳', c, keep, false)
					k.set(bend, y1, '┗', c, keep, false)
				} else {
					k.set(bend, y0, '┛', c, keep, false)
					k.set(bend, y1, '┳', c, keep, false)
				}
			}
		}
	}
	for _, s := range m.steps {
		x, y := sx(s), sy(s)
		v.station(s, x, y)
		if m.merged {
			continue
		}
		c := text
		if s.st == waiting {
			c = faint
		}
		k.put(x, y+1, cut(s.title, sw-2), c)
		switch s.st {
		case working:
			k.bar(x, y+2, min(12, sw-3), s.prog, s.by.col, bg3)
		case checking:
			v.votes(x, y+2, s)
			k.put(x+4, y+2, cut("verifiers", sw-6), purp)
		case call:
			if len(s.gate.opts) > 0 {
				k.btn(rect{x, y + 2, sw - 3, 1}, fmt.Sprintf("Choose 1 of %d", len(s.gate.opts)), "s:"+s.key(), yelw, true)
			} else {
				k.btn(rect{x, y + 2, 9, 1}, "Approve", "ok:"+s.key(), yelw, true)
				k.btn(rect{x + 10, y + 2, min(8, sw-12), 1}, "Back", "back:"+s.key(), orng, false)
			}
		case done:
			k.put(x, y+2, fmt.Sprintf("+%d −%d", s.add, s.del), mix(green, bg0, .4))
		}
	}
	if m.merged {
		return h
	}
	v.riders(m, func(s *step) (int, int) { return sx(s) + 2, sy(s) - 2 })
	return h
}

func (v *view) riders(m *mission, at func(*step) (int, int)) {
	for _, s := range m.steps {
		if s.st == working || s.st == checking {
			x, y := at(s)
			off := v.off["main"]
			x, y, _ = v.move("crew:"+s.by.name, x, y+off, 0)
			a := s.by
			v.over = append(v.over, func() {
				v.k.in(rect{v.area.x, v.area.y + 3, v.area.w, v.area.h - 3}, func() {
					v.k.sprite(x, y-off, a, v.now)
					if !v.phone() {
						v.k.put(x+6, y-off+1, a.name, a.col)
					}
				})
			})
		}
	}
}

func (v *view) station(s *step, x, y int) {
	r, c := '●', s.m.col
	switch s.st {
	case waiting:
		r, c = '○', faint
	case call:
		r, c = '◆', yelw
		if v.now/10%2 == 0 {
			c = brite
		}
	case working, checking:
		r, c = '◉', brite
	}
	v.k.set(x, y, r, c, keep, true)
}

func (v *view) phoneLine(m *mission, y0 int) int {
	k := v.k
	id := "m:" + m.id
	if m.merged {
		k.fill(rect{1, y0, 5, 1}, m.col)
		k.str(2, y0, strconv.Itoa(m.num), bgHard, keep, true)
		k.put(7, y0, cut(m.title, v.w-18), muted)
		k.right(v.w-1, y0, m.pr, green)
		k.hit(rect{0, y0, v.w, 2}, id)
		return 2
	}
	k.fill(rect{1, y0, 5, 1}, m.col)
	k.str(2, y0, strconv.Itoa(m.num), bgHard, keep, true)
	k.bold(7, y0, cut(m.title, v.w-8), brite)
	depth := 0
	for _, s := range m.steps {
		depth = max(depth, s.depth)
	}
	sw := (v.w - 8) / max(1, depth)
	sx := func(s *step) int { return 2 + s.depth*sw + s.track*3 }
	ly := y0 + 1
	for _, s := range m.steps {
		if s.st == working || s.st == checking {
			ly = y0 + 3
		}
	}
	last := 2 + depth*sw
	k.hline(2, ly, last-2, '━', bg3)
	for _, s := range m.steps {
		for _, n := range s.needs {
			if n.st == done {
				k.hline(sx(n), ly, sx(s)-sx(n), '━', m.col)
			}
		}
	}
	for _, s := range m.steps {
		v.station(s, sx(s), ly)
	}
	v.riders(m, func(s *step) (int, int) { return max(0, sx(s)-2+s.track*4), ly - 2 })
	y := ly + 1
	var ask *step
	for _, s := range m.steps {
		switch {
		case s.st == working || s.st == checking:
			at := k.put(2, y, s.by.name, s.by.col)
			k.put(at+1, y, cut(s.id+" "+s.title, v.w-at-8), muted)
			if s.st == checking {
				v.votes(v.w-4, y, s)
			} else {
				k.right(v.w-1, y, fmt.Sprintf("%d%%", int(s.prog*100)), muted)
			}
			y++
		case s.st == call && !m.paused:
			ask = s
		}
	}
	if m.paused {
		k.put(2, y, "Paused", orng)
		y++
	} else if y == ly+1 && ask == nil {
		k.put(2, y, "Waiting for a free agent", faint)
		y++
	}
	k.hit(rect{0, y0, v.w, y - y0 + 1}, id)
	if ask != nil {
		for _, l := range wrap(ask.gate.q, v.w-4) {
			k.put(2, y, l, yelw)
			y++
		}
		k.hit(rect{0, y0, v.w, y - y0}, id)
		if len(ask.gate.opts) > 0 {
			k.btn(rect{2, y, v.w - 4, 3}, fmt.Sprintf("Choose 1 of %d", len(ask.gate.opts)), "s:"+ask.key(), yelw, true)
			y += 3
		} else {
			y = v.call(ask, 2, y, v.w-4, 3)
		}
	}
	k.hline(1, y, v.w-2, '─', bg2)
	return y + 1 - y0
}
