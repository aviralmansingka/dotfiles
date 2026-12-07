package holotable

import (
	"hash/fnv"
	"image/color"

	lg "charm.land/lipgloss/v2"
)

// palette is the restrained holotable colour set. Every colour has a light and
// a dark variant; the model picks one when the terminal reports its background.
type palette struct {
	text, muted, faint     color.Color
	accent, insert, warn   color.Color
	border, borderFocus    color.Color
	barBg, barFg, pillText color.Color
	authors                []color.Color
}

func newPalette(dark bool) palette {
	ld := lg.LightDark(dark)
	c := func(light, darkHex string) color.Color { return ld(lg.Color(light), lg.Color(darkHex)) }
	return palette{
		text:        c("#3c3836", "#d4be98"),
		muted:       c("#7c6f64", "#928374"),
		faint:       c("#a89984", "#5a524c"),
		accent:      c("#427b58", "#89b482"),
		insert:      c("#b57614", "#d8a657"),
		warn:        c("#af3a03", "#e78a4e"),
		border:      c("#d5c4a1", "#45403d"),
		borderFocus: c("#427b58", "#89b482"),
		barBg:       c("#ebdbb2", "#32302f"),
		barFg:       c("#504945", "#a89984"),
		pillText:    c("#fbf1c7", "#282828"),
		authors: []color.Color{
			c("#427b58", "#89b482"),
			c("#076678", "#7daea3"),
			c("#8f3f71", "#d3869b"),
			c("#b57614", "#d8a657"),
			c("#79740e", "#a9b665"),
			c("#af3a03", "#e78a4e"),
		},
	}
}

func (p palette) fg(c color.Color) lg.Style { return lg.NewStyle().Foreground(c) }

// author gives each actor a stable colour.
func (p palette) author(id string) color.Color {
	h := fnv.New32a()
	h.Write([]byte(id))
	return p.authors[int(h.Sum32()%uint32(len(p.authors)))]
}
