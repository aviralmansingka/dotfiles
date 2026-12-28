//go:build js

package main

import (
	"encoding/binary"
	"syscall/js"
)

func main() {
	w := newWorld()
	views := []*view{newView(w, 160, 46), newView(w, 46, 44)}
	fn := func(f func(v *view, a []js.Value) any) js.Func {
		return js.FuncOf(func(_ js.Value, a []js.Value) any { return f(views[a[0].Int()], a[1:]) })
	}
	var buf []byte
	js.Global().Set("missions", js.ValueOf(map[string]any{
		"tick": js.FuncOf(func(js.Value, []js.Value) any { w.tick(); return nil }),
		"draw": fn(func(v *view, a []js.Value) any {
			k := v.render()
			if n := len(k.c) * 12; len(buf) < n {
				buf = make([]byte, n)
			}
			for i, c := range k.c {
				fg := c.fg
				if c.bold {
					fg |= 1 << 24
				}
				binary.LittleEndian.PutUint32(buf[i*12:], uint32(c.r))
				binary.LittleEndian.PutUint32(buf[i*12+4:], fg)
				binary.LittleEndian.PutUint32(buf[i*12+8:], c.bg)
			}
			js.CopyBytesToJS(a[0], buf[:len(k.c)*12])
			return nil
		}),
		"size":    fn(func(v *view, a []js.Value) any { v.w, v.h = a[0].Int(), a[1].Int(); return nil }),
		"click":   fn(func(v *view, a []js.Value) any { v.click(a[0].Int(), a[1].Int()); return nil }),
		"hold":    fn(func(v *view, a []js.Value) any { return v.hold(a[0].Int(), a[1].Int()) }),
		"scroll":  fn(func(v *view, a []js.Value) any { return v.scroll(a[0].Int(), a[1].Int(), a[2].Int()) }),
		"key":     fn(func(v *view, a []js.Value) any { v.key(a[0].String()); return nil }),
		"back":    fn(func(v *view, a []js.Value) any { v.back(); return nil }),
		"act":     fn(func(v *view, a []js.Value) any { v.act(a[0].String()); return nil }),
		"writing": fn(func(v *view, a []js.Value) any { return v.writing }),
		"draft":   fn(func(v *view, a []js.Value) any { return v.draft }),
		"type":    fn(func(v *view, a []js.Value) any { v.draft = a[0].String(); return nil }),
		"still":   js.FuncOf(func(js.Value, []js.Value) any { w.still = true; return nil }),
	}))
	js.Global().Call("missionsReady")
	select {}
}
