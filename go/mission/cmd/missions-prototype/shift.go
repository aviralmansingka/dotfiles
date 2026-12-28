package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Shift: time is the page. One row per mission, one square per ten minutes,
// and what needs you is a deck you clear one card at a time.

const replayTicks = 160

func (v *view) cutoff(n int) int {
	if v.replay == 0 {
		return n
	}
	d := v.now - v.replay
	if d >= replayTicks {
		v.replay = 0
		return n
	}
	return n * d / replayTicks
}

func (v *view) shift(a rect) {
	k := v.k
	total := len(v.spend)
	if v.phone() {
		off := v.off["main"]
		var h int
		rows := len(v.missions())*3 + 1
		k.in(rect{0, a.y, v.w, a.h - 2}, func() {
			h = v.deckCard(rect{1, a.y - off, v.w - 2, 0})
			v.timeline(rect{0, a.y - off + h + 1, v.w, rows}, "rows", total)
		})
		v.limit("main", h+1+rows, a.h-2)
		info, ic := v.squareLine()
		for i, l := range wrap(info, v.w-2) {
			if i < 2 {
				k.put(1, a.y+a.h-2+i, l, ic)
			}
		}
		return
	}
	dw := 48
	if v.open != "" {
		dw = 0
	}
	left := rect{a.x + 1, a.y, a.w - dw - 2, a.h}
	var merged, backs int
	for _, m := range v.missions() {
		for _, s := range m.hist[:min(len(m.hist), v.seen(total))] {
			if s.st == 'x' {
				backs++
			}
			if s.st == 'd' && strings.HasSuffix(s.text, "merged") {
				merged++
			}
		}
	}
	x := k.bold(left.x, a.y, "While you were away", brite)
	x = k.put(x+2, a.y, fmt.Sprintf("%d merged", merged), green)
	x = k.put(x+2, a.y, fmt.Sprintf("%d sent back by verifiers", backs), orng)
	k.put(x+2, a.y, fmt.Sprintf("$%.0f spent", v.spend[max(0, v.seen(total)-1)]), muted)
	v.timeline(rect{left.x, a.y + 2, left.w, a.h - 2}, "main", total)
	if dw > 0 {
		k.vline(a.x+a.w-dw-1, a.y, a.h, bg3)
		r := rect{a.x + a.w - dw + 1, a.y, dw - 2, a.h}
		h := v.deckCard(r)
		v.crewNow(rect{r.x, r.y + h + 1, r.w, r.h - h - 1})
	}
}

func (v *view) seen(n int) int { return v.cutoff(n) }

func (v *view) crewNow(r rect) {
	k := v.k
	k.bold(r.x, r.y, "On shift now", brite)
	y := r.y + 2
	for _, a := range v.crew {
		if a.step == nil || y+2 > r.y+r.h {
			continue
		}
		s := a.step
		k.sprite(r.x, y, a, v.now)
		at := k.bold(r.x+7, y, a.name, a.col)
		k.put(at+1, y, cut(s.title, r.w-(at-r.x)-2), text)
		if s.st == checking {
			v.votes(r.x+7, y+1, s)
			k.put(r.x+11, y+1, "verifiers are voting", purp)
		} else {
			k.bar(r.x+7, y+1, 10, s.prog, a.col, bg3)
			k.put(r.x+18, y+1, s.phase(), muted)
		}
		k.hit(rect{r.x, y, r.w, 2}, "s:"+s.key())
		y += 3
	}
}

func (v *view) deckCard(r rect) int {
	k := v.k
	cs := v.mine(v.calls())
	if len(cs) == 0 {
		k.fill(rect{r.x, r.y, r.w, 3}, mix(bg1, green, .15))
		k.bold(r.x+2, r.y+1, "✓ Nothing needs you", green)
		return 3
	}
	s := cs[v.deck%len(cs)]
	q := wrap(s.gate.q, r.w-4)
	n := 3
	if len(s.gate.opts) > 0 {
		n = len(s.gate.opts)*4 - 1
	}
	h := 7 + len(q) + n
	for i := 1; i < min(3, len(cs)); i++ {
		k.fill(rect{r.x + i, r.y + h, r.w - 2*i, 1}, mix(bg0, yelw, .35-.12*float64(i)))
		h++
	}
	h -= min(2, len(cs)-1)
	k.box(rect{r.x, r.y, r.w, h}, yelw, bg1)
	k.str(r.x+2, r.y, fmt.Sprintf(" ◆ Your call, %d of %d ", v.deck%len(cs)+1, len(cs)), yelw, keep, true)
	if len(cs) > 1 {
		k.str(r.x+r.w-10, r.y, " Later › ", aqua, keep, true)
		k.hit(rect{r.x + r.w - 11, r.y - 1, 11, 3}, "later")
	}
	k.put(r.x+2, r.y+1, cut(fmt.Sprintf("#%d %s · %s", s.m.num, s.id, s.m.title), r.w-4), muted)
	k.hit(rect{r.x, r.y + 2, r.w, len(q) + 2}, "s:"+s.key())
	y := r.y + 3
	for _, l := range q {
		k.bold(r.x+2, y, l, brite)
		y++
	}
	at := v.votes(r.x+2, y, s)
	at = k.put(at+1, y, "verifiers", muted)
	at = k.put(at+2, y, fmt.Sprintf("+%d −%d", s.add, s.del), green)
	k.put(at+2, y, "details ›", aqua)
	v.call(s, r.x+2, y+2, r.w-4, 3)
	return h + min(2, len(cs)-1)
}

var histCols = map[byte]rgb{'w': blue, 'x': orng, 'c': yelw, 'd': green, 'p': faint}

func (v *view) timeline(r rect, key string, total int) {
	k := v.k
	label := 31
	if v.phone() {
		label = 1
	}
	cols := (r.w - label - 1) / 2
	from := max(0, total-cols)
	seen := v.cutoff(total)
	axis := func(y int) {
		for i := range cols {
			if m := (from + i - 47) * 10; ((m+40)%60+60)%60 == 0 && i < cols-3 {
				h := v.at(from + i)
				h = strings.Replace(h, ":00", "", 1)
				if v.phone() && ((m+40)/60%2+2)%2 == 1 {
					continue
				}
				k.put(r.x+label+i*2, y, h, faint)
			}
		}
	}
	ms := v.missions()
	foot := 8
	if v.phone() {
		foot = 0
	}
	axis(r.y)
	body := rect{r.x, r.y + 1, r.w, r.h - foot - 1}
	off := v.off[key]
	content := 0
	k.in(body, func() {
		y := body.y + 0 - off
		for _, m := range ms {
			sy := y
			live := v.liveStep(m)
			tc := brite
			if m.merged {
				tc = muted
			}
			_, my, _ := v.move("row:"+m.id, 0, y+off, 0)
			y = my - off
			if v.phone() {
				k.bold(1, y, cut(m.title, v.w-14), tc)
				k.right(v.w-1, y, v.word(m), v.wordCol(m))
				sy = y + 1
				k.hit(rect{0, y, r.w, 1}, "m:"+m.id)
			} else {
				if v.sel == "m:"+m.id || v.open == m.id {
					k.fill(rect{r.x, y, r.w, 2}, bg1)
				}
				k.put(r.x, y, "▌", m.col)
				k.bold(r.x+2, y, cut(m.title, label-4), tc)
				k.put(r.x+2, y+1, cut(live, label-4), v.wordCol(m))
				sy = y
				k.hit(rect{r.x, y, r.w, 2}, "m:"+m.id)
			}
			for i := range cols {
				j := from + i
				if j >= len(m.hist) {
					break
				}
				x := r.x + label + i*2
				s := m.hist[j]
				c, ok := histCols[s.st]
				if s.st == 'w' {
					c = mix(bg0, blue, min(1, .4+.3*float64(s.n)))
				}
				id := fmt.Sprintf("sq:%s:%d", m.id, j)
				switch {
				case j >= seen:
					k.put(x, sy, "·", bg3)
					continue
				case !ok:
					k.put(x, sy, "·", bg3)
				default:
					if v.square == id || j == len(m.hist)-1 && s.st == 'w' && v.now/8%2 == 0 {
						c = brite
					}
					k.put(x, sy, "■", c)
				}
				k.hit(rect{x, sy, 2, 1}, id)
			}
			step := 3
			if !v.phone() && len(ms) > 13 {
				step = 2
			}
			y += step
		}
		content = y + off - body.y
	})
	v.limit(key, content, body.h)
	y := body.y + body.h
	if v.phone() {
		return
	}
	info, ic := v.squareLine()
	k.put(r.x, y+3, "Agents working", muted)
	k.put(r.x, y+4, "per ten minutes", faint)
	fl := make([][2]float64, 0, cols)
	for i := range cols {
		if from+i < min(seen, len(v.busy)) {
			fl = append(fl, [2]float64{v.busy[from+i], 0})
		}
	}
	k.bars(r.x+label, y, 5, 2, fl, blue, blue)
	k.put(r.x+label, y+6, cut(info, r.w-label-2), ic)
	k.btn(rect{r.x, y + 6, 12, 1}, "▶ Replay", "replay", aqua, true)
}

func (v *view) squareLine() (string, rgb) {
	if p := strings.Split(v.square, ":"); len(p) == 3 {
		j, _ := strconv.Atoi(p[2])
		if m := v.mission(p[1]); m != nil && j < len(m.hist) {
			return v.at(j) + "  " + m.hist[j].text, brite
		}
	}
	return "Tap a square to see what happened then", faint
}

func (v *view) liveStep(m *mission) string {
	if m.merged {
		return "merged as " + m.pr
	}
	if m.paused {
		return "paused"
	}
	out := ""
	for _, s := range m.steps {
		switch s.st {
		case call:
			return "needs you: " + s.title
		case working, checking:
			if out == "" {
				out = s.by.name + ": " + s.title
			}
		}
	}
	if out == "" {
		return "waiting for a free agent"
	}
	return out
}

func (v *view) word(m *mission) string {
	if m.merged {
		return m.pr
	}
	n := 0
	for _, s := range m.steps {
		if s.st == done {
			n++
		}
		if s.st == call {
			return "needs you"
		}
	}
	if m.paused {
		return "paused"
	}
	return fmt.Sprintf("%d of %d", n, len(m.steps))
}

func (v *view) wordCol(m *mission) rgb {
	if m.merged {
		return green
	}
	for _, s := range m.steps {
		if s.st == call {
			return yelw
		}
	}
	return muted
}
