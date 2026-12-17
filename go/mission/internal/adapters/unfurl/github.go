package unfurl

import (
	"context"
	"fmt"
	"net/url"
	"regexp"

	"mission.local/prototype/internal/ports/bus"
)

type ghRef struct{ owner, repo, kind, number string }

var ghPath = regexp.MustCompile(`^/([^/]+)/([^/]+)/(pull|issues)/(\d+)(/.*)?$`)

func githubRef(p *url.URL) (ghRef, bool) {
	if p.Host != "github.com" && p.Host != "www.github.com" {
		return ghRef{}, false
	}
	m := ghPath.FindStringSubmatch(p.Path)
	if m == nil {
		return ghRef{}, false
	}
	return ghRef{m[1], m[2], m[3], m[4]}, true
}

type ghIssue struct {
	Title       string `json:"title"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	User        struct {
		Login string `json:"login"`
	} `json:"user"`
	PullRequest *struct{} `json:"pull_request"`
	Comments    int       `json:"comments"`
}

type ghPull struct {
	Merged bool `json:"merged"`
	Draft  bool `json:"draft"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type ghChecks struct {
	CheckRuns []struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
	} `json:"check_runs"`
}

type ghReview struct {
	User struct {
		Login string `json:"login"`
	} `json:"user"`
	State string `json:"state"`
}

func (r *Resolver) github(ctx context.Context, raw string, ref ghRef) (bus.Unfurl, error) {
	api := "https://api.github.com/repos/" + ref.owner + "/" + ref.repo + "/"
	h := map[string]string{"Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"}
	if tok := r.Getenv("GITHUB_TOKEN"); tok != "" {
		h["Authorization"] = "Bearer " + tok
	}
	var is ghIssue
	if err := r.getJSON(ctx, "GET", api+"issues/"+ref.number, nil, h, &is); err != nil {
		return bus.Unfurl{}, err
	}
	u := bus.Unfurl{URL: raw, Kind: bus.UnfurlGitHub, Site: fmt.Sprintf("GitHub · %s/%s #%s", ref.owner, ref.repo, ref.number),
		Title: oneLine(is.Title), State: is.State, Author: is.User.Login, Description: "issue"}
	if is.State == "closed" && is.StateReason == "not_planned" {
		u.State = "not planned"
	}
	if is.PullRequest == nil {
		return u, nil
	}
	u.Description = "pull request"
	var pr ghPull
	if err := r.getJSON(ctx, "GET", api+"pulls/"+ref.number, nil, h, &pr); err == nil {
		switch {
		case pr.Merged:
			u.State = "merged"
		case pr.Draft && is.State == "open":
			u.State = "draft"
		}
		var checks ghChecks
		if pr.Head.SHA != "" && r.getJSON(ctx, "GET", api+"commits/"+pr.Head.SHA+"/check-runs", nil, h, &checks) == nil {
			if ci := ciState(checks); ci != "" {
				u.Fields = append(u.Fields, bus.UnfurlField{Key: "ci", Value: ci})
			}
		}
	}
	var reviews []ghReview
	if r.getJSON(ctx, "GET", api+"pulls/"+ref.number+"/reviews", nil, h, &reviews) == nil {
		if rv := reviewState(reviews); rv != "" {
			u.Fields = append(u.Fields, bus.UnfurlField{Key: "review", Value: rv})
		}
	}
	return u, nil
}

func ciState(c ghChecks) string {
	if len(c.CheckRuns) == 0 {
		return ""
	}
	pending := false
	for _, run := range c.CheckRuns {
		switch {
		case run.Status != "completed":
			pending = true
		case run.Conclusion == "failure" || run.Conclusion == "timed_out" || run.Conclusion == "cancelled" || run.Conclusion == "action_required":
			return "failing"
		}
	}
	if pending {
		return "pending"
	}
	return "passing"
}

func reviewState(reviews []ghReview) string {
	last := map[string]string{}
	for _, rv := range reviews {
		if rv.State == "APPROVED" || rv.State == "CHANGES_REQUESTED" || rv.State == "DISMISSED" {
			last[rv.User.Login] = rv.State
		}
	}
	approved := false
	for _, s := range last {
		if s == "CHANGES_REQUESTED" {
			return "changes requested"
		}
		approved = approved || s == "APPROVED"
	}
	if approved {
		return "approved"
	}
	return ""
}
