package holotable

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	lg "charm.land/lipgloss/v2"

	"mission.local/prototype/internal/domain/mission"
)

type projRow struct {
	section string
	name    string
	project *mission.Project
	repo    string
	live    int
	hidden  int
	path    string
	ch      sectionChannel
}

func (m *Model) projRows() []projRow {
	byName := map[string]mission.Project{}
	for _, p := range m.book.Projects {
		byName[p.Name] = p
	}
	var rows []projRow
	listed := map[string]bool{}
	for _, sec := range buildSections(m.channels, m.book) {
		if sec.Key == channelsSection {
			continue
		}
		head := projRow{section: sec.Key, name: sec.Name}
		if p, ok := byName[sec.Name]; ok && sec.Project {
			head.project = &p
			listed[p.Name] = true
		} else {
			head.repo = sec.Name
		}
		var chans []projRow
		for _, ch := range sec.Channels {
			if ch.Archived != nil {
				head.hidden++
				if !m.showArchived {
					continue
				}
			} else {
				head.live++
			}
			chans = append(chans, projRow{section: sec.Key, path: ch.Path, ch: ch})
		}
		rows = append(append(rows, head), chans...)
	}
	for _, p := range m.book.Projects {
		if !listed[p.Name] {
			rows = append(rows, projRow{section: projectKey(p.Name), name: p.Name, project: &p})
		}
	}
	return rows
}

func (m *Model) clampProjects() {
	m.projCur = min(m.projCur, max(0, len(m.projRows())-1))
}

func (m *Model) projRow() (projRow, bool) {
	rows := m.projRows()
	if m.projCur < 0 || m.projCur >= len(rows) {
		return projRow{}, false
	}
	return rows[m.projCur], true
}

func (m *Model) moveProj(delta int) tea.Cmd {
	m.projCur = clampMove(m.projCur, delta, len(m.projRows()))
	return nil
}

func (m *Model) openProjRow() tea.Cmd {
	r, ok := m.projRow()
	if !ok {
		return nil
	}
	if r.path == "" {
		return m.toggleFold(r.section)
	}
	return m.goView(view{kind: entryChannel, path: r.path})
}

func projectScope(p mission.Project) string {
	if p.Label == "" {
		return "every mission in " + p.Repo
	}
	if p.FromLinear() {
		return "its Linear project, in " + p.Repo
	}
	return "missions labelled " + p.Label + " in " + p.Repo
}

func (m *Model) projectLines(w int) ([]string, []int, int, int) {
	muted, text, faint := m.pal.fg(m.pal.muted), m.pal.fg(m.pal.text), m.pal.fg(m.pal.faint)
	rows := m.projRows()
	if m.projects == nil {
		return []string{fit(" "+muted.Render("No project source: run holotable from mission to see projects."), w)}, nil, 0, 1
	}
	if len(rows) == 0 {
		return []string{fit(" "+muted.Render("No projects yet. + makes one, I imports them from Linear."), w)}, nil, 0, 1
	}
	focused := m.focus == PaneMain && m.mode == ModeNormal
	var lines []string
	starts := make([]int, 0, len(rows))
	start, end := 0, 0
	nameW := 0
	for _, r := range rows {
		if r.path != "" {
			nameW = max(nameW, lg.Width(r.ch.Name))
		}
	}
	nameW = min(nameW, max(12, w/3))
	for i, r := range rows {
		if r.path == "" && i > 0 {
			lines = append(lines, "")
		}
		starts = append(starts, len(lines))
		var line string
		switch {
		case r.path == "":
			glyph, name, scope := "◆ ", m.pal.fg(m.pal.title).Bold(true).Render(r.name), ""
			if r.project != nil {
				scope = projectScope(*r.project)
			} else {
				glyph, scope = "◌ ", "no project · + makes one"
			}
			counts := fmt.Sprintf("%d live", r.live)
			if r.hidden > 0 {
				counts += fmt.Sprintf(" · %d archived", r.hidden)
			}
			line = " " + m.pal.fg(m.pal.link).Render(glyph) + name + "  " + muted.Render(scope) + "  " + text.Render(counts)
		case r.ch.Archived != nil:
			line = "   " + faint.Render(fit(archivedLabel(r.ch), nameW+2)) + "  " + muted.Render("archived "+r.ch.Archived.Local().Format("2 Jan"))
		default:
			name := text.Render(fit("# "+r.ch.Name, nameW+2))
			if r.ch.Unread > 0 {
				name = m.pal.fg(m.pal.bright).Bold(true).Render(fit("# "+r.ch.Name, nameW+2))
			}
			status := ""
			if r.ch.Status != "" {
				status = m.statusColor(r.ch.Status).Render(missionStatusGlyph(r.ch.Status)+" ") + text.Render(r.ch.Status)
			}
			line = "   " + name + "  " + fit(status, 14)
			if r.ch.Unread > 0 {
				line += "  " + m.roundPill(fmt.Sprint(r.ch.Unread))
			}
		}
		if r.path != "" && m.projMarks[r.path] {
			line = " " + m.pal.fg(m.pal.warn).Render("■") + " " + cut(line, 3, max(3, lg.Width(line)))
		}
		if i == m.projCur {
			line = m.selected(line, w, focused)
			start, end = len(lines), len(lines)+1
		} else {
			line = fit(line, w)
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", fit(" "+muted.Render("+ new project · I import from Linear · enter open"), w))
	if n := len(m.markedPaths()); n > 0 {
		lines = append(lines, fit(" "+m.pal.fg(m.pal.warn).Render(fmt.Sprintf("■ %d marked", n))+muted.Render(" · A archive or restore · esc clear"), w))
	} else {
		lines = append(lines, fit(" "+muted.Render("space mark · X mark finished · A archive or restore · . show archived"), w))
	}
	return lines, starts, start, end
}

func (m *Model) projectsSub() string {
	live, hidden := 0, 0
	for _, r := range m.projRows() {
		if r.path == "" {
			live, hidden = live+r.live, hidden+r.hidden
		}
	}
	sub := plural(len(m.book.Projects), "project", "projects") + " · " + plural(live, "live channel", "live channels")
	if n := len(m.markedPaths()); n > 0 {
		sub += fmt.Sprintf(" · %d marked", n)
	}
	if m.showArchived {
		sub += fmt.Sprintf(" · %d archived, shown", hidden)
	}
	return sub
}
