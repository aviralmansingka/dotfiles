package holotable

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	lg "charm.land/lipgloss/v2"
)

// hexOf is a colour as #rrggbb.
func hexOf(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

// contrast is the WCAG contrast ratio of two colours.
func contrast(a, b color.Color) float64 {
	lum := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		lin := func(v uint32) float64 {
			x := float64(v>>8) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
	}
	x, y := lum(a), lum(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

// The dark palette is gruvbox-material's, mapped by use as the human's nvim
// config sets it.
func TestGruvboxThemeMapping(t *testing.T) {
	p := newPalette(true)
	for _, c := range []struct {
		name string
		got  color.Color
		want string
	}{
		{"body text fg0", p.text, gbFg0},
		{"bold text", p.bright, gbFg},
		{"muted grey1", p.muted, gbGrey1},
		{"faint grey0", p.faint, gbGrey0},
		{"titles #ebdbb2", p.title, gbFg},
		{"frames bg5", p.frame, gbBg5},
		{"focused frames aqua", p.frameFocus, gbAqua},
		{"rules", p.line, gbLine},
		{"focused selection bg5", p.selBg, gbBg5},
		{"unfocused selection bg3", p.selDim, gbBg3},
		{"chips and composer fill", p.solid, solidFill},
		{"unread pill red", p.badge, gbRed},
		{"pill text bg0", p.pillText, gbBg0},
		{"N replies blue", p.link, gbBlue},
		{"New and N new red", p.newLine, gbRed},
		{"failed and errors red", p.alert, gbRed},
		{"cancel orange", p.warn, gbOrng},
		{"day label grey2", p.dayLabel, gbGrey2},
		{"self mention yellow", p.selfBg, gbYelw},
		{"other mention aqua", p.mentionFg, gbAqua},
		{"other mention bg3", p.mentionBg, gbBg3},
		{"chips grey2", p.chipText, gbGrey2},
		{"decision yellow", p.decision, gbYelw},
		{"general green", p.roleHuman, gbGreen},
		{"commander orange", p.roleCommander, gbOrng},
		{"captain yellow", p.roleCaptain, gbYelw},
		{"trooper blue", p.roleTrooper, gbBlue},
		{"judge purple", p.roleJudge, gbPurp},
		{"scout aqua", p.roleScout, gbAqua},
		{"ready icon green", p.stateReady, gbGreen},
		{"claimed icon yellow", p.stateClaimed, gbYelw},
		{"blocked icon orange", p.stateBlocked, gbOrng},
		{"countdown yellow", p.lease, gbYelw},
		{"countdown under 1:00 red", p.leaseLow, gbRed},
	} {
		if hexOf(c.got) != c.want {
			t.Errorf("%s is %s, want %s", c.name, hexOf(c.got), c.want)
		}
	}
	// The selections step up from the terminal's background.
	bg0 := lg.Color(gbBg0)
	if contrast(p.selDim, bg0) < 1.2 || contrast(p.selBg, bg0) <= contrast(p.selDim, bg0) || contrast(p.solid, bg0) < 1.1 {
		t.Errorf("solid steps: dim %.2f, focused %.2f, fill %.2f against bg0",
			contrast(p.selDim, bg0), contrast(p.selBg, bg0), contrast(p.solid, bg0))
	}
	// Red is an alert; no role or author colour is red.
	for _, c := range append([]color.Color{p.roleHuman, p.roleCommander, p.roleCaptain, p.roleTrooper, p.roleJudge, p.roleScout, p.decision, p.warn}, p.authors...) {
		if hexOf(c) == gbRed {
			t.Errorf("a non-alert colour is red")
		}
	}
}

// The light palette uses gruvbox-material's "mix" foregrounds, as the dark
// one does.
func TestLightPaletteIsMix(t *testing.T) {
	p := newPalette(false)
	for _, c := range []struct {
		got  color.Color
		want string
	}{
		{p.text, "#514036"}, {p.bright, "#514036"}, {p.alert, "#af2528"}, {p.roleCommander, "#b94c07"},
		{p.insert, "#b4730e"}, {p.accent, "#72761e"}, {p.mentionFg, "#477a5b"}, {p.link, "#266b79"}, {p.roleJudge, "#924f79"},
	} {
		if hexOf(c.got) != c.want {
			t.Errorf("light colour %s, want %s", hexOf(c.got), c.want)
		}
	}
}

// Muted text and every pill read on their backgrounds; the greys lifted on
// a selection gain contrast.
func TestGruvboxContrast(t *testing.T) {
	p := newPalette(true)
	bg0 := lg.Color(gbBg0)
	for _, c := range []struct {
		name   string
		fg, bg color.Color
		min    float64
	}{
		{"muted on the terminal", p.muted, bg0, 4},
		{"faint on the terminal", p.faint, bg0, 3},
		{"body on the focused selection", p.text, p.selBg, 4.5},
		{"body on the unfocused selection", p.text, p.selDim, 4.5},
		{"bright on the focused selection", p.bright, p.selBg, 4.5},
		{"lifted muted on the focused selection", p.grey2, p.selBg, 2.7},
		{"lifted muted on the unfocused selection", p.grey2, p.selDim, 3.6},
		{"lifted faint on the unfocused selection", p.muted, p.selDim, 2.7},
		{"unread pill", p.pillText, p.badge, 4.4},
		{"self mention", p.pillText, p.selfBg, 4.5},
		{"other mention", p.mentionFg, p.mentionBg, 4.5},
		// On the unfocused selection, mentions and tags step up to bg5.
		{"mention stepped up", p.mentionFg, p.selBg, 2.75},
		{"step tag stepped up", p.accent, p.selBg, 2.75},
		{"decision tag stepped up", p.decision, p.selBg, 2.75},
		{"chip stepped up", p.chipText, p.selBg, 2.7},
		{"chip", p.chipText, p.solid, 4},
		{"composer text", p.text, p.solid, 7},
		{"composer placeholder", p.grey2, p.solid, 4},
		{"the focused frame", p.frameFocus, bg0, 4.5},
	} {
		if r := contrast(c.fg, c.bg); r < c.min {
			t.Errorf("%s: contrast %.2f, want at least %.1f", c.name, r, c.min)
		}
	}
	for _, role := range []color.Color{p.roleHuman, p.roleCommander, p.roleCaptain, p.roleTrooper, p.roleJudge, p.roleScout} {
		if r := contrast(p.pillText, role); r < 4.4 {
			t.Errorf("a badge on %s: contrast %.2f", hexOf(role), r)
		}
	}
	for _, a := range p.authors {
		if r := contrast(p.pillText, a); r < 4.4 {
			t.Errorf("an unknown badge on %s: contrast %.2f", hexOf(a), r)
		}
	}
}

// Titles are #ebdbb2 and bold in their boxes; the countdown turns red under
// a minute; a failed task is red, cancel is orange.
func TestTitlesLeaseAndAlerts(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {160, 45}} {
		m := seeded(t, size[0], size[1])
		title := m.pal.fg(m.pal.title).Bold(true)
		if !strings.Contains(m.Render(), title.Render(workspace)) || !strings.Contains(m.Render(), title.Render("# general")) {
			t.Fatalf("%v: the titles are not bright and bold", size)
		}
		if strings.Contains(m.Render(), fgParams(lg.Color(gbOrng))+"m"+workspace) {
			t.Fatalf("%v: the workspace title is still orange", size)
		}
	}
	m, _, _ := boardAt(t, 160, 45)
	now := time.Now()
	low := &BoardClaim{Until: now.Add(30 * time.Second)}
	high := &BoardClaim{Until: now.Add(5 * time.Minute)}
	if m.leaseStyle(low, now).GetForeground() != m.pal.leaseLow || m.leaseStyle(high, now).GetForeground() != m.pal.lease ||
		m.leaseStyle(&BoardClaim{Until: now.Add(-time.Second)}, now).GetForeground() != m.pal.grey2 {
		t.Fatal("the countdown's colours")
	}
	selectStep(t, m, "dotfiles/bus-store/S03")
	press(m, "enter")
	if !strings.Contains(m.Render(), m.pal.fg(m.pal.lease).Render("9:32 left")) {
		t.Fatal("the row's countdown is not yellow")
	}
	if m.stateColor(BoardFailed) != m.pal.alert || m.stateColor(BoardStopped) == m.pal.alert {
		t.Fatal("failed is red and stopped is not")
	}
}
