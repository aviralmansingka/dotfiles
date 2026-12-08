package holotable

import (
	"hash/fnv"
	"image/color"
	"strings"

	lg "charm.land/lipgloss/v2"
)

// palette is the holotable colour set, a warm Slack-like scheme that reads on
// a warm grey dark terminal. Every colour has a light and a dark variant; the
// model picks one when the terminal reports its background.
type palette struct {
	text, bright, muted, faint color.Color
	accent, insert, warn       color.Color
	border, borderFocus        color.Color
	barBg, barFg, pillText     color.Color
	// The sidebar has its own background, like Slack's left rail. selBg is
	// the selected sidebar row when the sidebar has focus, selDim when not.
	sideBg, selBg, selDim color.Color
	// sideEdge is the one-column line down the sidebar's right edge.
	sideEdge color.Color
	// hoverBg tints the selected message when its pane has focus, hoverDim
	// when not.
	hoverBg, hoverDim color.Color
	badge             color.Color // the unread count pill
	link              color.Color // "N replies"
	newLine           color.Color // the New divider and "N new"
	mentionBg         color.Color // a mention of someone else
	selfBg            color.Color // a mention of the acting actor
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
		text:        c("#3c3836", "#d4be98"),
		bright:      c("#1d2021", "#f2e5bc"),
		muted:       c("#7c6f64", "#928374"),
		faint:       c("#a89984", "#5a524c"),
		accent:      c("#427b58", "#89b482"),
		insert:      c("#b57614", "#d8a657"),
		warn:        c("#af3a03", "#e78a4e"),
		border:      c("#d5c4a1", "#45403d"),
		borderFocus: c("#427b58", "#89b482"),
		barBg:       c("#ebdbb2", "#3c3836"),
		barFg:       c("#504945", "#a89984"),
		pillText:    c("#fbf1c7", "#1d2021"),
		sideBg:      c("#f2e5bc", "#3d3a36"),
		sideEdge:    c("#d5c4a1", "#504945"),
		selBg:       c("#076678", "#2f5a66"),
		selDim:      c("#d5c4a1", "#4f4943"),
		hoverBg:     c("#e5d5ad", "#433d39"),
		hoverDim:    c("#efe2c0", "#363230"),
		badge:       c("#cc241d", "#ea6962"),
		link:        c("#076678", "#7daea3"),
		newLine:     c("#cc241d", "#ea6962"),
		mentionBg:   c("#d8e5e3", "#2e4148"),
		selfBg:      c("#d79921", "#d8a657"),
		// green, red, gold, blue, magenta, cyan
		roleHuman:     c("#79740e", "#a9b665"),
		roleCommander: c("#c14a4a", "#ea6962"),
		roleCaptain:   c("#b57614", "#d8a657"),
		roleTrooper:   c("#45707a", "#7daea3"),
		roleJudge:     c("#945e80", "#d3869b"),
		roleScout:     c("#4c7a5d", "#89b482"),
		authors: []color.Color{
			c("#427b58", "#89b482"),
			c("#076678", "#7daea3"),
			c("#8f3f71", "#d3869b"),
			c("#b57614", "#d8a657"),
			c("#79740e", "#a9b665"),
			c("#af3a03", "#e78a4e"),
			c("#9d0006", "#ea6962"),
			c("#5b6c9e", "#a3b1e0"),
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
