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
		{"titles orange", p.title, gbOrng},
		{"borders", p.border, gbLine},
		{"sidebar edge", p.sideEdge, gbLine},
		{"sidebar", p.sideBg, gbBg2},
		{"selection", p.hoverBg, gbBg3},
		{"unread pill red", p.badge, gbRed},
		{"pill text bg0", p.pillText, gbBg0},
		{"N replies blue", p.link, gbBlue},
		{"New and N new red", p.newLine, gbRed},
		{"day label grey2", p.dayLabel, gbGrey2},
		{"self mention yellow", p.selfBg, gbYelw},
		{"other mention aqua", p.mentionFg, gbAqua},
		{"other mention bg3", p.mentionBg, gbBg3},
		{"chips grey2", p.chipText, gbGrey2},
		{"chips bg1", p.chipBg, gbBg1},
		{"decision orange", p.decision, gbOrng},
		{"NORMAL green", p.modeNormal, gbGreen},
		{"INSERT blue", p.modeInsert, gbBlue},
		{"FILTER purple", p.modeFilter, gbPurp},
		{"bar bg1", p.barBg, gbBg1},
		{"bar grey2", p.barFg, gbGrey2},
		{"human green", p.roleHuman, gbGreen},
		{"commander red", p.roleCommander, gbRed},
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
	// The sidebar is lighter than the main pane, and its selections step up.
	bg0 := lg.Color(gbBg0)
	if contrast(p.sideBg, bg0) < 1.2 || contrast(p.selDim, bg0) <= contrast(p.sideBg, bg0) || contrast(p.selBg, bg0) <= contrast(p.selDim, bg0) {
		t.Errorf("sidebar steps: side %.2f, dim %.2f, focused %.2f against bg0",
			contrast(p.sideBg, bg0), contrast(p.selDim, bg0), contrast(p.selBg, bg0))
	}
}

// Muted text and every pill read on their backgrounds.
func TestGruvboxContrast(t *testing.T) {
	p := newPalette(true)
	bg0 := lg.Color(gbBg0)
	for _, c := range []struct {
		name   string
		fg, bg color.Color
		min    float64
	}{
		{"muted on the main pane", p.muted, bg0, 4},
		{"muted on the sidebar", p.muted, p.sideBg, 3},
		{"faint on the main pane", p.faint, bg0, 3},
		{"body on the selection", p.text, p.hoverBg, 4.5},
		{"the selected sidebar row", p.bright, p.selBg, 4.5},
		{"the unfocused sidebar row", p.bright, p.selDim, 4.5},
		{"unread pill", p.pillText, p.badge, 4.4},
		{"self mention", p.pillText, p.selfBg, 4.5},
		{"other mention", p.mentionFg, p.mentionBg, 4.5},
		{"chip", p.chipText, p.chipBg, 4.5},
		{"status bar", p.barFg, p.barBg, 4.5},
		{"NORMAL", p.pillText, p.modeNormal, 4.5},
		{"INSERT", p.pillText, p.modeInsert, 4.5},
		{"FILTER", p.pillText, p.modeFilter, 4.5},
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

// The status bar's mode block follows lualine: NORMAL green, INSERT blue,
// FILTER purple; the countdown turns red under a minute; titles are orange.
func TestGruvboxModesLeaseAndTitles(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {160, 45}} {
		m := seeded(t, size[0], size[1])
		for _, c := range []struct {
			keys []string
			fill color.Color
			mode string
		}{
			{nil, m.pal.modeNormal, "NORMAL"},
			{[]string{"i"}, m.pal.modeInsert, "INSERT"},
		} {
			press(m, c.keys...)
			if !strings.Contains(statusRow(m), c.mode) || !strings.Contains(m.Render(), bgCode(bgSeq(c.fill))) {
				t.Fatalf("%v: %s is not on its fill", size, c.mode)
			}
			press(m, "esc")
		}
		if !strings.Contains(m.Render(), m.pal.fg(m.pal.title).Bold(true).Render(workspace)) {
			t.Fatalf("%v: the workspace title is not orange", size)
		}
	}
	m, _, _ := tasksAt(t, 160, 45)
	press(m, "/")
	if !strings.Contains(m.Render(), bgCode(bgSeq(m.pal.modeFilter))) {
		t.Fatal("FILTER is not purple")
	}
	press(m, "esc")
	now := time.Now()
	low := &TaskClaim{Until: now.Add(30 * time.Second)}
	high := &TaskClaim{Until: now.Add(5 * time.Minute)}
	if m.leaseStyle(low, now).GetForeground() != m.pal.leaseLow || m.leaseStyle(high, now).GetForeground() != m.pal.lease ||
		m.leaseStyle(&TaskClaim{Until: now.Add(-time.Second)}, now).GetForeground() != m.pal.barFg {
		t.Fatal("the countdown's colours")
	}
	if !strings.Contains(m.Render(), m.pal.fg(m.pal.lease).Render("9:32 left")) {
		t.Fatal("the row's countdown is not yellow")
	}
}
