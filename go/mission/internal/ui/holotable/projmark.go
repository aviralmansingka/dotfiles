package holotable

import (
	"mission.local/prototype/internal/domain/mission"
)

func (m *Model) markedPaths() []string {
	var out []string
	for _, r := range m.projRows() {
		if r.path != "" && m.projMarks[r.path] {
			out = append(out, r.path)
		}
	}
	return out
}

func (m *Model) sectionPaths(section string) []string {
	var live, archived []string
	for _, r := range m.projRows() {
		switch {
		case r.path == "" || r.section != section:
		case r.ch.Archived == nil:
			live = append(live, r.path)
		default:
			archived = append(archived, r.path)
		}
	}
	if len(live) > 0 {
		return live
	}
	return archived
}

func (m *Model) setMarks(paths []string, on bool) {
	if m.projMarks == nil {
		m.projMarks = map[string]bool{}
	}
	for _, p := range paths {
		if on {
			m.projMarks[p] = true
		} else {
			delete(m.projMarks, p)
		}
	}
}

func (m *Model) toggleMark() {
	r, ok := m.projRow()
	if !ok {
		return
	}
	if r.path != "" {
		m.setMarks([]string{r.path}, !m.projMarks[r.path])
		m.moveProj(1)
		return
	}
	paths := m.sectionPaths(r.section)
	if len(paths) == 0 {
		m.flash = r.name + " has no channels to mark"
		return
	}
	all := true
	for _, p := range paths {
		all = all && m.projMarks[p]
	}
	m.setMarks(paths, !all)
}

func (m *Model) markFinished() {
	var done []string
	for _, r := range m.projRows() {
		if r.path != "" && r.ch.Archived == nil && mission.MissionStatus(r.ch.Status).Finished() {
			done = append(done, r.path)
		}
	}
	if len(done) == 0 {
		m.flash = "no finished mission has a live channel"
		return
	}
	m.setMarks(done, true)
	m.flash = "marked " + plural(len(done), "finished mission", "finished missions") + " · space A archives"
}
