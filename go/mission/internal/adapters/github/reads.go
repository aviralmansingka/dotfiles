package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"mission.local/prototype/internal/ports/pulls"
)

type Reads struct {
	BaseURL string
	Token   func(context.Context, string) (string, error)
}

var _ pulls.Reader = Reads{}

func (r Reads) Read(ctx context.Context, repo string, number int) (pulls.Item, error) {
	if !ValidRepo(repo) {
		return pulls.Item{}, errors.New("github: expected owner/repo")
	}
	tok := r.Token
	if tok == nil {
		tok = func(context.Context, string) (string, error) { return token(ctx) }
	}
	key, err := tok(ctx, repo)
	if err != nil {
		return pulls.Item{}, err
	}
	api := rest{ctx: ctx, base: cmp.Or(r.BaseURL, "https://api.github.com"), key: key}
	var issue struct {
		URL         string          `json:"html_url"`
		State       string          `json:"state"`
		PullRequest json.RawMessage `json:"pull_request"`
	}
	if err := api.request("GET", "/repos/"+repo+"/issues/"+strconv.Itoa(number), nil, &issue); err != nil {
		return pulls.Item{}, err
	}
	out := pulls.Item{Repo: repo, Number: number, URL: issue.URL, Closed: issue.State == "closed"}
	if pr := strings.TrimSpace(string(issue.PullRequest)); pr != "" && pr != "null" {
		out.Pull = true
		var pull struct {
			URL      string `json:"html_url"`
			State    string `json:"state"`
			Merged   bool   `json:"merged"`
			MergedAt string `json:"merged_at"`
		}
		if err := api.request("GET", "/repos/"+repo+"/pulls/"+strconv.Itoa(number), nil, &pull); err != nil {
			return pulls.Item{}, err
		}
		if pull.URL != "" {
			out.URL = pull.URL
		}
		if pull.State != "" {
			out.Closed = pull.State == "closed"
		}
		out.Merged = pull.Merged || pull.MergedAt != ""
	}
	return out, nil
}
