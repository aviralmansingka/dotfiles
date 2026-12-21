package main

import (
	"context"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ui/holotable"
)

type holotableProjects struct {
	projects missions.Projects
	records  func() ([]mission.Record, error)
}

func (p holotableProjects) Book(ctx context.Context) (holotable.ProjectBook, error) {
	ps, err := p.projects.MissionProjects(ctx)
	if err != nil {
		return holotable.ProjectBook{}, err
	}
	records, err := p.records()
	if err != nil {
		return holotable.ProjectBook{}, err
	}
	book := holotable.ProjectBook{Projects: ps, Labels: map[string]mission.Labels{}, Status: map[string]string{}}
	for _, r := range records {
		path := "m/" + r.Handle
		book.Labels[path] = r.Mission.Labels
		book.Status[path] = string(r.State.Status)
	}
	return book, nil
}

func holotableProjectSource(vault string, store missionBus) (holotable.Option, bool) {
	st, err := storeOn(vault, store)
	if err != nil {
		return nil, false
	}
	return holotable.WithProjects(holotableProjects{projects: store, records: st.List}), true
}
