package holotable

import (
	"hash/fnv"
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
)

// The gruvbox-material palette (sainnhe/gruvbox-material), as the human's
// nvim config sets it: dark, background "medium", foreground "mix", with
// their overrides (borders #504945, terminal fg #ebdbb2). The light variant
// is gruvbox-material's light medium palette, foreground "mix" too.
//
// The frame paints no background of its own: panes are the terminal's
// background, which may be transparent. Only solid elements carry a fill:
// the selected row, label chips, the composer, and the pills and badges.
const (
	gbBg0   = "#282828" // the terminal's background, for contrast checks
	gbBg1   = "#32302f"
	gbBg3   = "#45403d" // the unfocused selection, as the cursorline
	gbBg5   = "#5a524c" // the focused selection, and unfocused frames
	gbLine  = "#504945" // rules inside a list
	gbFg0   = "#e2cca9" // body text
	gbFg    = "#ebdbb2" // titles, emphasis and bold text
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
	// solidFill is the chips' and the composer's fill: the original
	// gruvbox's bg1, a step between gruvbox-material's bg1 and bg3.
	solidFill = "#3c3836"

	gbLBg0    = "#fbf1c7"
	gbLBg3    = "#eee0b7"
	gbLBg5    = "#ddccab"
	gbLLine   = "#d5c4a1"
	gbLFg0    = "#514036" // mix: fg0 and fg1 are one colour
	gbLFg     = "#514036"
	gbLGrey0  = "#a89984"
	gbLGrey1  = "#928374"
	gbLGrey2  = "#7c6f64"
	gbLRed    = "#af2528"
	gbLOrng   = "#b94c07"
	gbLYelw   = "#b4730e"
	gbLGreen  = "#72761e"
	gbLAqua   = "#477a5b"
	gbLBlue   = "#266b79"
	gbLPurp   = "#924f79"
	lSolidFil = "#f2e5bc" // light bg2
)

// palette is the holotable colour set, by use. Every colour has a light and
// a dark variant; the model picks one when the terminal reports its
// background.
type palette struct {
	text, bright, muted, faint color.Color // fg0, fg, grey1, grey0
	grey2                      color.Color
	title                      color.Color // pane titles, bold, inside their boxes
	accent                     color.Color // the live dot, the current tab, step labels
	insert                     color.Color // key letters and prompts
	// frame is a box's border and the sidebar's; frameFocus is the focused
	// pane's. line is a rule inside a list.
	frame, frameFocus, line color.Color
	pillText                color.Color
	// selBg is the selected row when its pane has focus, selDim when not.
	selBg, selDim color.Color
	// solid is the fill of label chips and the composer.
	solid    color.Color
	badge    color.Color // the unread count pill: red, an alert
	link     color.Color // "N replies", and links in a message
	code     color.Color // inline code in a message
	syntax   syntaxColors
	newLine  color.Color // the New divider and "N new": red, an alert
	alert    color.Color // failed, an error: red
	warn     color.Color // a destructive action: orange, not an alert
	dayLabel color.Color // the day divider's label
	chipText color.Color // label chips
	decision color.Color // the ◆ decision label: yellow, as the decisions spec has it
	// mentionBg and mentionFg are a mention of someone else; selfBg a
	// mention of the acting actor.
	mentionBg, mentionFg, selfBg color.Color
	// Task state icons; the words of ready, claimed and blocked are bright.
	stateReady, stateClaimed, stateBlocked color.Color
	lease, leaseLow                        color.Color // the countdown, and under a minute
	// Role badge colours: by role, not by person. A human is a general,
	// green. An unknown role takes an authors colour by hash.
	roleHuman, roleCommander, roleCaptain color.Color
	roleTrooper, roleJudge, roleScout     color.Color
	authors                               []color.Color
}

func newPalette(dark bool) palette {
	ld := lg.LightDark(dark)
	c := func(light, darkHex string) color.Color { return ld(lg.Color(light), lg.Color(darkHex)) }
	return palette{
		text:       c(gbLFg0, gbFg0),
		bright:     c(gbLFg, gbFg),
		muted:      c(gbLGrey1, gbGrey1),
		faint:      c(gbLGrey0, gbGrey0),
		grey2:      c(gbLGrey2, gbGrey2),
		title:      c(gbLFg, gbFg),
		accent:     c(gbLGreen, gbGreen),
		insert:     c(gbLYelw, gbYelw),
		frame:      c(gbLBg5, gbBg5),
		frameFocus: c(gbLAqua, gbAqua),
		line:       c(gbLLine, gbLine),
		pillText:   c(gbLBg0, gbBg0),
		selBg:      c(gbLBg5, gbBg5),
		selDim:     c(gbLBg3, gbBg3),
		solid:      c(lSolidFil, solidFill),
		badge:      c(gbLRed, gbRed),
		link:       c(gbLBlue, gbBlue),
		code:       c(gbLGreen, gbGreen),
		syntax: syntaxColors{
			keyword:  c(gbLOrng, gbOrng),
			str:      c(gbLAqua, gbAqua),
			number:   c(gbLPurp, gbPurp),
			function: c(gbLGreen, gbGreen),
			typ:      c(gbLYelw, gbYelw),
			removed:  c(gbLRed, gbRed),
		},
		newLine:       c(gbLRed, gbRed),
		alert:         c(gbLRed, gbRed),
		warn:          c(gbLOrng, gbOrng),
		dayLabel:      c(gbLGrey2, gbGrey2),
		chipText:      c(gbLGrey2, gbGrey2),
		decision:      c(gbLYelw, gbYelw), // pending decision: yellow; orange is the commander's
		mentionBg:     c(gbLBg3, gbBg3),
		mentionFg:     c(gbLAqua, gbAqua),
		selfBg:        c(gbLYelw, gbYelw),
		stateReady:    c(gbLGreen, gbGreen),
		stateClaimed:  c(gbLYelw, gbYelw),
		stateBlocked:  c(gbLOrng, gbOrng),
		lease:         c(gbLYelw, gbYelw),
		leaseLow:      c(gbLRed, gbRed),
		roleHuman:     c(gbLGreen, gbGreen),
		roleCommander: c(gbLOrng, gbOrng),
		roleCaptain:   c(gbLYelw, gbYelw),
		roleTrooper:   c(gbLBlue, gbBlue),
		roleJudge:     c(gbLPurp, gbPurp),
		roleScout:     c(gbLAqua, gbAqua),
		// An unknown role: aqua, blue, purple, yellow, green by hash; never
		// red, which is for alerts, nor the commander's orange.
		authors: []color.Color{
			c(gbLAqua, gbAqua),
			c(gbLBlue, gbBlue),
			c(gbLPurp, gbPurp),
			c(gbLYelw, gbYelw),
			c(gbLGreen, gbGreen),
		},
	}
}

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

// fgParams is the SGR parameters that set foreground c, as lipgloss writes
// them: "38;2;r;g;b".
func fgParams(c color.Color) string {
	s := lg.NewStyle().Foreground(c).Render("x")
	i := strings.Index(s, "38;")
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(s[i:], 'm')
	if j < 0 {
		return ""
	}
	return s[i : i+j]
}

// lift brightens the greys of a line drawn on a selection bar: muted
// becomes grey2 and faint becomes grey1, so dim text keeps its contrast on
// the lighter fill.
func (p palette) lift(line string) string {
	muted, faint := fgParams(p.muted), fgParams(p.faint)
	if muted == "" || faint == "" {
		return line
	}
	line = strings.ReplaceAll(line, muted+"m", fgParams(p.grey2)+"m")
	line = strings.ReplaceAll(line, muted+";", fgParams(p.grey2)+";")
	line = strings.ReplaceAll(line, faint+"m", muted+"m")
	return strings.ReplaceAll(line, faint+";", muted+";")
}

// raise steps the fills of mentions and of tags (bg3 and the solid fill)
// up to bg5, ends included, for a row on the unfocused selection, which is
// bg3 itself.
func (p palette) raise(line string) string {
	up := sgrParams(p.selBg)
	for _, c := range []color.Color{p.mentionBg, p.solid} {
		from := sgrParams(c)
		if from == "" || up == "" {
			continue
		}
		for _, kind := range []string{"38;", "48;"} {
			for _, end := range []string{"m", ";"} {
				line = strings.ReplaceAll(line, kind+from+end, kind+up+end)
			}
		}
	}
	return line
}

// sgrParams is a colour's SGR parameters after the 38 or 48: "2;r;g;b".
func sgrParams(c color.Color) string {
	return strings.TrimPrefix(fgParams(c), "38;")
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
