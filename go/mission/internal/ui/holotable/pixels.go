package holotable

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

const GraphicsEnv = "MISSION_HOLOTABLE_GRAPHICS"

type gfxProto int

const (
	protoNone gfxProto = iota
	protoKitty
	protoITerm
)

type graphics struct {
	proto     gfxProto
	truecolor bool
	powerline bool
	tmux      bool
}

func kittyTerm(term string) bool {
	return strings.Contains(term, "kitty") || strings.Contains(term, "ghostty")
}

func detectGraphics(getenv func(string) string, outerTerm func() string) graphics {
	term, prog := getenv("TERM"), getenv("TERM_PROGRAM")
	g := graphics{truecolor: true}
	switch {
	case term == "dumb" || term == "linux" || term == "vt100" || strings.Contains(term, "16color") || strings.Contains(term, "8color"):
		g.truecolor = getenv("COLORTERM") == "truecolor" || getenv("COLORTERM") == "24bit"
	}
	inTmux := getenv("TMUX") != ""
	g.powerline = !inTmux && (term == "xterm-rex" || term == "xterm-ghostty" || prog == "rex" || prog == "ghostty")
	outer := term
	if inTmux && outerTerm != nil {
		outer = outerTerm()
	}
	switch {
	case getenv("KITTY_WINDOW_ID") != "" || kittyTerm(outer) || prog == "ghostty":
		g.proto, g.tmux = protoKitty, inTmux
	case !inTmux && (prog == "iTerm.app" || prog == "WezTerm"):
		g.proto = protoITerm
	}
	switch getenv(GraphicsEnv) {
	case "off":
		return graphics{}
	case "halfblock":
		g.proto, g.tmux, g.truecolor = protoNone, false, true
	case "kitty":
		g.proto, g.tmux = protoKitty, inTmux
	case "iterm":
		g.proto, g.tmux = protoITerm, false
	}
	if g.proto != protoNone {
		g.truecolor = true
	}
	return g
}

func tmuxClientTerm() string {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p", "#{client_termname}").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func isImage(name, ctype string) bool {
	switch ctype {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return imageExts[strings.ToLower(filepath.Ext(name))]
}

const thumbMaxPx = 640

func decodeImage(data []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func decodeFile(path string) (image.Image, image.Point, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, image.Point{}, err
	}
	img, err := decodeImage(data)
	if err != nil {
		return nil, image.Point{}, err
	}
	return shrink(img, thumbMaxPx), img.Bounds().Size(), nil
}

func shrink(img image.Image, most int) image.Image {
	b := img.Bounds()
	if b.Dx() <= most && b.Dy() <= most {
		return img
	}
	w, h := most, b.Dy()*most/max(1, b.Dx())
	if b.Dy() > b.Dx() {
		w, h = b.Dx()*most/max(1, b.Dy()), most
	}
	return scale(img, max(1, w), max(1, h))
}

func scale(img image.Image, w, h int) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := b.Min.Y+y*b.Dy()/h, b.Min.Y+max((y+1)*b.Dy()/h, y*b.Dy()/h+1)
		for x := range w {
			x0, x1 := b.Min.X+x*b.Dx()/w, b.Min.X+max((x+1)*b.Dx()/w, x*b.Dx()/w+1)
			var r, g, bl, a, n uint64
			for yy := y0; yy < y1; yy++ {
				for xx := x0; xx < x1; xx++ {
					cr, cg, cb, ca := img.At(xx, yy).RGBA()
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			out.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), uint8(a / n >> 8)})
		}
	}
	return out
}

func fitCells(img image.Image, cols, rows int) (int, int) {
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 || cols < 1 || rows < 1 {
		return 0, 0
	}
	w := cols
	h := (b.Dy()*w/b.Dx() + 1) / 2
	if h > rows {
		h = rows
		w = max(1, b.Dx()*h*2/b.Dy())
	}
	return min(w, cols), max(1, h)
}

func halfBlocks(img image.Image, cols, rows int, bg color.Color) []string {
	w, h := fitCells(img, cols, rows)
	if w == 0 {
		return nil
	}
	px := scale(img, w, h*2)
	out := make([]string, h)
	for y := range h {
		var b strings.Builder
		for x := range w {
			top, bot := over(px.RGBAAt(x, 2*y), bg), over(px.RGBAAt(x, 2*y+1), bg)
			fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", top.R, top.G, top.B, bot.R, bot.G, bot.B)
		}
		b.WriteString("\x1b[m")
		out[y] = b.String()
	}
	return out
}

func over(c color.RGBA, bg color.Color) color.RGBA {
	if c.A == 0xff {
		return c
	}
	br, bgg, bb, _ := bg.RGBA()
	mix := func(fg uint8, back uint32) uint8 {
		return uint8((uint32(fg)*255 + (back>>8)*uint32(255-c.A)) / 255)
	}
	return color.RGBA{mix(c.R, br), mix(c.G, bgg), mix(c.B, bb), 0xff}
}

func pngBytes(img image.Image) []byte {
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func iTermImage(img image.Image, row, col, cols, rows int) string {
	payload := base64.StdEncoding.EncodeToString(pngBytes(img))
	return fmt.Sprintf("\x1b7\x1b[%d;%dH\x1b]1337;File=inline=1;width=%d;height=%d;preserveAspectRatio=1:%s\a\x1b8", row+1, col+1, cols, rows, payload)
}
