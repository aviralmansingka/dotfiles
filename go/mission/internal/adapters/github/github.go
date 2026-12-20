package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/ticketmd"
)

type Tracker struct {
	mission.Reader
	Repo, BaseURL string
}

type label struct{ Name string }
type issue struct {
	Number      int
	URL         string `json:"html_url"`
	Title, Body string
	Comments    int
	Labels      []label
	PullRequest json.RawMessage `json:"pull_request"`
}

var repoName = regexp.MustCompile(`^[a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+$`)

func (api rest) find(r tracker.Record) (issue, error) {
	if r.Ticket != nil {
		n, err := strconv.Atoi(r.Ticket.ID)
		if err != nil || n < 1 || r.Ticket.Tracker != "github" {
			return issue{}, errors.New("github: invalid ticket")
		}
		var found issue
		if err := api.request("GET", "/issues/"+strconv.Itoa(n), nil, &found); err != nil {
			return issue{}, err
		}
		if found.Number != n || found.PullRequest != nil || !strings.EqualFold(found.URL, r.Ticket.URL) {
			return issue{}, errors.New("github: expected a mission issue")
		}
		return found, nil
	}
	issues, err := list[issue](api, "/issues?labels=mission&state=all&")
	if err != nil {
		return issue{}, err
	}
	for _, it := range issues {
		if it.PullRequest == nil && strings.HasPrefix(it.Title, "["+r.Handle+"] ") {
			return it, nil
		}
	}
	return issue{}, nil
}

var colors = map[string]string{
	"state": "1d76db", "role": "0e8a16", "harness": "d93f0b", "model": "fbca04", "group": "006b75",
}

func (api rest) labels(r tracker.Record, previous []label) ([]string, error) {
	wanted := map[string]string{"mission": "5319e7", "state:" + r.State: colors["state"]}
	add := func(labels mission.Labels) {
		for k, color := range colors {
			if v := labels[k]; k != "state" && v != "" {
				wanted[k+":"+v] = color
			}
		}
	}
	add(r.Labels)
	for _, step := range r.Steps {
		add(step.Labels)
	}
	known, err := list[label](api, "/labels?")
	if err != nil {
		return nil, err
	}
	present := map[string]bool{}
	for _, l := range known {
		present[strings.ToLower(l.Name)] = true
	}
	names := slices.Sorted(maps.Keys(wanted))
	for _, name := range names {
		if present[strings.ToLower(name)] {
			continue
		}
		if err := api.request("POST", "/labels", map[string]string{"name": name, "color": wanted[name]}, nil); err != nil {
			return nil, err
		}
		present[strings.ToLower(name)] = true
	}
	for _, l := range previous {
		name := strings.ToLower(l.Name)
		key, _, facet := strings.Cut(name, ":")
		if name != "mission" && (!facet || colors[key] == "") {
			names = append(names, l.Name)
		}
	}
	return names, nil
}

func (api rest) comments(path string, count int, eventID, repair, event string) error {
	if repair == "" && event == "" {
		return nil
	}
	type comment struct{ Body string }
	var previous []comment
	if count > 0 && eventID != "" {
		var err error
		previous, err = list[comment](api, path+"?")
		if err != nil {
			return err
		}
	}
	for i, text := range []string{repair, event} {
		if text == "" {
			continue
		}
		if eventID != "" {
			marker := "<!-- mission:event " + mission.Digest([]byte(strconv.Itoa(i)+":"+eventID)) + " -->"
			if slices.ContainsFunc(previous, func(c comment) bool { return strings.Contains(c.Body, marker) }) {
				continue
			}
			text += "\n\n" + marker
		}
		if err := api.request("POST", path, map[string]string{"body": text}, nil); err != nil {
			return err
		}
	}
	return nil
}

func ValidRepo(repo string) bool {
	return repoName.MatchString(repo) && !strings.HasSuffix(repo, "/.") && !strings.HasSuffix(repo, "/..")
}

func (g *Tracker) Sync(r tracker.Record, e tracker.Event) (*mission.Ticket, error) {
	if !ValidRepo(g.Repo) {
		return nil, errors.New("github: expected owner/repo")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	key, err := token(ctx)
	if err != nil {
		return nil, err
	}
	api := rest{ctx: ctx, base: cmp.Or(g.BaseURL, "https://api.github.com") + "/repos/" + g.Repo, key: key}
	it, err := api.find(r)
	if err != nil {
		return nil, err
	}
	labels, err := api.labels(r, it.Labels)
	if err != nil {
		return nil, err
	}
	body, hash, repair := ticketmd.Render(r, it.Body)
	state := "open"
	switch mission.MissionStatus(r.State) {
	case mission.StatusSucceeded, mission.StatusFailed, mission.StatusCanceled:
		state = "closed"
	}
	fields := map[string]any{"body": body, "labels": labels}
	create := it.Number == 0
	if create {
		fields["title"] = "[" + r.Handle + "] " + r.Title
		if err := api.request("POST", "/issues", fields, &it); err != nil {
			return nil, err
		}
		if it.Number < 1 || it.URL == "" {
			return nil, errors.New("github: incomplete issue response")
		}
	}
	id := strconv.Itoa(it.Number)
	path := "/issues/" + id
	if err := api.comments(path+"/comments", it.Comments, e.ID, repair, ticketmd.Comment(r, e)); err != nil {
		return nil, err
	}
	if !create || state == "closed" {
		if create {
			fields = map[string]any{}
		}
		fields["state"] = state
		if err := api.request("PATCH", path, fields, nil); err != nil {
			return nil, err
		}
	}
	return &mission.Ticket{Tracker: "github", ID: id, URL: it.URL, BlockHash: hash}, nil
}
