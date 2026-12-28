package github

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"mission.local/prototype/internal/ports/pulls"
)

type Reads struct {
	BaseURL string
	Token   func(context.Context, string) (string, error)
	Checks  func(context.Context, string) (string, error)
}

var _ pulls.Reader = Reads{}

func (r Reads) api(ctx context.Context, repo string, tok func(context.Context, string) (string, error)) (rest, error) {
	if !ValidRepo(repo) {
		return rest{}, errors.New("github: expected owner/repo")
	}
	if tok == nil {
		tok = func(context.Context, string) (string, error) { return token(ctx) }
	}
	key, err := tok(ctx, repo)
	return rest{ctx: ctx, base: cmp.Or(r.BaseURL, "https://api.github.com") + "/repos/" + repo, key: key}, err
}

type pullPayload struct {
	URL       string `json:"html_url"`
	State     string `json:"state"`
	Merged    bool   `json:"merged"`
	MergedAt  string `json:"merged_at"`
	Mergeable *bool  `json:"mergeable"`
	Head      struct {
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Labels []struct {
		Name string `json:"name"`
	} `json:"labels"`
	AutoMerge json.RawMessage `json:"auto_merge"`
}

func (p pullPayload) into(out *pulls.Item) {
	out.Pull = true
	out.URL = cmp.Or(p.URL, out.URL)
	if p.State != "" {
		out.Closed = p.State == "closed"
	}
	out.Merged = p.Merged || p.MergedAt != ""
}

func present(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s != "" && s != "null"
}

func (r Reads) Read(ctx context.Context, repo string, number int) (pulls.Item, error) {
	api, err := r.api(ctx, repo, r.Token)
	if err != nil {
		return pulls.Item{}, err
	}
	var issue struct {
		URL         string          `json:"html_url"`
		State       string          `json:"state"`
		PullRequest json.RawMessage `json:"pull_request"`
	}
	if err := api.request("GET", "/issues/"+strconv.Itoa(number), nil, &issue); err != nil {
		return pulls.Item{}, err
	}
	out := pulls.Item{Repo: repo, Number: number, URL: issue.URL, Closed: issue.State == "closed"}
	if present(issue.PullRequest) {
		var pull pullPayload
		if err := api.request("GET", "/pulls/"+strconv.Itoa(number), nil, &pull); err != nil {
			return pulls.Item{}, err
		}
		pull.into(&out)
	}
	return out, nil
}

func (r Reads) Look(ctx context.Context, repo string, number int) (pulls.Status, error) {
	api, err := r.api(ctx, repo, r.Token)
	if err != nil {
		return pulls.Status{}, err
	}
	path := "/pulls/" + strconv.Itoa(number)
	var pull pullPayload
	if err := api.request("GET", path, nil, &pull); err != nil {
		return pulls.Status{}, err
	}
	out := pulls.Status{Item: pulls.Item{Repo: repo, Number: number}, Head: pull.Head.SHA, Base: pull.Base.Ref, Queued: present(pull.AutoMerge)}
	pull.into(&out.Item)
	if pull.Mergeable != nil {
		out.Mergeable = pulls.MergeableConflict
		if *pull.Mergeable {
			out.Mergeable = pulls.MergeableClean
		}
	}
	for _, l := range pull.Labels {
		out.Queued = out.Queued || strings.EqualFold(l.Name, "queue") || strings.EqualFold(l.Name, "queued")
	}
	if out.Closed || out.Merged {
		return out, nil
	}
	if err := api.reviews(path, &out); err != nil {
		return pulls.Status{}, err
	}
	tok := r.Token
	if r.Checks != nil {
		tok = r.Checks
	}
	checks, err := r.api(ctx, repo, tok)
	if err == nil {
		err = checks.checks(&out)
	}
	return out, err
}

func (api rest) reviews(path string, out *pulls.Status) error {
	type review struct {
		State  string `json:"state"`
		Commit string `json:"commit_id"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
	}
	all, err := list[review](api, path+"/reviews?")
	if err != nil {
		return err
	}
	latest := map[string]review{}
	for _, rv := range all {
		if rv.State != "COMMENTED" && rv.State != "PENDING" {
			latest[rv.User.Login] = rv
		}
	}
	for _, login := range slices.Sorted(maps.Keys(latest)) {
		switch rv := latest[login]; {
		case rv.State != "CHANGES_REQUESTED":
		case rv.Commit == out.Head:
			out.Changes = append(out.Changes, login)
		default:
			out.Stale = append(out.Stale, login)
		}
	}
	return nil
}

func (api rest) checks(out *pulls.Status) error {
	commit := "/commits/" + out.Head
	seen := 0
	for page := 1; ; page++ {
		var runs struct {
			Total int `json:"total_count"`
			Runs  []struct {
				Name       string `json:"name"`
				Status     string `json:"status"`
				Conclusion string `json:"conclusion"`
			} `json:"check_runs"`
		}
		if err := api.request("GET", commit+"/check-runs?per_page=100&page="+strconv.Itoa(page), nil, &runs); err != nil {
			return err
		}
		for _, run := range runs.Runs {
			switch {
			case run.Status != "completed":
				out.Running = true
			case slices.Contains([]string{"failure", "timed_out", "cancelled", "startup_failure", "action_required"}, run.Conclusion):
				out.Failed = append(out.Failed, run.Name)
			default:
				out.Passed++
			}
		}
		if seen += len(runs.Runs); len(runs.Runs) == 0 || seen >= runs.Total {
			break
		}
	}
	var combined struct {
		Statuses []struct {
			Context string `json:"context"`
			State   string `json:"state"`
		} `json:"statuses"`
	}
	if err := api.request("GET", commit+"/status?per_page=100", nil, &combined); err != nil {
		return err
	}
	for _, st := range combined.Statuses {
		switch st.State {
		case "pending":
			out.Running = true
		case "failure", "error":
			out.Failed = append(out.Failed, st.Context)
		default:
			out.Passed++
		}
	}
	slices.Sort(out.Failed)
	out.Failed = slices.Compact(out.Failed)
	return nil
}
