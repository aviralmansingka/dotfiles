// PROTOTYPE, throwaway: three directions for the Missions view. Sample data in
// memory; nothing here talks to the bus.
package main

import (
	"fmt"
	"math"
	"strings"
)

type rgb = uint32

const (
	bgHard rgb = 0x1d2021
	bg0    rgb = 0x282828
	bg1    rgb = 0x32302f
	bg2    rgb = 0x3c3836
	bg3    rgb = 0x504945
	frame  rgb = 0x5a524c
	text   rgb = 0xe2cca9
	brite  rgb = 0xf2e5bc
	faint  rgb = 0x928374
	muted  rgb = 0xa89984
	red    rgb = 0xf2594b
	orng   rgb = 0xf28534
	yelw   rgb = 0xe9b143
	green  rgb = 0xb0b846
	aqua   rgb = 0x8bba7f
	blue   rgb = 0x80aa9e
	purp   rgb = 0xd3869b
	keep   rgb = 0xffffffff
)

func mix(a, b rgb, t float64) rgb {
	var out rgb
	for s := 0; s < 24; s += 8 {
		x, y := float64(a>>s&255), float64(b>>s&255)
		out |= rgb(x+(y-x)*t) << s
	}
	return out
}

type cell struct {
	r      rune
	fg, bg rgb
	bold   bool
}
type rect struct{ x, y, w, h int }

func (r rect) has(x, y int) bool { return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h }

func (r rect) and(o rect) rect {
	x, y := max(r.x, o.x), max(r.y, o.y)
	return rect{x, y, max(0, min(r.x+r.w, o.x+o.w)-x), max(0, min(r.y+r.h, o.y+o.h)-y)}
}

type hit struct {
	rect
	id string
}

type canvas struct {
	w, h int
	c    []cell
	clip rect
	hits []hit
}

func newCanvas(w, h int) *canvas {
	k := &canvas{w: w, h: h, c: make([]cell, w*h), clip: rect{0, 0, w, h}}
	for i := range k.c {
		k.c[i] = cell{' ', text, bg0, false}
	}
	return k
}

func (k *canvas) set(x, y int, r rune, fg, bg rgb, bold bool) {
	if !k.clip.has(x, y) || !(rect{0, 0, k.w, k.h}).has(x, y) {
		return
	}
	c := &k.c[y*k.w+x]
	if bg == keep {
		bg = c.bg
	}
	*c = cell{r, fg, bg, bold}
}

func (k *canvas) put(x, y int, s string, fg rgb) int { return k.str(x, y, s, fg, keep, false) }
func (k *canvas) bold(x, y int, s string, fg rgb) int {
	return k.str(x, y, s, fg, keep, true)
}
func (k *canvas) str(x, y int, s string, fg, bg rgb, bold bool) int {
	for _, r := range s {
		k.set(x, y, r, fg, bg, bold)
		x++
	}
	return x
}
func (k *canvas) right(x, y int, s string, fg rgb) { k.put(x-size(s), y, s, fg) }

func (k *canvas) fill(r rect, bg rgb) {
	for y := r.y; y < r.y+r.h; y++ {
		for x := r.x; x < r.x+r.w; x++ {
			k.set(x, y, ' ', text, bg, false)
		}
	}
}

func (k *canvas) hline(x, y, w int, r rune, fg rgb) {
	for i := range w {
		k.set(x+i, y, r, fg, keep, false)
	}
}
func (k *canvas) vline(x, y, h int, fg rgb) {
	for i := range h {
		k.set(x, y+i, '│', fg, keep, false)
	}
}

func (k *canvas) box(r rect, fg, bg rgb) {
	k.fill(r, bg)
	k.hline(r.x+1, r.y, r.w-2, '─', fg)
	k.hline(r.x+1, r.y+r.h-1, r.w-2, '─', fg)
	k.vline(r.x, r.y+1, r.h-2, fg)
	k.vline(r.x+r.w-1, r.y+1, r.h-2, fg)
	for _, c := range []struct {
		x, y int
		r    rune
	}{{r.x, r.y, '╭'}, {r.x + r.w - 1, r.y, '╮'}, {r.x, r.y + r.h - 1, '╰'}, {r.x + r.w - 1, r.y + r.h - 1, '╯'}} {
		k.set(c.x, c.y, c.r, fg, keep, false)
	}
}

func (k *canvas) hit(r rect, id string) {
	if r = r.and(k.clip); r.w > 0 && r.h > 0 && id != "" {
		k.hits = append(k.hits, hit{r, id})
	}
}

func (k *canvas) in(r rect, fn func()) {
	was := k.clip
	k.clip = was.and(r)
	fn()
	k.clip = was
}

func (k *canvas) btn(r rect, label, id string, col rgb, solid bool) {
	bg, fg := mix(bg1, col, .22), col
	if solid {
		bg, fg = col, bgHard
	}
	k.fill(r, bg)
	label = cut(label, r.w)
	k.str(r.x+(r.w-size(label))/2, r.y+(r.h-1)/2, label, fg, keep, true)
	k.hit(r, id)
}

func size(s string) int { return len([]rune(s)) }

func cut(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	if w < 1 {
		return ""
	}
	return strings.TrimRight(string(r[:w-1]), " ") + "…"
}

func wrap(s string, w int) (out []string) {
	line := ""
	for _, f := range strings.Fields(s) {
		if line != "" && size(line)+1+size(f) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += f
	}
	return append(out, line)
}

// shapes are 5×4 pixels, two pixels to a cell.
var shapes = [][4]string{
	{".###.", "#o#o#", "#####", "#...#"},
	{"#####", "#o#o#", "#####", ".#.#."},
	{"..#..", "#####", "#o#o#", "#.#.#"},
	{"#.#.#", "#####", "#o#o#", ".###."},
	{".#.#.", "#o#o#", "#####", ".#.#."},
	{"###..", "#o#o#", "#####", "##.##"},
}

func (k *canvas) sprite(x, y int, a *agent, now int) {
	sh := shapes[a.shape]
	shut := a.step == nil && now-a.freed > 60 || (now+a.shape*17)%70 < 3
	at := func(px, py int) (rgb, bool) {
		if (now/5+a.shape)%2 == 0 && py == 3 && a.step != nil {
			px = 4 - px
			if sh[3][px] == '#' && px%4 == 0 {
				return 0, false
			}
		}
		switch sh[py][px] {
		case '#':
			return a.col, true
		case 'o':
			if shut {
				return mix(a.col, bgHard, .35), true
			}
			return bgHard, true
		}
		return 0, false
	}
	for cy := range 2 {
		for cx := range 5 {
			u, uo := at(cx, cy*2)
			d, do := at(cx, cy*2+1)
			switch {
			case uo && do:
				k.set(x+cx, y+cy, '▀', u, d, false)
			case uo:
				k.set(x+cx, y+cy, '▀', u, keep, false)
			case do:
				k.set(x+cx, y+cy, '▄', d, keep, false)
			}
		}
	}
	if a.step == nil && now-a.freed > 60 {
		k.put(x+5, y-now/12%2, "z", faint)
	}
}

func (k *canvas) bar(x, y, w int, t float64, col, back rgb) {
	n := int(math.Round(t * float64(w)))
	for i := range w {
		c := back
		if i < n {
			c = col
		}
		k.set(x+i, y, '━', c, keep, false)
	}
}

// trend draws a line in braille dots, two rows high.
func (k *canvas) trend(x, y, w int, vs []float64, col rgb) {
	if len(vs) < 2 {
		return
	}
	lo, hi := vs[0], vs[0]
	for _, v := range vs {
		lo, hi = min(lo, v), max(hi, v)
	}
	dots := make([]rune, w*2)
	bits := [4][2]rune{{1, 8}, {2, 16}, {4, 32}, {64, 128}}
	last := -1
	for i := range w * 2 {
		f := float64(i) / float64(w*2-1) * float64(len(vs)-1)
		j := min(int(f), len(vs)-2)
		v := vs[j] + (vs[j+1]-vs[j])*(f-float64(j))
		at := 7
		if hi > lo {
			at = 7 - int(math.Round((v-lo)/(hi-lo)*7))
		}
		a, b := at, at
		if last >= 0 {
			a, b = min(at, last), max(at, last)
		}
		for p := a; p <= b; p++ {
			dots[p/4*w+i/2] |= bits[p%4][i%2]
		}
		last = at
	}
	for i, d := range dots {
		if d != 0 {
			k.set(x+i%w, y+i/w, 0x2800+d, col, keep, false)
		}
	}
}

// bars draws columns h rows high; a column can stack two colours.
func (k *canvas) bars(x, y, h, step int, vs [][2]float64, a, b rgb) {
	top := 1.0
	for _, v := range vs {
		top = max(top, v[0]+v[1])
	}
	eighth := []rune(" ▁▂▃▄▅▆▇█")
	for i, v := range vs {
		lo, hi := v[0]/top*float64(h), (v[0]+v[1])/top*float64(h)
		for r := range h {
			f := float64(r)
			if hi <= f {
				break
			}
			col := a
			if lo <= f+.5 {
				col = b
			}
			n := int(math.Round(min(1, hi-f) * 8))
			for s := range max(1, step-1) {
				k.set(x+i*step+s, y+h-1-r, eighth[n], col, keep, false)
			}
		}
	}
}

func (k *canvas) ansi() string {
	var sb strings.Builder
	for y := range k.h {
		if y > 0 {
			sb.WriteByte('\n')
		}
		var p cell
		for x := range k.w {
			c := k.c[y*k.w+x]
			if x == 0 || c.fg != p.fg || c.bg != p.bg || c.bold != p.bold {
				w := "22"
				if c.bold {
					w = "1"
				}
				fmt.Fprintf(&sb, "\x1b[%s;38;2;%d;%d;%d;48;2;%d;%d;%dm", w, c.fg>>16&255, c.fg>>8&255, c.fg&255, c.bg>>16&255, c.bg>>8&255, c.bg&255)
			}
			sb.WriteRune(c.r)
			p = c
		}
		sb.WriteString("\x1b[m")
	}
	return sb.String()
}
