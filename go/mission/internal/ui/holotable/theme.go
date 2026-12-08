package holotable

import (
	"hash/fnv"
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
)

// The gruvbox-material palette (sainnhe/gruvbox-material), as the human's
// nvim config sets it: dark, background "medium", foreground "mix", with
// their overrides (borders #504945, FloatTitle orange, terminal fg
// #ebdbb2). The light variant is gruvbox-material's light medium palette.
const (
	gbBgDim = "#1b1b1b"
	gbBg0   = "#282828" // the main pane, as the terminal's background
	gbBg1   = "#32302f"
	gbBg2   = "#3c3836" // between bg1 and bg3
	gbBg3   = "#45403d" // selection, cursorline
	gbBg5   = "#5a524c"
	gbLine  = "#504945" // borders, VertSplit, rules
	gbFg0   = "#e2cca9" // body text
	gbFg    = "#ebdbb2" // emphasis and bold text
	gbGrey0 = "#7c6f64" // faint
	gbGrey1 = "#928374" // muted
	gbGrey2 = "#a89984"
	gbRed   = "#f2594b"
	gbOrng  = "#f28534"
	gbYelw  = "#e9b143"
	gbGreen = "#b0b846"
	gbAqua  = "#8bba7f"
	gbBlue  = "#80aa9e"
	gbPurp  = "#d3869b"

	gbLBg0   = "#fbf1c7"
	gbLBg1   = "#f4e8be"
	gbLBg2   = "#f2e5bc"
	gbLBg3   = "#eee0b7"
	gbLBg5   = "#ddccab"
	gbLLine  = "#d5c4a1"
	gbLFg0   = "#654735"
	gbLFg    = "#4f3829"
	gbLGrey0 = "#a89984"
	gbLGrey1 = "#928374"
	gbLGrey2 = "#7c6f64"
	gbLRed   = "#c14a4a"
	gbLOrng  = "#c35e0a"
	gbLYelw  = "#b47109"
	gbLGreen = "#6c782e"
	gbLAqua  = "#4c7a5d"
	gbLBlue  = "#45707a"
	gbLPurp  = "#945e80"
)

// palette is the holotable colour set, by use. Every colour has a light and
// a dark variant; the model picks one when the terminal reports its
// background.
type palette struct {
	text, bright, muted, faint color.Color // fg0, fg, grey1, grey0
	grey2                      color.Color
	title                      color.Color // pane titles, as FloatTitle
	accent                     color.Color // the live dot, the current tab, step labels, help groups
	insert                     color.Color // key letters and prompts
	border, borderFocus        color.Color
	barBg, barFg, pillText     color.Color
	// The status bar's mode block, afterglow-like: NORMAL, INSERT, FILTER.
	modeNormal, modeInsert, modeFilter color.Color
	// The sidebar has its own background, lighter than the main pane.
	// selBg is the selected sidebar row when the sidebar has focus, selDim
	// when not; sideEdge is the line down its right edge.
	sideBg, selBg, selDim, sideEdge color.Color
	// hoverBg tints the selected message when its pane has focus, hoverDim
	// when not.
	hoverBg, hoverDim color.Color
	badge             color.Color // the unread count pill
	link              color.Color // "N replies"
	newLine           color.Color // the New divider and "N new"
	dayLabel          color.Color // the day divider's label
	chipBg, chipText  color.Color // label chips
	decision          color.Color // the decision label
	mentionBg         color.Color // a mention of someone else
	mentionFg         color.Color
	selfBg            color.Color // a mention of the acting actor
	// Task state icons; the words of ready, claimed and blocked are bright.
	stateReady, stateClaimed, stateBlocked color.Color
	lease, leaseLow                        color.Color // the countdown, and under a minute
	// Role badge colours: by role, not by person. An unknown role takes an
	// authors colour by hash.
	roleHuman, roleCommander, roleCaptain color.Color
	roleTrooper, roleJudge, roleScout     color.Color
	authors                               []color.Color
}

func newPalette(dark bool) palette {
	ld := lg.LightDark(dark)
	c := func(light, darkHex string) color.Color { return ld(lg.Color(light), lg.Color(darkHex)) }
	return palette{
		text:          c(gbLFg0, gbFg0),
		bright:        c(gbLFg, gbFg),
		muted:         c(gbLGrey1, gbGrey1),
		faint:         c(gbLGrey0, gbGrey0),
		grey2:         c(gbLGrey2, gbGrey2),
		title:         c(gbLOrng, gbOrng),
		accent:        c(gbLGreen, gbGreen),
		insert:        c(gbLYelw, gbYelw),
		border:        c(gbLLine, gbLine),
		borderFocus:   c(gbLGrey2, gbGrey2),
		barBg:         c(gbLBg1, gbBg1),
		barFg:         c(gbLGrey2, gbGrey2),
		pillText:      c(gbLBg0, gbBg0),
		modeNormal:    c(gbLGreen, gbGreen),
		modeInsert:    c(gbLBlue, gbBlue),
		modeFilter:    c(gbLPurp, gbPurp),
		sideBg:        c(gbLBg2, sidebarBg),
		selBg:         c(gbLBg5, gbBg5),
		selDim:        c(gbLBg3, sidebarSelDim),
		sideEdge:      c(gbLLine, gbLine),
		hoverBg:       c(gbLBg3, gbBg3),
		hoverDim:      c(gbLBg1, gbBg1),
		badge:         c(gbLRed, gbRed),
		link:          c(gbLBlue, gbBlue),
		newLine:       c(gbLRed, gbRed),
		dayLabel:      c(gbLGrey2, gbGrey2),
		chipBg:        c(gbLBg3, gbBg1),
		chipText:      c(gbLGrey2, gbGrey2),
		decision:      c(gbLOrng, gbOrng),
		mentionBg:     c(gbLBg3, gbBg3),
		mentionFg:     c(gbLAqua, gbAqua),
		selfBg:        c(gbLYelw, gbYelw),
		stateReady:    c(gbLGreen, gbGreen),
		stateClaimed:  c(gbLYelw, gbYelw),
		stateBlocked:  c(gbLOrng, gbOrng),
		lease:         c(gbLYelw, gbYelw),
		leaseLow:      c(gbLRed, gbRed),
		roleHuman:     c(gbLGreen, gbGreen),
		roleCommander: c(gbLRed, gbRed),
		roleCaptain:   c(gbLYelw, gbYelw),
		roleTrooper:   c(gbLBlue, gbBlue),
		roleJudge:     c(gbLPurp, gbPurp),
		roleScout:     c(gbLAqua, gbAqua),
		// An unknown role: orange, aqua, blue, purple, green by hash.
		authors: []color.Color{
			c(gbLOrng, gbOrng),
			c(gbLAqua, gbAqua),
			c(gbLBlue, gbBlue),
			c(gbLPurp, gbPurp),
			c(gbLGreen, gbGreen),
		},
	}
}

// The dark sidebar: lighter than the main pane's bg0, as the human asked.
// bg1 (#32302f) is the nvim float shade but too subtle a step beside bg0 in
// a screenshot, so the rail takes bg2 (#3c3836). Above it, the unfocused
// selection is a step past bg3, the cursorline, and the focused selection
// is bg5: bg3 alone is too close to bg2 to show.
const (
	sidebarBg     = gbBg2
	sidebarSelDim = "#4b4541"
)

func (p palette) fg(c color.Color) lg.Style { return lg.NewStyle().Foreground(c) }

// authorSalt is mixed into the actor hash. FNV's low bits spread poorly
// over a handful of similar names, so the hash is finalised (murmur3's
// mixer) and salted; this salt gives the demo's eight actors eight
// different colours. Any actor always gets the same colour.
const authorSalt = "40/"

// author gives each actor a stable colour.
func (p palette) author(id string) color.Color {
	f := fnv.New32a()
	f.Write([]byte(authorSalt + id))
	h := f.Sum32()
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return p.authors[int(h%uint32(len(p.authors)))]
}

// bgSeq is the escape sequence that sets background c, as lipgloss writes it.
func bgSeq(c color.Color) string {
	s := lg.NewStyle().Background(c).Render("x")
	if i := strings.LastIndex(s, "x"); i >= 0 {
		return s[:i]
	}
	return ""
}

// paint fits a styled line to w columns and lays background bg under all of
// it: after every reset inside the line the background is set again, so
// styled spans keep their colours and the gaps between them keep bg. A span
// with a background of its own, such as a badge, keeps it.
func paint(line string, w int, bg color.Color) string {
	seq := bgSeq(bg)
	line = fit(line, w)
	if seq == "" {
		return line
	}
	line = strings.ReplaceAll(line, "\x1b[0m", "\x1b[m")
	line = strings.ReplaceAll(line, "\x1b[m", "\x1b[m"+seq)
	return seq + line + "\x1b[m"
}
