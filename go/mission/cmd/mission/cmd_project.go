package main

import (
	"context"

	"mission.local/prototype/internal/domain/mission"
)

func cmdProject(a Args, s *app) (any, error) {
	if s.Projects == nil {
		return nil, mission.Problem("unsupported", "this bus keeps no projects")
	}
	ctx := context.Background()
	switch a.At(1) {
	case "add":
		if a.At(2) == "" || !a.Has("repo") || len(a.Pos) != 3 {
			return nil, mission.Problem("usage", "project add NAME --repo SLUG [--label KEY:VALUE]")
		}
		p := mission.Project{Name: a.At(2), Repo: a.Get("repo"), Label: a.Get("label")}
		if err := s.Projects.PutMissionProject(ctx, p); err != nil {
			return nil, err
		}
		return p, nil
	case "list":
		return s.Projects.MissionProjects(ctx)
	case "rm":
		if len(a.Pos) != 3 {
			return nil, mission.Problem("usage", "project rm NAME")
		}
		return map[string]string{"removed": a.At(2)}, s.Projects.DeleteMissionProject(ctx, a.At(2))
	}
	return nil, mission.Problem("usage", "use project add, project list or project rm")
}
