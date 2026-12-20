package missions

import (
	"mission.local/prototype/internal/domain/mission"
)

func (s App) Create(m mission.Mission) (mission.Record, error) {
	var rec mission.Record
	mission.NormalizeMission(&m)
	if e := mission.Validate(m); e != nil {
		return rec, e
	}
	if e := s.selectTracker(m.Repo); e != nil {
		return rec, e
	}
	m.ID = mission.UID("mission-")
	m.Schema = 1
	m.Created = mission.Now()
	if m.Body == "" {
		m.Body = "# " + m.Title + "\n\n## Goal\n" + m.Goal + "\n\nStep instructions, acceptance criteria and checks are defined in frontmatter.\n"
	}
	events := []mission.PendingSync{{ID: m.ID + "/define", Kind: "define"}}
	var queue []mission.PendingSync
	if s.Mirror != nil {
		queue = events
	}
	rec, err := s.Repo.CreateQueued(m, queue)
	if err == nil {
		s.syncTracker(&rec, events)
	}
	return rec, err
}
