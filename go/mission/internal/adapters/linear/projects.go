package linear

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
)

const missionProjectsQuery = `query MissionProjects($filter: TeamFilter!, $after: String) {
  teams(first: 1, filter: $filter) { nodes {
    key
    projects(first: 100, after: $after) { nodes { id name status { name type } } pageInfo { hasNextPage endCursor } }
  } }
}`

type projectTeam struct {
	Key      string
	Projects struct {
		Nodes []struct {
			ID, Name string
			Status   struct{ Name, Type string }
		}
		PageInfo struct {
			HasNextPage bool
			EndCursor   string
		}
	}
}

var projectOrder = []string{"started", "planned", "backlog", "paused"}

func (g *Specs) Projects(ctx context.Context) ([]mission.TrackerProject, error) {
	a, err := g.api(ctx)
	if err != nil {
		return nil, err
	}
	vars := fields{"filter": g.teamFilter()}
	found := map[string][]mission.TrackerProject{}
	for {
		var data struct{ Teams connection[projectTeam] }
		if err := a.query(missionProjectsQuery, vars, &data); err != nil {
			return nil, err
		}
		if len(data.Teams.Nodes) != 1 {
			return nil, errors.New("linear: team not found")
		}
		team := data.Teams.Nodes[0]
		for _, p := range team.Projects.Nodes {
			found[p.Status.Type] = append(found[p.Status.Type], mission.TrackerProject{Team: team.Key, ID: p.ID, Name: p.Name, Status: p.Status.Name})
		}
		page := team.Projects.PageInfo
		if !page.HasNextPage {
			break
		}
		if page.EndCursor == "" || page.EndCursor == vars["after"] {
			return nil, errors.New("linear: invalid project cursor")
		}
		vars["after"] = page.EndCursor
	}
	out := []mission.TrackerProject{}
	for _, kind := range projectOrder {
		ps := found[kind]
		slices.SortFunc(ps, func(a, b mission.TrackerProject) int {
			return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		})
		out = append(out, ps...)
	}
	return out, nil
}
