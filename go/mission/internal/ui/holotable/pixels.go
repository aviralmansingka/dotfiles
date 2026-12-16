package holotable

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"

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
}

func detectGraphics(getenv func(string) string) graphics {
	g := graphics{truecolor: getenv("COLORTERM") == "truecolor" || getenv("COLORTERM") == "24bit"}
	term, prog := getenv("TERM"), getenv("TERM_PROGRAM")
	switch {
	case getenv("TMUX") != "" || strings.HasPrefix(term, "tmux") || strings.HasPrefix(term, "screen"):
	case getenv("KITTY_WINDOW_ID") != "" || strings.Contains(term, "kitty") || strings.Contains(term, "ghostty") || prog == "ghostty":
		g.proto = protoKitty
	case prog == "iTerm.app" || prog == "WezTerm":
		g.proto = protoITerm
	}
	switch getenv(GraphicsEnv) {
	case "off":
		return graphics{}
	case "halfblock":
		g.proto, g.truecolor = protoNone, true
	case "kitty":
		g.proto = protoKitty
	case "iterm":
		g.proto = protoITerm
	}
	if g.proto != protoNone {
		g.truecolor = true
	}
	return g
}

var imageExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

func isImage(name, ctype string) bool {
	switch ctype {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return imageExts[strings.ToLower(filepath.Ext(name))]
}

const thumbMaxPx = 256

func decodeImage(data []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func decodeFile(path string) (image.Image, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	img, err := decodeImage(data)
	if err != nil {
		return nil, err
	}
	return shrink(img, thumbMaxPx), nil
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

func placeImage(g gfxProto, img image.Image, row, col, cols, rows int) string {
	payload := base64.StdEncoding.EncodeToString(pngBytes(img))
	var b strings.Builder
	b.WriteString("\x1b7")
	fmt.Fprintf(&b, "\x1b[%d;%dH", row+1, col+1)
	switch g {
	case protoKitty:
		b.WriteString(kittyDelete)
		for i := 0; i < len(payload); i += 4096 {
			chunk := payload[i:min(len(payload), i+4096)]
			more := 0
			if i+4096 < len(payload) {
				more = 1
			}
			if i == 0 {
				fmt.Fprintf(&b, "\x1b_Ga=T,f=100,c=%d,r=%d,C=1,q=2,m=%d;%s\x1b\\", cols, rows, more, chunk)
			} else {
				fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
			}
		}
	case protoITerm:
		fmt.Fprintf(&b, "\x1b]1337;File=inline=1;width=%d;height=%d;preserveAspectRatio=1:%s\a", cols, rows, payload)
	}
	b.WriteString("\x1b8")
	return b.String()
}

const kittyDelete = "\x1b_Ga=d,d=a,q=2\x1b\\"
