package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

type tw struct {
	fx, fy, tx, ty float64
	t0, dur        int
	lane, seen     int
	fly            bool
}

type popup struct{ kind, id string }

type view struct {
	*world
	w, h    int
	variant int
	proj    int
	lane    int
	open    string
	sel     string
	pop     *popup
	off     map[string]int
	most    map[string]int
	pos     map[string]*tw
	frame   int
	k       *canvas
	writing bool
	draft   string
	square  string
	replay  int
	deck    int
	over    []func()
	area    rect
	shape   string
	stick   bool // a sent message keeps the end in view
}

func newView(w *world, wd, ht int) *view {
	v := &view{world: w, w: wd, h: ht}
	v.reset()
	return v
}

func (v *view) reset() {
	v.off, v.most, v.pos = map[string]int{}, map[string]int{}, map[string]*tw{}
	v.open, v.sel, v.pop, v.square, v.replay, v.writing, v.draft, v.deck, v.lane = "", "", nil, "", 0, false, "", 0, 2
}

func (v *view) phone() bool { return v.w < 90 }

var projects = []string{"All", "dotfiles", "vault", "homelab"}

func (v *view) shown(m *mission) bool { return v.proj == 0 || projects[v.proj] == m.project }

func (v *view) missions() (out []*mission) {
	for _, m := range v.ms {
		if v.shown(m) {
			out = append(out, m)
		}
	}
	rank := func(m *mission) int {
		if m.merged {
			return 2
		}
		return 0
	}
	slices.SortStableFunc(out, func(a, b *mission) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		if a.merged {
			return b.moved - a.moved
		}
		return a.num - b.num
	})
	return
}

func (v *view) mine(ss []*step) (out []*step) {
	for _, s := range ss {
		if v.shown(s.m) {
			out = append(out, s)
		}
	}
	return
}

// move eases a thing to where it belongs now; flying means it changed lanes.
func (v *view) move(key string, x, y, lane int) (int, int, bool) {
	p := v.pos[key]
	tx, ty := float64(x), float64(y)
	if p == nil || p.seen < v.frame-1 || v.still {
		p = &tw{fx: tx, fy: ty, tx: tx, ty: ty, lane: lane}
		v.pos[key] = p
	}
	cx, cy := p.at(v.now)
	if p.tx != tx || p.ty != ty {
		p.fx, p.fy, p.tx, p.ty, p.t0, p.dur = cx, cy, tx, ty, v.now, 8
		if p.lane != lane {
			p.dur, p.fly = 26, true
		} else if p.fly {
			p.dur = 18
		}
		p.lane = lane
		cx, cy = p.at(v.now)
	}
	p.seen = v.frame
	if v.now-p.t0 >= p.dur {
		p.fly = false
	}
	return int(math.Round(cx)), int(math.Round(cy)), p.fly
}

func (p *tw) at(now int) (float64, float64) {
	if p.dur == 0 || now-p.t0 >= p.dur {
		return p.tx, p.ty
	}
	t := float64(now-p.t0) / float64(p.dur)
	t = t * t * (3 - 2*t)
	y := p.fy + (p.ty-p.fy)*t
	if p.fly {
		y -= math.Sin(t*math.Pi) * 2
	}
	return p.fx + (p.tx-p.fx)*t, y
}

func (v *view) render() *canvas {
	v.frame++
	v.k = newCanvas(v.w, v.h)
	v.over = nil
	k := v.k
	if v.open != "" && v.mission(v.open) == nil {
		v.open = ""
	}
	if s := fmt.Sprint(v.open != "", v.w, v.h, v.variant, v.lane); s != v.shape {
		v.shape, v.pos = s, map[string]*tw{}
	}
	x, y, w, bottom := 0, 0, v.w, v.h-1
	if !v.phone() {
		v.rail()
		x, w = 5, v.w-5
	} else {
		bottom = v.h - 4
	}
	if v.phone() && v.open != "" {
		v.detail(rect{0, 0, v.w, v.h})
	} else {
		y = v.header(x, w)
		if v.open != "" {
			pw := 54
			v.detail(rect{v.w - pw, y, pw, v.h - y - 1})
			w -= pw
			k.vline(v.w-pw, y, v.h-y-1, aqua)
		}
		v.area = rect{x, y, w, bottom - y}
		k.in(v.area, func() {
			switch v.variant {
			case 0:
				v.board(v.area)
			case 1:
				v.lines(v.area)
			default:
				v.shift(v.area)
			}
		})
		for _, fn := range v.over {
			fn()
		}
		if v.phone() {
			v.actions()
		} else {
			v.hints()
		}
	}
	v.drawToast()
	v.popup()
	return k
}

func (v *view) rail() {
	k := v.k
	k.fill(rect{0, 0, 4, v.h}, bgHard)
	for i, r := range []string{"@", "≡", "◆", "≋", "▣"} {
		y := 4 + i*3
		col := faint
		if i == 2 {
			col = aqua
			k.fill(rect{0, y - 1, 4, 3}, bg2)
			k.vline(0, y-1, 3, aqua)
		}
		k.bold(2, y, r, col)
		k.hit(rect{0, y - 1, 4, 3}, "nav:"+strconv.Itoa(i))
	}
	k.str(1, 1, "MC", bgHard, aqua, true)
}

func (v *view) header(x, w int) int {
	k := v.k
	name := []string{"Floor", "Lines", "Shift"}[v.variant]
	at := k.bold(x+1, 0, "Missions", brite)
	k.put(at+1, 0, name, faint)
	k.right(x+w-1, 0, "☾ "+v.clock(), muted)
	at = x + 1
	for i, p := range projects {
		lab := " " + p + " "
		n := 0
		for _, s := range v.calls() {
			if i > 0 && s.m.project == p {
				n++
			}
		}
		fg, bg := muted, bg1
		if i == v.proj {
			fg, bg = bgHard, aqua
		}
		was := at
		at = k.str(at, 2, lab, fg, bg, i == v.proj)
		if n > 0 {
			at = k.str(at, 2, "◆"+strconv.Itoa(n), yelw, keep, true)
		}
		k.hit(rect{was, 1, at - was + 1, 3}, "proj:"+strconv.Itoa(i))
		at++
	}
	k.hline(x, 4, w, '─', frame)
	if x > 0 {
		calls := v.approvable()
		if n := len(v.mine(calls)); n > 0 {
			k.btn(rect{x + w - 15, 2, 14, 1}, fmt.Sprintf("Approve %d", n), "okall", yelw, true)
		}
		k.right(x+w-17, 2, fmt.Sprintf("%d working · %d need you · %d merged today", v.working(), len(v.mine(v.calls())), v.merged), muted)
	}
	return 5
}

func (v *view) hints() {
	v.k.put(6, v.h-1, "↑↓←→ move   enter open   a approve   b send back   m message   esc back   v next prototype", faint)
}

// actions is the phone's thumb bar: the same three-row buttons on every screen.
func (v *view) actions() {
	k, y := v.k, v.h-4
	k.fill(rect{0, y, v.w, 4}, bgHard)
	n := len(v.mine(v.approvable()))
	left := "Nothing to approve"
	id := ""
	if n > 0 {
		left, id = fmt.Sprintf("Approve %d", n), "okall"
	}
	a := v.w*3/5 - 1
	if n > 0 {
		k.btn(rect{1, y, a, 3}, left, id, yelw, true)
	} else {
		k.btn(rect{1, y, a, 3}, left, "", faint, false)
	}
	second, sid := "New mission", "new"
	if v.variant == 2 {
		second, sid = "▶ Replay", "replay"
	}
	k.btn(rect{a + 2, y, v.w - a - 3, 3}, second, sid, aqua, false)
}

func (v *view) drawToast() {
	if v.now > v.toastTo || v.toast == "" {
		return
	}
	k := v.k
	w := min(v.w-2, size(v.toast)+6)
	if v.undo != nil {
		w = min(v.w-2, size(v.toast)+15)
	}
	x, y := (v.w-w)/2, v.h-8
	k.fill(rect{x, y, w, 3}, brite)
	room := w - 4
	if v.undo != nil {
		room -= 9
		k.btn(rect{x + w - 9, y, 9, 3}, "Undo", "undo", orng, true)
	}
	k.str(x+2, y+1, cut(v.toast, room), bgHard, keep, true)
}

type choice struct {
	label, note, id string
	col             rgb
}

func (v *view) popup() {
	if v.pop == nil {
		return
	}
	k := v.k
	var title string
	var cs []choice
	switch v.pop.kind {
	case "back":
		s := v.step(v.pop.id)
		title = "Why send " + s.id + " back?"
		for _, r := range []string{"Test it on the real thing", "Show me a recording first", "It does too much", "Wrong approach"} {
			cs = append(cs, choice{r, "", "why:" + v.pop.id + ":" + r, orng})
		}
		cs = append(cs, choice{"In my own words…", "", "words:" + v.pop.id, muted})
	case "menu":
		m := v.mission(v.pop.id)
		if m == nil {
			v.pop = nil
			return
		}
		title = m.title
		cs = append(cs, choice{"Open", "", "m:" + m.id, aqua})
		p := "Pause"
		if m.paused {
			p = "Resume"
		}
		cs = append(cs, choice{"Message the captain", "", "write:" + m.id, blue}, choice{p, "", "pause:" + m.id, orng}, choice{"See it in Comms", "", "comms:" + m.id, purp})
	case "new":
		title = "Start a mission"
		for i, t := range []string{"Search finds old threads", "Restore backups every night", "Snooze from the phone"} {
			cs = append(cs, choice{t, "", "start:" + strconv.Itoa(i), aqua})
		}
		cs = append(cs, choice{"Tell Cody what you want…", "", "start:cody", orng})
	}
	for i := range k.c {
		k.c[i].fg, k.c[i].bg = mix(k.c[i].fg, bgHard, .6), mix(k.c[i].bg, bgHard, .6)
	}
	k.hit(rect{0, 0, v.w, v.h}, "shut")
	w := min(v.w, 48)
	h := len(cs)*4 + 4
	r := rect{(v.w - w) / 2, (v.h - h) / 2, w, h}
	if v.phone() {
		r = rect{0, v.h - h, v.w, h}
	}
	k.box(r, frame, bg1)
	k.hit(r, "none")
	k.bold(r.x+2, r.y+1, cut(title, w-4), brite)
	for i, c := range cs {
		k.btn(rect{r.x + 2, r.y + 3 + i*4, w - 4, 3}, c.label, c.id, c.col, false)
	}
}

func (v *view) click(x, y int) {
	for _, h := range slices.Backward(v.k.hits) {
		if h.has(x, y) {
			v.act(h.id)
			return
		}
	}
	v.square = ""
}

func (v *view) hold(x, y int) bool {
	for _, h := range slices.Backward(v.k.hits) {
		if h.has(x, y) {
			kind, rest, _ := strings.Cut(h.id, ":")
			id, _, _ := strings.Cut(rest, "/")
			if kind == "m" || kind == "s" {
				v.pop = &popup{"menu", id}
				return true
			}
			return false
		}
	}
	return false
}

func (v *view) back() {
	switch {
	case v.pop != nil:
		v.pop = nil
	case v.writing:
		v.writing = false
	case v.open != "":
		v.open = ""
	case v.square != "":
		v.square = ""
	default:
		v.sel = ""
	}
}

func (v *view) scroll(x, y, d int) bool {
	key := v.scrollKey(x, y)
	v.stick = false
	was := v.off[key]
	v.off[key] = max(0, min(v.most[key], was+d))
	return v.off[key] != was
}

func (v *view) scrollKey(x, y int) string {
	if v.open != "" && (v.phone() || x >= v.w-54) {
		return "detail"
	}
	if v.variant == 0 {
		if v.phone() {
			return fmt.Sprint("lane", v.lane)
		}
		for i := range 4 {
			if lr := v.laneRect(i); x < lr.x+lr.w {
				return fmt.Sprint("lane", i)
			}
		}
	}
	return "main"
}

func (v *view) limit(key string, content, room int) int {
	v.most[key] = max(0, content-room)
	v.off[key] = max(0, min(v.off[key], v.most[key]))
	return v.off[key]
}

func (v *view) act(id string) {
	kind, rest, _ := strings.Cut(id, ":")
	if kind != "write" && kind != "none" && kind != "say" {
		v.writing = false
	}
	switch kind {
	case "none":
		return
	case "shut":
		v.pop = nil
		return
	case "nav":
		if rest != "2" {
			v.tell("The rest of holotable isn't in this prototype", nil)
		}
		return
	case "var":
		v.variant, _ = strconv.Atoi(rest)
		v.reset()
	case "proj":
		v.proj, _ = strconv.Atoi(rest)
		v.deck = 0
		v.pos = map[string]*tw{}
	case "lane":
		v.lane, _ = strconv.Atoi(rest)
	case "s", "m":
		mid, _, _ := strings.Cut(rest, "/")
		v.sel, v.open, v.draft = id, mid, ""
		v.stick = false
		v.off["detail"] = 0
	case "ok":
		v.approve([]*step{v.step(rest)}, 0)
	case "opt":
		key, i, _ := strings.Cut(rest, ":")
		n, _ := strconv.Atoi(i)
		v.approve([]*step{v.step(key)}, n)
	case "okall":
		v.approve(v.mine(v.approvable()), 0)
	case "back":
		v.pop = &popup{"back", rest}
		return
	case "why":
		key, why, _ := strings.Cut(rest, ":")
		v.sendBack(v.step(key), why)
	case "words":
		mid, _, _ := strings.Cut(rest, "/")
		v.open, v.writing, v.draft = mid, true, "Send it back: "
	case "write":
		v.open, v.writing = rest, true
	case "say":
		v.send()
	case "pause":
		v.pause(v.mission(rest))
	case "agent":
		v.tell("In holotable this opens "+rest+"'s Rex pane", nil)
	case "comms":
		v.tell("In holotable this opens the project's Comms chat", nil)
	case "menu":
		v.pop = &popup{"menu", rest}
		return
	case "new":
		v.pop = &popup{"new", ""}
		return
	case "start":
		if rest == "cody" {
			v.tell("In holotable this opens Comms, ready to write", nil)
		} else {
			n, _ := strconv.Atoi(rest)
			v.queue = 6 + n
			v.add()
			v.tell("Started "+v.ms[0].title, nil)
		}
	case "undo":
		if v.undo != nil {
			fn := v.undo
			v.undo, v.toast = nil, ""
			fn()
		}
	case "close":
		v.open = ""
	case "sq":
		v.square = id
	case "turn":
		v.square = id
	case "later":
		v.deck++
	case "replay":
		v.replay, v.square = v.now, ""
	}
	v.pop = nil
}

func (v *view) send() {
	m := v.mission(v.open)
	t := strings.TrimSpace(v.draft)
	v.writing, v.draft = false, ""
	if m == nil || t == "" {
		return
	}
	v.stick = true
	if rest, ok := strings.CutPrefix(t, "Send it back: "); ok {
		for _, s := range m.steps {
			if s.st == call {
				v.sendBack(s, rest)
				return
			}
		}
	}
	m.say(v.world, "you", t)
	m.log = append(m.log, say{"captain", "Understood. I'll fold that into the current step and tell you when it's in.", v.clock(), v.now + 24})
}

func (v *view) key(s string) bool {
	if s == "ctrl+c" {
		return true
	}
	if v.writing {
		switch s {
		case "esc":
			v.writing = false
		case "enter":
			v.send()
		case "backspace":
			if r := []rune(v.draft); len(r) > 0 {
				v.draft = string(r[:len(r)-1])
			}
		case "space":
			v.draft += " "
		default:
			if size(s) == 1 {
				v.draft += s
			}
		}
		return false
	}
	var cur *step
	if _, key, _ := strings.Cut(v.sel, ":"); strings.Contains(key, "/") {
		cur = v.step(key)
	}
	if m := v.mission(v.open); m != nil && (cur == nil || cur.st != call) {
		for _, s := range m.steps {
			if s.st == call {
				cur = s
			}
		}
	}
	if v.variant == 2 && v.open == "" {
		if c := v.mine(v.calls()); len(c) > 0 {
			cur = c[v.deck%len(c)]
		}
	}
	switch s {
	case "esc":
		v.back()
	case "up", "k":
		v.go2(0, -1)
	case "down", "j":
		v.go2(0, 1)
	case "left", "h":
		v.go2(-1, 0)
	case "right", "l":
		v.go2(1, 0)
	case "enter":
		if v.sel != "" {
			v.act(v.sel)
		}
	case "a":
		if cur != nil && cur.st == call && len(cur.gate.opts) == 0 {
			v.approve([]*step{cur}, 0)
		}
	case "1", "2", "3":
		if n := int(s[0] - '1'); cur != nil && cur.st == call && n < len(cur.gate.opts) {
			v.approve([]*step{cur}, n)
		}
	case "b":
		if cur != nil && cur.st == call {
			v.pop = &popup{"back", cur.key()}
		}
	case "m":
		if v.open != "" {
			v.writing = true
		}
	case "v":
		v.act(fmt.Sprint("var:", (v.variant+1)%3))
	case "u":
		v.act("undo")
	}
	return false
}

// go2 selects the nearest thing in a direction.
func (v *view) go2(dx, dy int) {
	var from *hit
	var all []hit
	for _, h := range v.k.hits {
		if strings.HasPrefix(h.id, "m:") || strings.HasPrefix(h.id, "s:") {
			all = append(all, h)
			if h.id == v.sel {
				from = &all[len(all)-1]
				c := h
				from = &c
			}
		}
	}
	if from == nil {
		if len(all) > 0 {
			v.sel = all[0].id
		}
		return
	}
	best, score := "", 1<<30
	for _, h := range all {
		if h.id == v.sel {
			continue
		}
		x, y := h.x+h.w/2-from.x-from.w/2, 2*(h.y-from.y)
		along, across := x*dx+y*dy, x*dy+y*dx
		if along <= 0 {
			continue
		}
		if across < 0 {
			across = -across
		}
		if n := along + across*3; n < score {
			best, score = h.id, n
		}
	}
	if best != "" {
		v.sel = best
		if v.open != "" {
			mid, _, _ := strings.Cut(strings.SplitN(best, ":", 2)[1], "/")
			v.open, v.off["detail"] = mid, 0
		}
		return
	}
	if dy != 0 {
		v.scroll(from.x, from.y, dy*4)
	}
}

func (v *view) stepMark(s *step) (string, rgb) {
	switch s.st {
	case done:
		return "✓", green
	case call:
		return "◆", yelw
	case working:
		return "◉", blue
	case checking:
		return "◌", purp
	}
	return "○", faint
}

func (v *view) votes(x, y int, s *step) int {
	for i := range 3 {
		r, c := "·", faint
		if i < len(s.votes) {
			r, c = "✓", green
			if s.votes[i] == 'n' {
				r, c = "✗", red
			}
		}
		v.k.put(x+i, y, r, c)
	}
	return x + 3
}

func (v *view) call(s *step, x, y, w, big int) int {
	k := v.k
	if len(s.gate.opts) > 0 {
		for i, o := range s.gate.opts {
			k.btn(rect{x, y, w, big}, o[0], fmt.Sprintf("opt:%s:%d", s.key(), i), yelw, i == 0)
			y += big
			if big > 1 {
				y++
			}
		}
		return y
	}
	a := w*3/5 - 1
	k.btn(rect{x, y, a, big}, "Approve", "ok:"+s.key(), yelw, true)
	k.btn(rect{x + a + 1, y, w - a - 1, big}, "Send back", "back:"+s.key(), orng, false)
	return y + big
}

// detail is one mission opened: beside the page on a desktop, all of a phone.
func (v *view) detail(r rect) {
	k, m := v.k, v.mission(v.open)
	k.fill(r, bg0)
	if v.phone() {
		k.fill(rect{0, 0, v.w, 3}, bg1)
		k.btn(rect{0, 0, 9, 3}, "‹ Back", "close", aqua, false)
		k.bold(11, 1, cut(m.title, v.w-17), brite)
		k.btn(rect{v.w - 5, 0, 5, 3}, "⋯", "menu:"+m.id, muted, false)
	} else {
		k.bold(r.x+2, r.y, cut(m.title, r.w-10), brite)
		k.put(r.x+r.w-6, r.y, "esc ✕", faint)
		k.hit(rect{r.x + r.w - 7, r.y, 7, 1}, "close")
	}
	top := r.y + 2
	if v.phone() {
		top = 4
	}
	foot := 8
	bar := rect{r.x + 1, r.y + r.h - foot, r.w - 1, foot}
	body := rect{r.x + 1, top, r.w - 1, bar.y - top}
	x, w := r.x+2, r.w-4
	var total int
	k.in(body, func() {
		off := v.off["detail"]
		y := top - off
		at := k.put(x, y, fmt.Sprintf("#%d  %s", m.num, m.project), muted)
		word, col := "working", blue
		switch {
		case m.merged:
			word, col = m.pr+" merged", green
		case m.paused:
			word, col = "paused", orng
		}
		k.bold(at+2, y, word, col)
		y += 2
		for _, l := range wrap(m.goal, w) {
			k.put(x, y, l, text)
			y++
		}
		y++
		for _, s := range m.steps {
			if s.st == call && !m.paused {
				y = v.question(s, x, y, w)
			}
		}
		for i, s := range m.steps {
			mark, mc := v.stepMark(s)
			if i < len(m.steps)-1 {
				h := 1
				if s.st == working || s.st == checking {
					h = 2
				}
				for j := range h {
					k.set(x, y+1+j, '┃', map[bool]rgb{true: m.col, false: bg3}[s.st == done], keep, false)
				}
			}
			k.bold(x, y, mark, mc)
			tc := text
			if s.st == waiting {
				tc = faint
			}
			k.put(x+2, y, s.id, faint)
			k.put(x+6, y, cut(s.title, w-20), tc)
			switch s.st {
			case working, checking:
				k.right(x+w-7, y, s.by.name, s.by.col)
				k.sprite(x+w-6, y, s.by, v.now)
				k.hit(rect{x, y, w, 2}, "agent:"+s.by.name)
				if s.st == checking {
					v.votes(x+6, y+1, s)
					k.put(x+10, y+1, s.phase(), purp)
				} else {
					k.bar(x+6, y+1, 10, s.prog, s.by.col, bg3)
					k.put(x+17, y+1, s.phase(), muted)
				}
				y++
			case done:
				k.right(x+w, y, fmt.Sprintf("+%d −%d", s.add, s.del), green)
			case call:
				k.right(x+w, y, "your call", yelw)
			default:
				if n := s.after(); n != "" {
					k.right(x+w, y, n, faint)
				}
			}
			y += 2
		}
		k.hline(x, y, w, '─', bg3)
		y++
		for _, l := range m.log {
			if l.born > v.now {
				continue
			}
			name, nc := l.who, orng
			if l.who == "you" {
				name, nc = "You", green
			}
			nx := k.bold(x, y, strings.ToUpper(name[:1])+name[1:], nc)
			k.put(nx+2, y, l.at, faint)
			y++
			left := len([]rune(l.text))
			if l.who != "you" && !v.still {
				left = (v.now - l.born) * 3
			}
			for _, t := range wrap(l.text, w) {
				rs := []rune(t)
				for i, c := range rs {
					if i < left {
						// The newest letters fade in.
						k.set(x+i, y, c, mix(bg0, text, math.Min(1, float64(left-i)/14)), keep, false)
					}
				}
				left -= len(rs)
				y++
			}
			y++
		}
		total = y + off - top
	})
	if v.stick {
		v.off["detail"] = total
	}
	v.limit("detail", total, body.h)
	if v.off["detail"] < v.most["detail"] {
		k.put(r.x+r.w-4, body.y+body.h-1, "↓", aqua)
	}
	y := bar.y
	k.fill(rect{r.x + 1, y, r.w - 1, foot}, bg1)
	hint, tc := "Message the captain", faint
	if v.draft != "" || v.writing {
		hint, tc = v.draft, brite
	}
	bw := w
	if v.writing {
		bw -= 9
		k.btn(rect{x + w - 8, y + 1, 8, 3}, "Send", "say", aqua, true)
	}
	k.fill(rect{x, y + 1, bw, 3}, bg2)
	if rs := []rune(hint); len(rs) > bw-3 && v.writing {
		hint = string(rs[len(rs)-bw+3:])
	}
	end := k.put(x+1, y+2, cut(hint, bw-2), tc)
	if v.writing && v.now/8%2 == 0 {
		k.set(end, y+2, ' ', text, aqua, false)
	}
	k.hit(rect{x, y + 1, bw, 3}, "write:"+m.id)
	if !m.merged {
		p := "Pause"
		if m.paused {
			p = "Resume"
		}
		c := w / 3
		k.btn(rect{x, y + 4, c - 1, 3}, p, "pause:"+m.id, orng, false)
		k.btn(rect{x + c, y + 4, c - 1, 3}, "Agent", "agent:"+v.lead(m), blue, false)
		k.btn(rect{x + 2*c, y + 4, w - 2*c, 3}, "Comms", "comms:"+m.id, purp, false)
	}
}

func (v *view) lead(m *mission) string {
	for _, s := range m.steps {
		if s.st == working || s.st == checking {
			return s.by.name
		}
	}
	return "the captain"
}

func (s *step) after() string {
	var out []string
	for _, n := range s.needs {
		if n.st != done {
			out = append(out, n.id)
		}
	}
	if out == nil {
		return ""
	}
	return "after " + strings.Join(out, ", ")
}

func (v *view) question(s *step, x, y, w int) int {
	k := v.k
	big := 3
	q := wrap(s.gate.q, w-4)
	n := big + 1
	if len(s.gate.opts) > 0 {
		n = len(s.gate.opts) * (big + 1)
	}
	h := len(q) + n + 5
	k.box(rect{x, y, w, h}, yelw, bg1)
	k.str(x+2, y, " ◆ Your call on "+s.id+" ", yelw, keep, true)
	yy := y + 2
	for _, l := range q {
		k.bold(x+2, yy, l, brite)
		yy++
	}
	at := v.votes(x+2, yy, s)
	at = k.put(at+1, yy, "verifiers", muted)
	k.put(at+2, yy, fmt.Sprintf("+%d −%d", s.add, s.del), green)
	v.call(s, x+2, yy+2, w-4, big)
	return y + h + 1
}
