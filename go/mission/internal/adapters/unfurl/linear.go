package unfurl

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"

	"mission.local/prototype/internal/ports/bus"
)

var linearPath = regexp.MustCompile(`^/[^/]+/issue/([A-Za-z][A-Za-z0-9]*-\d+)(/.*)?$`)

func linearRef(p *url.URL) (string, bool) {
	if p.Host != "linear.app" {
		return "", false
	}
	m := linearPath.FindStringSubmatch(p.Path)
	if m == nil {
		return "", false
	}
	return m[1], true
}

const linearQuery = `query($id: String!) { issue(id: $id) { identifier title priorityLabel state { name } assignee { name } team { name } } }`

type linearReply struct {
	Data struct {
		Issue *struct {
			Identifier    string `json:"identifier"`
			Title         string `json:"title"`
			PriorityLabel string `json:"priorityLabel"`
			State         struct {
				Name string `json:"name"`
			} `json:"state"`
			Assignee *struct {
				Name string `json:"name"`
			} `json:"assignee"`
			Team struct {
				Name string `json:"name"`
			} `json:"team"`
		} `json:"issue"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (r *Resolver) linear(ctx context.Context, raw, id string) (bus.Unfurl, error) {
	body, _ := json.Marshal(map[string]any{"query": linearQuery, "variables": map[string]string{"id": id}})
	h := map[string]string{"Content-Type": "application/json", "Authorization": r.Getenv("LINEAR_API_KEY")}
	var rep linearReply
	if err := r.getJSON(ctx, "POST", "https://api.linear.app/graphql", body, h, &rep); err != nil {
		return bus.Unfurl{}, err
	}
	if len(rep.Errors) > 0 {
		return bus.Unfurl{}, errors.New("linear: " + rep.Errors[0].Message)
	}
	is := rep.Data.Issue
	if is == nil {
		return bus.Unfurl{}, errors.New("linear: no issue " + id)
	}
	u := bus.Unfurl{URL: raw, Kind: bus.UnfurlLinear, Site: "Linear · " + is.Identifier, Title: oneLine(is.Title), State: is.State.Name}
	if is.Team.Name != "" {
		u.Site += " · " + is.Team.Name
	}
	if is.Assignee != nil {
		u.Fields = append(u.Fields, bus.UnfurlField{Key: "assignee", Value: is.Assignee.Name})
	}
	if is.PriorityLabel != "" {
		u.Fields = append(u.Fields, bus.UnfurlField{Key: "priority", Value: is.PriorityLabel})
	}
	return u, nil
}
