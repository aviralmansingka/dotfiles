package holotable

import (
	"slices"
	"strings"
)

type railStep struct {
	join  string
	col   int
	lanes []bool
}

func stepRail(steps []MissionStep) ([]railStep, int) {
	if !slices.ContainsFunc(steps, func(s MissionStep) bool { return s.Needs != nil }) {
		return make([]railStep, len(steps)), 1
	}
	waiting := map[string]int{}
	for _, s := range steps {
		for _, n := range s.Needs {
			waiting[n]++
		}
	}
	var lanes []string
	var out []railStep
	for _, s := range steps {
		var from []int
		col := -1
		for i, id := range lanes {
			if id == "" || !slices.Contains(s.Needs, id) {
				continue
			}
			from = append(from, i)
			if waiting[id]--; waiting[id] == 0 {
				lanes[i] = ""
				if col < 0 {
					col = i
				}
			}
		}
		if col < 0 {
			col = slices.Index(lanes, "")
		}
		if col < 0 {
			col, lanes = len(lanes), append(lanes, "")
		}
		row := railStep{col: col, join: railJoin(lanes, from, col)}
		if waiting[s.ID] > 0 {
			lanes[col] = s.ID
		}
		for _, id := range lanes {
			row.lanes = append(row.lanes, id != "")
		}
		out = append(out, row)
	}
	return out, 2*len(lanes) - 1
}

func railJoin(lanes []string, from []int, col int) string {
	ends := append(slices.Clone(from), col)
	lo, hi := slices.Min(ends), slices.Max(ends)
	if lo == hi {
		return ""
	}
	var b strings.Builder
	for i, id := range lanes {
		up, down := slices.Contains(from, i), id != "" || i == col
		switch {
		case !up && i != col && down:
			b.WriteString("│")
		case i < lo || i > hi:
			b.WriteString(" ")
		case !up && i != col:
			b.WriteString("─")
		default:
			b.WriteString(joint(up, down, i > lo, i < hi))
		}
		if i >= lo && i < hi {
			b.WriteString("─")
		} else {
			b.WriteString(" ")
		}
	}
	return b.String()
}

func joint(up, down, left, right bool) string {
	switch {
	case up && down && left && right:
		return "┼"
	case up && down && right:
		return "├"
	case up && down:
		return "┤"
	case up && left && right:
		return "┴"
	case down && left && right:
		return "┬"
	case up && right:
		return "╰"
	case up:
		return "╯"
	case right:
		return "╭"
	}
	return "╮"
}

func (m *Model) railCells(r railStep, w int, node string) string {
	var cells []string
	for i, on := range r.lanes {
		switch {
		case i == r.col && node != "":
			cells = append(cells, node)
		case on:
			cells = append(cells, m.pal.fg(m.pal.muted).Render("│"))
		default:
			cells = append(cells, " ")
		}
	}
	if cells == nil {
		cells = []string{node}
	}
	return fit(strings.Join(cells, " "), w)
}

func (m *Model) needsLines(c MissionCard, s MissionStep, w int) []string {
	if s.Needs == nil {
		return nil
	}
	muted := m.pal.fg(m.pal.muted)
	out := []string{inspectorHead(m, "needs")}
	for _, n := range c.Steps {
		if slices.Contains(s.Needs, n.ID) {
			out = append(out, fit(m.stepIcon(n)+" "+muted.Render(n.ID)+" "+m.pal.fg(m.pal.text).Render(n.Title)+muted.Render("  "+n.Status), w))
		}
	}
	if len(out) == 1 {
		out = append(out, muted.Render("nothing, it can start at any time"))
	}
	return append(out, "")
}
