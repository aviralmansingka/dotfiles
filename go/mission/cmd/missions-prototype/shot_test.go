package main

import (
	"fmt"
	"math/rand"
	"os"
	"testing"
)

func TestShots(t *testing.T) {
	dir := os.Getenv("SHOTS")
	for vi := range 3 {
		for _, sz := range [][2]int{{160, 46}, {46, 44}} {
			v := newView(newWorld(), sz[0], sz[1])
			v.variant = vi
			save := func(n string) {
				if dir != "" {
					os.WriteFile(fmt.Sprintf("%s/%c-%d-%s.ansi", dir, 'a'+vi, sz[0], n), []byte(v.render().ansi()), 0o644)
				}
			}
			for range 5 {
				v.tick()
				v.render()
			}
			save("1")
			for range 330 {
				v.tick()
				v.render()
			}
			save("2")
			if cs := v.calls(); len(cs) > 0 {
				v.act("s:" + cs[0].key())
				v.render()
				save("3")
			}
		}
	}
}

// TestTaps presses anything on screen, at random, for a long time.
func TestTaps(t *testing.T) {
	for seed := range int64(6) {
		r := rand.New(rand.NewSource(seed))
		sz := [][2]int{{160, 46}, {46, 44}, {120, 30}}[seed%3]
		v := newView(newWorld(), sz[0], sz[1])
		for range 6000 {
			v.tick()
			k := v.render()
			switch r.Intn(6) {
			case 0:
				v.click(r.Intn(v.w), r.Intn(v.h))
			case 1:
				if len(k.hits) > 0 {
					v.act(k.hits[r.Intn(len(k.hits))].id)
				}
			case 2:
				v.key([]string{"j", "k", "h", "l", "enter", "a", "b", "m", "v", "u", "esc", "1", "2"}[r.Intn(13)])
			case 3:
				v.scroll(r.Intn(v.w), r.Intn(v.h), r.Intn(9)-4)
			case 4:
				v.hold(r.Intn(v.w), r.Intn(v.h))
			}
		}
	}
}
