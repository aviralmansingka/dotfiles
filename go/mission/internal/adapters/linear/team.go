package linear

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
)

var teamUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)

type label struct {
	ID, Name string
	IsGroup  bool
	Parent   node
}

type team struct {
	ID     string
	States connection[node]
	Labels struct {
		Nodes    []label
		PageInfo struct {
			HasNextPage bool
			EndCursor   string
		}
	}
}

const teamQuery = `query Team($filter: TeamFilter!, $state: String!, $after: String) {
  teams(first: 1, filter: $filter) { nodes {
    id
    states(first: 1, filter: {name: {eq: $state}}) { nodes { id } }
    labels(first: 100, after: $after) {
      nodes { id name isGroup parent { id } }
      pageInfo { hasNextPage endCursor }
    }
  } }
}`

func (a api) team(name, state string) (team, error) {
	key := "key"
	if teamUUID.MatchString(name) {
		key = "id"
	}
	vars := fields{"filter": fields{key: fields{"eq": name}}, "state": state}
	var labels []label
	for {
		var data struct{ Teams connection[team] }
		if err := a.query(teamQuery, vars, &data); err != nil {
			return team{}, err
		}
		if len(data.Teams.Nodes) != 1 || data.Teams.Nodes[0].ID == "" {
			return team{}, errors.New("linear: team not found")
		}
		t := data.Teams.Nodes[0]
		if len(t.States.Nodes) != 1 || t.States.Nodes[0].ID == "" {
			return team{}, fmt.Errorf("linear: workflow state %q not found", state)
		}
		if t.Labels.Nodes == nil {
			return team{}, errors.New("linear: missing team labels")
		}
		labels = append(labels, t.Labels.Nodes...)
		page := t.Labels.PageInfo
		if !page.HasNextPage {
			t.Labels.Nodes = labels
			return t, nil
		}
		if page.EndCursor == "" || page.EndCursor == vars["after"] {
			return team{}, errors.New("linear: invalid label cursor")
		}
		vars["after"] = page.EndCursor
	}
}

const createLabel = `mutation Label($input: IssueLabelCreateInput!) {
  issueLabelCreate(input: $input) { success issueLabel { id } }
}`

func (a api) label(t team, name, parent string) (string, error) {
	for _, l := range t.Labels.Nodes {
		if l.Parent.ID == parent && l.IsGroup == (parent == "") && strings.EqualFold(l.Name, name) {
			return l.ID, nil
		}
	}
	input := fields{"teamId": t.ID, "name": name}
	if parent == "" {
		input["isGroup"], input["groupType"] = true, "multiSelect"
	} else {
		input["parentId"] = parent
	}
	created, err := a.mutate("issueLabelCreate", createLabel, fields{"input": input})
	if err != nil {
		return "", err
	}
	if created.IssueLabel.ID == "" {
		return "", errors.New("linear: missing label ID")
	}
	return created.IssueLabel.ID, nil
}

func facetValues(r tracker.Record, key string) []string {
	if key == "state" {
		return []string{r.State}
	}
	var values []string
	seen := map[string]bool{}
	add := func(labels mission.Labels) {
		value := labels[key]
		name := strings.ToLower(value)
		if name != "" && !seen[name] {
			values = append(values, value)
			seen[name] = true
		}
	}
	add(r.Labels)
	for _, step := range r.Steps {
		add(step.Labels)
	}
	return values
}

func (a api) labels(t team, r tracker.Record, previous []string) ([]string, error) {
	facets := []string{"state", "role", "harness", "model", "group"}
	groups := map[string]bool{}
	for _, l := range t.Labels.Nodes {
		key, managed := strings.CutPrefix(strings.ToLower(l.Name), "mission:")
		if l.IsGroup && managed && slices.Contains(facets, key) {
			groups[l.ID] = true
		}
	}
	var ids []string
	for _, id := range previous {
		if !slices.ContainsFunc(t.Labels.Nodes, func(l label) bool { return l.ID == id && groups[l.Parent.ID] }) {
			ids = append(ids, id)
		}
	}
	for _, key := range facets {
		values := facetValues(r, key)
		if len(values) == 0 {
			continue
		}
		parent, err := a.label(t, "mission:"+key, "")
		if err != nil {
			return nil, err
		}
		for _, value := range values {
			id, err := a.label(t, value, parent)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
	}
	return ids, nil
}
