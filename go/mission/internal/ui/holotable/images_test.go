package holotable

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"

	"mission.local/prototype/internal/ports/bus"
)

func sunset(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{uint8(0x45 + x*0xa0/w), uint8(0x85 + y*0x50/h), uint8(0x94 - x*0x60/w), 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func rawOf(cmd tea.Cmd) []string {
	if cmd == nil {
		return nil
	}
	switch v := cmd().(type) {
	case tea.RawMsg:
		return []string{fmt.Sprint(v.Msg)}
	case tea.BatchMsg:
		var out []string
		for _, c := range v {
			out = append(out, rawOf(c)...)
		}
		return out
	}
	return nil
}

func TestGraphicsDetection(t *testing.T) {
	for _, c := range []struct {
		env       []string
		outer     string
		proto     gfxProto
		tmux      bool
		truecolor bool
	}{
		{nil, "", protoNone, false, true},
		{[]string{"TERM", "linux"}, "", protoNone, false, false},
		{[]string{"TERM", "xterm-16color", "COLORTERM", "truecolor"}, "", protoNone, false, true},
		{[]string{"KITTY_WINDOW_ID", "3"}, "", protoKitty, false, true},
		{[]string{"TERM", "xterm-kitty"}, "", protoKitty, false, true},
		{[]string{"TERM", "xterm-ghostty"}, "", protoKitty, false, true},
		{[]string{"TERM_PROGRAM", "ghostty"}, "", protoKitty, false, true},
		{[]string{"TERM", "tmux-256color", "TMUX", "/tmp/t,1,0"}, "xterm-ghostty", protoKitty, true, true},
		{[]string{"TERM", "tmux-256color", "TMUX", "/tmp/t,1,0"}, "xterm-kitty", protoKitty, true, true},
		{[]string{"TERM", "tmux-256color", "TMUX", "/tmp/t,1,0"}, "xterm-256color", protoNone, false, true},
		{[]string{"TERM_PROGRAM", "iTerm.app"}, "", protoITerm, false, true},
		{[]string{"TERM_PROGRAM", "iTerm.app", "TMUX", "/tmp/t,1,0"}, "xterm-256color", protoNone, false, true},
		{[]string{"TMUX", "/tmp/t,1,0", GraphicsEnv, "kitty"}, "xterm-256color", protoKitty, true, true},
		{[]string{"KITTY_WINDOW_ID", "3", GraphicsEnv, "halfblock"}, "", protoNone, false, true},
		{[]string{"KITTY_WINDOW_ID", "3", GraphicsEnv, "off"}, "", protoNone, false, false},
	} {
		g := detectGraphics(env(c.env...), func() string { return c.outer })
		if g.proto != c.proto || g.tmux != c.tmux || g.truecolor != c.truecolor {
			t.Errorf("%v outer %q: %+v, want proto %d tmux %v truecolor %v", c.env, c.outer, g, c.proto, c.tmux, c.truecolor)
		}
	}
}

func TestKittyPlaceholderEncoding(t *testing.T) {
	if len(kittyDiacritics) != 297 || kittyDiacritics[0] != 0x0305 || kittyDiacritics[296] != 0x1D244 {
		t.Fatalf("the diacritics table has %d entries", len(kittyDiacritics))
	}
	rows := placeholderRows(0x123456, 3, 2)
	want := []string{
		"\x1b[38;2;18;52;86m\U0010EEEE\u0305\u0305\U0010EEEE\u0305\u030D\U0010EEEE\u0305\u030E\x1b[39m",
		"\x1b[38;2;18;52;86m\U0010EEEE\u030D\u0305\U0010EEEE\u030D\u030D\U0010EEEE\u030D\u030E\x1b[39m",
	}
	if len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] {
		t.Fatalf("placeholders = %q", rows)
	}
	for _, r := range rows {
		if a, u := ansi.StringWidth(r), uniseg.StringWidth(ansi.Strip(r)); a != 3 || u != 3 {
			t.Fatalf("a row of 3 placeholders is %d columns to holotable and %d to uniseg", a, u)
		}
	}
	a, b := kittyID("sha", 51, 16), kittyID("sha", 40, 12)
	if a == 0 || a > 0xffffff || a == b || a != kittyID("sha", 51, 16) {
		t.Fatalf("ids %x %x", a, b)
	}
}

func TestKittyTransmitAndTmuxPassthrough(t *testing.T) {
	img, _ := decodeImage(sunset(4, 4))
	plain := kittyTransmit(7, img, 4, 2, false)
	if !strings.HasPrefix(plain, "\x1b_Ga=T,U=1,i=7,f=100,c=4,r=2,q=2,m=0;") || !strings.HasSuffix(plain, "\x1b\\") || strings.Count(plain, "\x1b_G") != 1 {
		t.Fatalf("transmit = %q", plain)
	}
	wrapped := kittyTransmit(7, img, 4, 2, true)
	if wrapped != "\x1bPtmux;"+strings.ReplaceAll(plain, "\x1b", "\x1b\x1b")+"\x1b\\" {
		t.Fatalf("tmux passthrough = %q", wrapped)
	}
	noise := image.NewRGBA(image.Rect(0, 0, 64, 64))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range noise.Pix {
		noise.Pix[i] = byte(rng.Uint32())
	}
	big := kittyTransmit(9, noise, 10, 10, true)
	if n := strings.Count(big, "\x1bPtmux;"); n < 3 || n != strings.Count(big, "\x1b\x1b_G") {
		t.Fatalf("a large image is not sent as separately wrapped 4096-byte chunks: %d", n)
	}
	if !strings.Contains(big, "m=1;") || !strings.Contains(big, "\x1b\x1b_Gm=0;") {
		t.Fatal("the chunks do not carry m=1 then m=0")
	}
	if got := kittyDeleteImage(9, true); got != "\x1bPtmux;\x1b\x1b_Ga=d,d=I,i=9,q=2\x1b\x1b\\\x1b\\" {
		t.Fatalf("delete = %q", got)
	}
}

func TestInlineImageSizing(t *testing.T) {
	for _, c := range []struct {
		name             string
		px               image.Point
		maxCols, maxRows int
		cols, rows       int
	}{
		{"sunset on a desktop", image.Pt(480, 300), 80, 16, 51, 16},
		{"sunset on a phone", image.Pt(480, 300), 38, 16, 38, 12},
		{"a tiny icon stops at 2x", image.Pt(16, 16), 80, 16, 4, 2},
		{"tall", image.Pt(100, 1000), 80, 16, 3, 16},
		{"wide", image.Pt(2000, 100), 40, 16, 40, 1},
		{"a grid tile", image.Pt(480, 300), 26, 10, 26, 8},
		{"empty", image.Pt(0, 0), 80, 16, 0, 0},
	} {
		if cols, rows := inlineCells(c.px, c.maxCols, c.maxRows); cols != c.cols || rows != c.rows {
			t.Errorf("%s: %dx%d, want %dx%d", c.name, cols, rows, c.cols, c.rows)
		}
	}
	for _, c := range [][4]int{{1, 80, 1, 80}, {2, 80, 2, 39}, {4, 80, 4, 18}, {4, 50, 2, 24}, {3, 30, 1, 30}} {
		if per, w := tileLayout(c[0], c[1]); per != c[2] || w != c[3] {
			t.Errorf("tileLayout(%d, %d) = %d, %d", c[0], c[1], per, w)
		}
	}
}

func pictureCells(m *Model) int {
	frame := strings.Join(plain(m), "\n")
	return strings.Count(frame, "▀") + strings.Count(frame, string(kittyPlaceholder))
}

func TestInlineImagePreviews(t *testing.T) {
	data := sunset(480, 300)
	for _, c := range []struct {
		size  [2]int
		cells int
	}{{[2]int{120, 40}, 51 * 16}, {[2]int{50, 34}, 42 * 13}} {
		s := tempStore(t)
		post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "golden hour", Attachments: []bus.AttachmentInput{{Name: "sunset.png", Data: data}}})
		m := open(t, s, DemoUser, c.size[0], c.size[1])
		frame := assertFrame(t, m, c.size[0], c.size[1])
		text := strings.Join(plain(m), "\n")
		if !strings.Contains(text, "sunset.png · "+sizeText(int64(len(data)))) || strings.Contains(text, "📎 sunset.png") {
			t.Fatalf("%v: want a caption and no chip:\n%s", c.size, text)
		}
		if n := pictureCells(m); n != c.cells {
			t.Fatalf("%v: %d half blocks, want %d:\n%s", c.size, n, c.cells, text)
		}
		assertGlyphs(t, fmt.Sprint(c.size), frame)
		selectText(t, m, "golden hour")
		press(m, " z")
		if pictureCells(m) != 0 || !strings.Contains(strings.Join(plain(m), "\n"), "sunset.png · ") {
			t.Fatalf("%v: space z does not collapse the preview to its caption", c.size)
		}
		press(m, " z")
		x, y := cellOf(t, m, "▀")
		clickAt(m, x+2, y+2)
		if m.viewer == nil || m.viewer.file.Name != "sunset.png" || !strings.Contains(strings.Join(plain(m), "\n"), "480×300") {
			t.Fatalf("%v: a click on the preview does not view it", c.size)
		}
		press(m, "esc")
	}
}

func TestImageGridAndFallbacks(t *testing.T) {
	s := tempStore(t)
	files := []bus.AttachmentInput{{Name: "a.png", Data: sunset(480, 300)}, {Name: "b.png", Data: sunset(300, 480)}, {Name: "c.png", Data: sunset(64, 64)}}
	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "three shots", Attachments: files})
	m := open(t, s, DemoUser, 120, 40)
	assertFrame(t, m, 120, 40)
	grid := -1
	for i, row := range plain(m) {
		if strings.Contains(row, "a.png · ") && strings.Contains(row, "b.png · ") && strings.Contains(row, "c.png · ") {
			grid = i
		}
	}
	if grid < 0 || pictureCells(m) == 0 {
		t.Fatalf("three images are not one row of tiles:\n%s", strings.Join(plain(m), "\n"))
	}
	row := plain(m)[grid+2]
	bx := strings.Index(row, "▀")
	for _, want := range []string{"a.png", "b.png", "c.png"} {
		x, y := cellOf(t, m, want+" · ")
		clickAt(m, x, y+2)
		if m.viewer == nil || m.viewer.file.Name != want {
			t.Fatalf("a click under %s views %v (row %q, first block at %d)", want, m.viewer, row, bx)
		}
		press(m, "esc")
	}

	m = open(t, s, DemoUser, 120, 40, WithGraphics(env("TERM", "linux"), nil))
	if text := strings.Join(plain(m), "\n"); pictureCells(m) != 0 || !strings.Contains(text, "a.png · ") || strings.Contains(text, "📎 a.png") {
		t.Fatalf("without truecolor the previews are captions only:\n%s", text)
	}

	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "broken", Attachments: []bus.AttachmentInput{{Name: "broken.png", Data: []byte("not a png")}}})
	m = open(t, s, DemoUser, 120, 40)
	if !strings.Contains(strings.Join(plain(m), "\n"), "📎 broken.png") {
		t.Fatal("an image that does not decode keeps its chip")
	}
}

func TestKittyPreviewsTransmitOnceAndCleanUp(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "golden hour", Attachments: []bus.AttachmentInput{{Name: "sunset.png", Data: sunset(480, 300)}}})
	for _, tmux := range []bool{false, true} {
		e := env("KITTY_WINDOW_ID", "1")
		if tmux {
			e = env("TMUX", "/tmp/t,1,0", "TERM", "tmux-256color")
		}
		m := open(t, s, DemoUser, 120, 40, WithGraphics(e, func() string { return "xterm-ghostty" }))
		frame := assertFrame(t, m, 120, 40)
		if n := pictureCells(m); n != 51*16 || strings.Contains(strings.Join(frame, ""), "▀") {
			t.Fatalf("tmux %v: %d placeholders, want 51x16 and no half blocks", tmux, n)
		}
		if len(m.rich.kittySent) != 1 || m.rich.kittyWant != nil {
			t.Fatalf("tmux %v: sent %v, pending %v", tmux, m.rich.kittySent, m.rich.kittyWant)
		}
		press(m, "k", "j", "G")
		if len(m.rich.kittySent) != 1 {
			t.Fatalf("tmux %v: moving around transmits again: %v", tmux, m.rich.kittySent)
		}
		var id uint32
		for k := range m.rich.kittySent {
			id = k
		}
		m.rich.kittySent, m.rendered = nil, nil
		m.sync()
		raw := strings.Join(rawOf(m.kittyFlush()), "")
		head := fmt.Sprintf("\x1b_Ga=T,U=1,i=%d,f=100,c=51,r=16,q=2", id)
		if tmux {
			head = "\x1bPtmux;\x1b" + head
		}
		if !strings.HasPrefix(raw, head) {
			t.Fatalf("tmux %v: transmission %.80q", tmux, raw)
		}
		if got := m.KittyCleanup(); got != kittyDeleteImage(id, tmux) {
			t.Fatalf("tmux %v: cleanup %q", tmux, got)
		}
		press(m, " v")
		if m.viewer == nil || pictureCells(m) == 0 || len(m.rich.kittySent) != 2 {
			t.Fatalf("tmux %v: the viewer does not show the image as placeholders", tmux)
		}
		press(m, "esc")
	}
}

func TestImageLinksPreviewFromTheBus(t *testing.T) {
	s := tempStore(t)
	data := sunset(320, 200)
	sha, err := s.(bus.Blobs).SaveBlob(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	const link = "https://img.example/cat.png"
	f := &fakeUnfurler{calls: map[string]int{}, cards: map[string]bus.Unfurl{link: {URL: link, Kind: bus.UnfurlImage, Title: "cat.png", Site: "img.example",
		Fields: []bus.UnfurlField{{Key: "sha256", Value: sha}, {Key: "size", Value: fmt.Sprint(len(data))}, {Key: "type", Value: "image/png"}}}}}
	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "look " + link})
	m := open(t, s, DemoUser, 120, 40, WithUnfurler(f))
	text := strings.Join(plain(m), "\n")
	if !strings.Contains(text, "cat.png · "+sizeText(int64(len(data)))) || pictureCells(m) == 0 || strings.Contains(text, "┃") {
		t.Fatalf("an image link previews as an image, not a card:\n%s", text)
	}
	press(m, " v", "esc")
	if m.viewer != nil {
		t.Fatal("space v views attachments only; the link has none")
	}
	x, y := cellOf(t, m, "▀")
	clickAt(m, x, y)
	if m.viewer == nil || m.viewer.file.SHA256 != sha || !strings.Contains(strings.Join(plain(m), "\n"), "320×200") {
		t.Fatal("a click on a linked image does not view it")
	}
	press(m, "esc", " x")
	if pictureCells(m) != 0 {
		t.Fatal("x does not remove an image link's preview")
	}
}

func TestITermViewerPlacesTheImage(t *testing.T) {
	s := tempStore(t)
	post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "pic", Attachments: []bus.AttachmentInput{{Name: "sunset.png", Data: sunset(480, 300)}}})
	m := open(t, s, DemoUser, 100, 24, WithGraphics(env("TERM_PROGRAM", "iTerm.app"), nil))
	if pictureCells(m) == 0 {
		t.Fatal("iTerm2 gets half-block previews in the list")
	}
	press(m, " v")
	if m.viewer == nil || m.viewer.placed != "1,2,67,21" {
		t.Fatalf("placed %q", m.viewer.placed)
	}
	m.viewer.placed = ""
	seq := strings.Join(rawOf(m.placement()), "")
	if !strings.HasPrefix(seq, "\x1b7\x1b[2;3H\x1b]1337;File=inline=1;width=67;height=21;preserveAspectRatio=1:") || !strings.HasSuffix(seq, "\a\x1b8") {
		t.Fatalf("placement %.90q", seq)
	}
	if rawOf(m.placement()) != nil || strings.Contains(strings.Join(plain(m)[1:22], ""), "▀") {
		t.Fatal("the placement repeats, or half blocks sit under it")
	}
}

func TestEnterViewsTheSelectedPreview(t *testing.T) {
	data := sunset(480, 300)
	for _, size := range [][2]int{{120, 40}, {50, 34}} {
		s := tempStore(t)
		post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "golden hour", Attachments: []bus.AttachmentInput{{Name: "sunset.png", Data: data}}})
		m := open(t, s, DemoUser, size[0], size[1])
		selectText(t, m, "golden hour")
		press(m, "enter")
		if m.viewer == nil || m.viewer.file.Name != "sunset.png" {
			t.Fatalf("%v: enter on a message with a preview does not view it (thread open %v)", size, m.threadOpen)
		}
		press(m, "esc")
		if m.viewer != nil {
			t.Fatalf("%v: q did not close the viewer", size)
		}
		press(m, " z", "enter")
		if m.viewer != nil || !m.threadOpen {
			t.Fatalf("%v: with the preview collapsed, enter does not open the thread", size)
		}
		press(m, " z")
		m.focus = PaneThread
		press(m, "enter")
		if m.viewer == nil || m.viewer.file.Name != "sunset.png" {
			t.Fatalf("%v: enter in the thread does not view the root's preview", size)
		}
		press(m, "esc")
	}

	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "golden hour", Attachments: []bus.AttachmentInput{{Name: "sunset.png", Data: data}}})
	post(t, s, bus.PostInput{Re: root.ID, Author: DemoUser, Text: "nice"})
	m := open(t, s, DemoUser, 120, 40)
	selectText(t, m, "golden hour")
	press(m, "enter")
	if m.viewer != nil || !m.threadOpen {
		t.Fatal("enter on a thread root with a preview does not open its thread")
	}
	press(m, "enter")
	if m.viewer == nil || m.viewer.file.Name != "sunset.png" {
		t.Fatal("enter on the root in its thread does not view its preview")
	}
}

func TestPhoneTapViewsThePinnedRootsPreview(t *testing.T) {
	s := tempStore(t)
	root := post(t, s, bus.PostInput{Channel: "general", Author: DemoUser, Text: "golden hour", Attachments: []bus.AttachmentInput{{Name: "sunset.png", Data: sunset(480, 300)}}})
	post(t, s, bus.PostInput{Re: root.ID, Author: DemoUser, Text: "nice"})
	m := open(t, s, DemoUser, 50, 34)
	x, y := cellOf(t, m, "golden")
	touch(t, m, tapSteps(x, y)...)
	if !m.threadOpen || !m.sheet() || m.viewer != nil {
		t.Fatalf("a tap on the text did not open the thread sheet: open %v, viewer %v", m.threadOpen, m.viewer != nil)
	}
	x, y = cellOf(t, m, "▀")
	touch(t, m, tapSteps(x+6, y+2)...)
	if m.viewer == nil || m.viewer.file.Name != "sunset.png" {
		t.Fatal("a tap on the pinned root's preview does not view it")
	}
}
