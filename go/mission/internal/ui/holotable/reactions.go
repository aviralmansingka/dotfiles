package holotable

import (
	"fmt"
	"maps"
	"slices"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"mission.local/prototype/internal/ports/bus"
)

func (m *Model) reactionRows(msg bus.Message, w int) []string {
	if len(msg.Reactions) == 0 || msg.DeletedAt != nil {
		return nil
	}
	var rows []string
	row := ""
	for _, name := range slices.Sorted(maps.Keys(msg.Reactions)) {
		actors := msg.Reactions[name]
		bg, fg := m.pal.solid, m.pal.chipText
		if slices.Contains(actors, m.actor) {
			bg, fg = m.pal.accent, m.pal.pillText
		}
		text := fmt.Sprintf("%s %d", bus.EmojiGlyph(name), len(actors))
		text = ansi.Truncate(text, max(1, w-2), "…")
		pill := m.pill(bg, fg, false, text)
		if row != "" && lg.Width(row)+1+lg.Width(pill) > w {
			rows, row = append(rows, row), ""
		}
		if row != "" {
			row += " "
		}
		row += pill
	}
	return append(rows, row)
}
