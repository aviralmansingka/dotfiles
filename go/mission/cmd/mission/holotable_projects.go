package main

import (
	"context"
	"errors"

	"mission.local/prototype/internal/adapters/linear"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ui/holotable"
)

type holotableProjects struct {
	projects missions.Projects
	repos    missions.Repos
	trackers missions.TrackerProjects
	records  func() ([]mission.Record, error)
}

func (p holotableProjects) Book(ctx context.Context) (holotable.ProjectBook, error) {
	ps, err := p.projects.MissionProjects(ctx)
	if err != nil {
		return holotable.ProjectBook{}, err
	}
	repos, err := p.repos.MissionRepos(ctx)
	if err != nil {
		return holotable.ProjectBook{}, err
	}
	records, err := p.records()
	if err != nil {
		return holotable.ProjectBook{}, err
	}
	book := holotable.ProjectBook{Projects: ps, Labels: map[string]mission.Labels{}, Status: map[string]string{}}
	for _, r := range repos {
		book.Repos = append(book.Repos, r.Slug)
	}
	for _, r := range records {
		path := "m/" + r.Handle
		book.Labels[path] = r.Facets()
		book.Status[path] = string(r.State.Status)
	}
	return book, nil
}

func (p holotableProjects) Create(ctx context.Context, next mission.Project) error {
	ps, err := p.projects.MissionProjects(ctx)
	if err != nil {
		return err
	}
	if err := mission.CheckNewProject(next, ps); err != nil {
		return err
	}
	return p.projects.PutMissionProject(ctx, next)
}

func (p holotableProjects) TrackerProjects(ctx context.Context) ([]mission.TrackerProject, error) {
	return p.trackers.TrackerProjects(ctx)
}

type linearProjects struct{ repos missions.Repos }

func (l linearProjects) TrackerProjects(ctx context.Context) ([]mission.TrackerProject, error) {
	repos, err := l.repos.MissionRepos(ctx)
	if err != nil {
		return nil, err
	}
	out := []mission.TrackerProject{}
	teams := map[string][]mission.TrackerProject{}
	owned := map[string]bool{}
	for _, r := range repos {
		if r.Tracker == "linear" && r.LinearProject != "" {
			owned[r.LinearProject] = true
		}
	}
	for _, r := range repos {
		if r.Tracker != "linear" {
			continue
		}
		listed, ok := teams[r.LinearTeam]
		if !ok {
			specs, err := specsFor(r)
			if err != nil {
				return nil, err
			}
			lin, ok := specs.(*linear.Specs)
			if !ok {
				return nil, errors.New("linear: no client for " + r.Slug)
			}
			if listed, err = lin.Projects(ctx); err != nil {
				return nil, err
			}
			teams[r.LinearTeam] = listed
		}
		for _, p := range listed {
			switch {
			case r.LinearProject == p.ID:
			case r.LinearProject == "" && !owned[p.ID]:
				p.Label = mission.LinearLabel(p.ID)
			default:
				continue
			}
			p.Repo = r.Slug
			out = append(out, p)
		}
	}
	return out, nil
}

func holotableProjectSource(vault string, store missionBus) (holotable.Option, bool) {
	st, err := storeOn(vault, store)
	if err != nil {
		return nil, false
	}
	trackers, ok := store.(missions.TrackerProjects)
	if !ok {
		trackers = linearProjects{store}
	}
	return holotable.WithProjects(holotableProjects{projects: store, repos: store, trackers: trackers, records: st.List}), true
}
