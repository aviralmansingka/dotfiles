package holotable

import (
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/ports/bus"
)

func (m *Model) revisionMarks(msg bus.Message, body []string, w int) []string {
	mu := m.pal.fg(m.pal.muted)
	switch {
	case msg.DeletedAt != nil:
		return []string{mu.Render("message deleted")}
	case msg.EditedAt != nil:
		last := len(body) - 1
		if lg.Width(body[last])+len(" (edited)") > w {
			return append(body, mu.Render("(edited)"))
		}
		body[last] += mu.Render(" (edited)")
	}
	return body
}
