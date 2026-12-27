package main

import (
	"context"
	"errors"
	"slices"
	"time"

	"mission.local/prototype/internal/adapters/linear"
	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ui/holotable"
)

func (l linearProjects) TrackerTickets(ctx context.Context, finished bool) ([]mission.TrackerTicket, error) {
	repos, err := l.repos.MissionRepos(ctx)
	if err != nil {
		return nil, err
	}
	repos = slices.DeleteFunc(repos, func(r mission.Repo) bool { return r.Tracker != "linear" })
	owned := map[string]bool{}
	for _, r := range repos {
		if r.LinearProject != "" {
			owned[r.LinearProject] = true
		}
	}
	out := []mission.TrackerTicket{}
	teams := map[string][]mission.TrackerTicket{}
	for _, r := range repos {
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
			if listed, err = lin.Tickets(ctx, finished); err != nil {
				return nil, err
			}
			teams[r.LinearTeam] = listed
		}
		for _, t := range listed {
			if r.LinearProject == t.Project || r.LinearProject == "" && !owned[t.Project] {
				t.Repo = r.Slug
				out = append(out, t)
			}
		}
	}
	return out, nil
}

func ticketSource(b missionBus) missions.TrackerTickets {
	if t, ok := b.(missions.TrackerTickets); ok {
		return t
	}
	return linearProjects{b}
}

func cmdTickets(a Args, s *app) (any, error) {
	if len(a.Pos) > 2 {
		return nil, mission.Problem("usage", "use mission tickets [REPO] [--finished]")
	}
	repo := a.At(1)
	if repo != "" {
		r, err := s.Store.Repo(repo)
		if err != nil {
			return nil, err
		}
		if r.Tracker != "linear" {
			return nil, mission.Problem("usage", "%s is not tracked in Linear", repo)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, err := openBus(ctx)
	if err != nil {
		return nil, err
	}
	defer b.Close()
	list, err := ticketSource(b).TrackerTickets(ctx, a.Has("finished"))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(t mission.TrackerTicket) bool { return repo != "" && t.Repo != repo }), nil
}

func holotableTickets(ctx context.Context, b missionBus) []holotable.Option {
	repos, err := b.MissionRepos(ctx)
	if err != nil || !slices.ContainsFunc(repos, func(r mission.Repo) bool { return r.Tracker == "linear" }) {
		return nil
	}
	return []holotable.Option{holotable.WithTickets(ticketSource(b))}
}
