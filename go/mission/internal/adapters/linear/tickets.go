package linear

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
)

const missionTicketsQuery = `query MissionTickets($filter: IssueFilter!, $after: String) {
  issues(first: 100, after: $after, filter: $filter) {
    nodes {
      identifier url title description priority priorityLabel updatedAt
      state { name type position } assignee { displayName } project { id } parent { identifier }
      labels(first: 20) { nodes { name parent { name } } }
    }
    pageInfo { hasNextPage endCursor }
  }
}`

type listedTicket struct {
	Identifier, URL, Title, Description, PriorityLabel string
	Priority                                           float64
	UpdatedAt                                          time.Time
	State                                              workflowState
	Assignee                                           *struct{ DisplayName string }
	Project                                            *node
	Parent                                             *struct{ Identifier string }
	Labels                                             connection[issueLabel]
}

var (
	finishedTypes = []string{"completed", "canceled", "duplicate"}
	ticketOrder   = append([]string{"started", "unstarted", "triage", "backlog"}, finishedTypes...)
)

func (g *Specs) Tickets(ctx context.Context, finished bool) ([]mission.TrackerTicket, error) {
	a, err := g.api(ctx)
	if err != nil {
		return nil, err
	}
	which := "nin"
	if finished {
		which = "in"
	}
	vars := fields{"filter": fields{"team": g.teamFilter(), "state": fields{"type": fields{which: finishedTypes}}}}
	var found []listedTicket
	for {
		var data struct {
			Issues struct {
				Nodes    []listedTicket
				PageInfo struct {
					HasNextPage bool
					EndCursor   string
				}
			}
		}
		if err := a.query(missionTicketsQuery, vars, &data); err != nil {
			return nil, err
		}
		found = append(found, data.Issues.Nodes...)
		page := data.Issues.PageInfo
		if !page.HasNextPage {
			break
		}
		if page.EndCursor == "" || page.EndCursor == vars["after"] {
			return nil, errors.New("linear: invalid ticket cursor")
		}
		vars["after"] = page.EndCursor
	}
	slices.SortStableFunc(found, func(a, b listedTicket) int {
		return cmp.Or(
			cmp.Compare(slices.Index(ticketOrder, a.State.Type), slices.Index(ticketOrder, b.State.Type)),
			cmp.Compare(a.State.Position, b.State.Position),
			strings.Compare(a.State.Name, b.State.Name),
			cmp.Compare(urgency(a.Priority), urgency(b.Priority)),
			b.UpdatedAt.Compare(a.UpdatedAt),
		)
	})
	out := make([]mission.TrackerTicket, 0, len(found))
	for _, it := range found {
		t := mission.TrackerTicket{ID: it.Identifier, URL: it.URL, Title: it.Title, Text: it.Description, State: it.State.Name, Kind: it.State.Type, Updated: it.UpdatedAt}
		if it.Priority > 0 {
			t.Priority = it.PriorityLabel
		}
		if it.Assignee != nil {
			t.Assignee = it.Assignee.DisplayName
		}
		if it.Project != nil {
			t.Project = it.Project.ID
		}
		if it.Parent != nil {
			t.Parent = it.Parent.Identifier
		}
		for _, l := range it.Labels.Nodes {
			if _, ok := managed(l); ok {
				continue
			}
			t.Labels = append(t.Labels, l.Name)
			t.Mission = t.Mission || l.Parent == nil && strings.EqualFold(l.Name, plainMission)
		}
		out = append(out, t)
	}
	return out, nil
}

func urgency(priority float64) float64 {
	if priority == 0 {
		return 5
	}
	return priority
}
