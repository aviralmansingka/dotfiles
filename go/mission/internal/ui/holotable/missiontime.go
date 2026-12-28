package holotable

import (
	"fmt"
	"slices"
	"strings"
	"time"

	lg "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	pastRow = -3
	nextRow = -4
	aheadW  = 6
)

func (m *Model) phoneSteps(c MissionCard, w int) (out []string, owners []int) {
	if len(c.Steps) == 0 {
		return m.inspector(c, w, 0), nil
	}
	muted, sel := m.pal.fg(m.pal.muted), m.msn.step
	add := func(owner int, lines ...string) {
		for _, l := range lines {
			out, owners = append(out, fit(l, w)), append(owners, owner)
		}
	}
	past, now, next := splitSteps(c)
	step := func(i int) {
		if i == sel {
			for _, l := range m.phoneStep(c, i, w) {
				owner := i
				if strings.Contains(l, tapToChange) {
					owner = modelRow
				}
				add(owner, l)
			}
			add(-1, "")
			return
		}
		add(i, m.stepTitle(c.Steps[i], "", w))
	}
	group := func(steps []int, row int, open bool, label string) {
		if len(steps) == 0 {
			return
		}
		mark := "▸ "
		if open {
			mark = "▾ "
		}
		add(row, muted.Render(mark+label))
		if open {
			for _, i := range steps {
				step(i)
			}
		}
		add(-1, "")
	}
	group(past, pastRow, m.msn.showPast || slices.Contains(past, sel), plural(len(past), "step", "steps")+" done")
	for _, i := range now {
		step(i)
	}
	label := plural(len(next), "step", "steps") + " to go"
	asks := 0
	for _, g := range c.Gates {
		if g.Status == "not_reached" {
			asks++
		}
	}
	if asks > 0 {
		label += ", " + plural(asks, "question", "questions") + " for you"
	}
	if len(now) > 0 && out[len(out)-1] != strings.Repeat(" ", w) {
		add(-1, "")
	}
	group(next, nextRow, m.msn.showNext || slices.Contains(next, sel), label)
	return out, owners
}

func splitSteps(c MissionCard) (past, now, next []int) {
	focus := focusStep(c)
	for i, s := range c.Steps {
		switch {
		case s.Live || i == focus && s.Status != "passed":
			now = append(now, i)
		case s.Status == "passed":
			past = append(past, i)
		default:
			next = append(next, i)
		}
	}
	return past, now, next
}

func (m *Model) toggleSteps(row int) {
	c, ok := m.openMission()
	if !ok || m.msn.pick != nil || m.msn.note != nil {
		return
	}
	past, _, next := splitSteps(c)
	steps, show := past, &m.msn.showPast
	if row == nextRow {
		steps, show = next, &m.msn.showNext
	}
	inside := slices.Contains(steps, m.msn.step)
	*show = !*show && !inside
	if focus := focusStep(c); inside && !slices.Contains(steps, focus) {
		m.msn.step = focus
	}
}

func (m *Model) phoneStep(c MissionCard, i, w int) []string {
	s, muted := c.Steps[i], m.pal.fg(m.pal.muted)
	var out []string
	for n, l := range wrapWords(s.ID+" · "+s.Title, w-2) {
		lead := "  "
		if n == 0 {
			lead = m.stepIcon(s) + " "
		}
		out = append(out, lead+m.titleStyle(true).Render(l))
	}
	facts := []string{s.Status}
	if n := len(s.Attempts); n > 0 {
		a := s.Attempts[n-1]
		facts = []string{s.Status, ago(a.Started, m.at)}
		if s.Budget > 0 {
			facts = append(facts, fmt.Sprintf("try %d of %d", n, s.Budget))
		}
		if a.Agent != "" {
			facts = append(facts, a.Agent)
		}
	}
	out = append(out, "  "+muted.Render(ansi.Truncate(strings.Join(facts, " · "), w-2, "…")))
	if s.Doing != "" && s.Working {
		out = append(out, "  "+muted.Render("› ")+m.typedOut(s.Agent+s.ID, s.Doing, w-5))
	}
	out = append(out, "")
	out = append(out, m.needsLines(c, s, w)...)
	if m.msn.pick != nil {
		return append(out, m.pickLines(s, w)...)
	}
	if len(s.Checks) > 0 {
		out = append(append(append(out, inspectorHead(m, "verifiers")), m.checkLines(s, w)...), "")
	}
	out = append(out, m.runLines(s, w)...)
	return append(out, m.historyLines(s, w)...)
}

type bar struct {
	from, to time.Time
	mark     string
}

func (m *Model) timeline(c MissionCard, w, h int) []string {
	var first time.Time
	for _, s := range c.Steps {
		for _, a := range s.Attempts {
			if !a.Started.IsZero() && (first.IsZero() || a.Started.Before(first)) {
				first = a.Started
			}
		}
	}
	if first.IsZero() || !m.at.After(first) {
		return nil
	}
	lw := min(46, w*2/5)
	tw := w - lw - 2
	work, span := tw-aheadW, m.at.Sub(first)
	if work < 12 {
		return nil
	}
	at := func(t time.Time) int {
		return max(0, min(work, int(float64(work)*float64(t.Sub(first))/float64(span))))
	}
	line := func(bars []bar, ahead bool) string {
		cells := slices.Repeat([]string{" "}, tw)
		for _, b := range bars {
			from := min(at(b.from), work-1)
			for i := from; i < max(from+1, at(b.to)); i++ {
				cells[i] = b.mark
			}
		}
		if ahead {
			for i := work + 1; i < tw; i++ {
				cells[i] = m.pal.fg(m.pal.faint).Render("┄")
			}
		}
		return strings.Join(cells, "")
	}
	rows, focus := []string{}, 0
	for i, s := range c.Steps {
		if i == focusStep(c) {
			focus = len(rows)
		}
		var total time.Duration
		var bars []bar
		for _, a := range s.Attempts {
			if a.Started.IsZero() {
				continue
			}
			b := bar{a.Started, a.Ended, m.pal.fg(m.pal.muted).Render("▇")}
			switch {
			case a.Active:
				b.to, b.mark = m.at, m.pal.fg(m.liveColor(s)).Render("▇")
			case a.Status == "succeeded":
				b.mark = m.pal.fg(m.pal.accent).Render("▇")
			case a.Status == "failed":
				b.mark = m.pal.fg(m.pal.alert).Render("▇")
			}
			total, bars = total+max(0, b.to.Sub(b.from)), append(bars, b)
		}
		spent := ""
		if total > 0 {
			spent = m.pal.fg(m.pal.muted).Render(ago(m.at.Add(-total), m.at))
		}
		rows = append(rows, m.stepTitle(s, spent, lw)+"  "+line(bars, len(bars) == 0))
		for _, g := range c.Gates {
			if g.After != s.ID {
				continue
			}
			label := "  " + m.gateIcon(g) + " " + m.pal.fg(m.pal.stateBlocked).Render(g.ID) + " " + m.gateWord(g)
			rows = append(rows, fit(label, lw)+"  "+line(m.gateWait(c, s, g), g.Status == "not_reached"))
		}
	}
	room := h - 1
	if over := len(rows) - room; over > 0 {
		from := max(0, min(over, focus-room/2))
		rows = rows[from : from+room]
	}
	return append([]string{strings.Repeat(" ", lw+2) + m.timeAxis(first, span, work, tw)}, rows...)
}

func (m *Model) gateWait(c MissionCard, s MissionStep, g MissionGate) []bar {
	if g.Status == "not_reached" || len(s.Attempts) == 0 {
		return nil
	}
	from, to := s.Attempts[len(s.Attempts)-1].Ended, m.at
	if from.IsZero() {
		return nil
	}
	if g.Status != "pending" {
		to = time.Time{}
		for _, o := range c.Steps {
			for _, a := range o.Attempts {
				if a.Started.After(from) && (to.IsZero() || a.Started.Before(to)) {
					to = a.Started
				}
			}
		}
		if to.IsZero() {
			return nil
		}
	}
	return []bar{{from, to, m.pal.fg(m.pal.stateBlocked).Render("░")}}
}

func (m *Model) timeAxis(first time.Time, span time.Duration, work, w int) string {
	every := 24 * time.Hour
	for _, d := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 6 * time.Hour, 12 * time.Hour} {
		if float64(work)*float64(d)/float64(span) >= 9 {
			every = d
			break
		}
	}
	for float64(work)*float64(every)/float64(span) < 9 {
		every *= 2
	}
	layout := "15:04"
	if every >= 24*time.Hour {
		layout = "Jan 2"
	}
	row := ""
	for t := first.Truncate(every).Add(every); t.Before(first.Add(span)); t = t.Add(every) {
		col, text := int(float64(work)*float64(t.Sub(first))/float64(span)), t.In(time.Local).Format(layout)
		if col >= lg.Width(row) && col+lg.Width(text) < work-1 {
			row = fit(row, col) + text
		}
	}
	return m.pal.fg(m.pal.faint).Render(fit(fit(row, work)+"now", w))
}
