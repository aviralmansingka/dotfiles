package githubsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sync"
	"time"
)

type User struct {
	Login string `json:"login"`
}

type Label struct {
	Name string `json:"name"`
}

type Issue struct {
	Number      int       `json:"number"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	State       string    `json:"state"`
	HTMLURL     string    `json:"html_url"`
	User        User      `json:"user"`
	Labels      []Label   `json:"labels"`
	Assignees   []User    `json:"assignees"`
	PullRequest *struct{} `json:"pull_request"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Pull struct {
	Number int  `json:"number"`
	Merged bool `json:"merged"`
	Head   struct {
		SHA string `json:"sha"`
	} `json:"head"`
}

type Comment struct {
	ID   int64  `json:"id"`
	Body string `json:"body"`
	User User   `json:"user"`
}

type Review struct {
	ID    int64  `json:"id"`
	Body  string `json:"body"`
	State string `json:"state"`
	User  User   `json:"user"`
}

type ReviewComment struct {
	ID           int64  `json:"id"`
	Body         string `json:"body"`
	Path         string `json:"path"`
	Line         int    `json:"line"`
	OriginalLine int    `json:"original_line"`
	User         User   `json:"user"`
}

type CheckRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HTMLURL    string `json:"html_url"`
}

type API interface {
	Issues(ctx context.Context, repo string, since time.Time) ([]Issue, error)
	Comments(ctx context.Context, repo string, number int) ([]Comment, error)
	Pull(ctx context.Context, repo string, number int) (Pull, error)
	Reviews(ctx context.Context, repo string, number int) ([]Review, error)
	ReviewComments(ctx context.Context, repo string, number int) ([]ReviewComment, error)
	OpenPulls(ctx context.Context, repo string) ([]Pull, error)
	CheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error)
	CreateComment(ctx context.Context, repo string, number int, body string) (Comment, error)
}

type Client struct {
	Base  string
	Token string
	HTTP  *http.Client

	mu    sync.Mutex
	cache map[string]cached
}

type cached struct {
	etag string
	body []byte
	next string
}

var nextRe = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

func NewClient(token string) *Client {
	return &Client{Base: "https://api.github.com", Token: token, HTTP: http.DefaultClient}
}

func (c *Client) do(ctx context.Context, method, u string, payload any) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.mu.Lock()
	if hit, ok := c.cache[u]; ok && method == http.MethodGet {
		req.Header.Set("If-None-Match", hit.etag)
	}
	c.mu.Unlock()
	return c.HTTP.Do(req)
}

func (c *Client) get(ctx context.Context, u string) ([]byte, string, error) {
	resp, err := c.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	c.mu.Lock()
	defer c.mu.Unlock()
	if resp.StatusCode == http.StatusNotModified {
		hit := c.cache[u]
		return hit.body, hit.next, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("github: GET %s: %s", u, resp.Status)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
	}
	next := ""
	if m := nextRe.FindStringSubmatch(resp.Header.Get("Link")); m != nil {
		next = m[1]
	}
	if etag := resp.Header.Get("ETag"); etag != "" {
		if c.cache == nil {
			c.cache = map[string]cached{}
		}
		c.cache[u] = cached{etag: etag, body: data, next: next}
	}
	return data, next, nil
}

func getAll[T any](ctx context.Context, c *Client, path string) ([]T, error) {
	var all []T
	for u := c.Base + path; u != ""; {
		data, next, err := c.get(ctx, u)
		if err != nil {
			return nil, err
		}
		var page []T
		if err := json.Unmarshal(data, &page); err != nil {
			return nil, fmt.Errorf("github: %s: %w", u, err)
		}
		all, u = append(all, page...), next
	}
	return all, nil
}

func getOne[T any](ctx context.Context, c *Client, path string) (T, error) {
	var out T
	data, _, err := c.get(ctx, c.Base+path)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}

func (c *Client) Issues(ctx context.Context, repo string, since time.Time) ([]Issue, error) {
	q := url.Values{"state": {"all"}, "sort": {"updated"}, "direction": {"asc"}, "per_page": {"100"}, "since": {since.UTC().Format(time.RFC3339)}}
	return getAll[Issue](ctx, c, "/repos/"+repo+"/issues?"+q.Encode())
}

func (c *Client) Comments(ctx context.Context, repo string, number int) ([]Comment, error) {
	return getAll[Comment](ctx, c, fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=100", repo, number))
}

func (c *Client) Pull(ctx context.Context, repo string, number int) (Pull, error) {
	return getOne[Pull](ctx, c, fmt.Sprintf("/repos/%s/pulls/%d", repo, number))
}

func (c *Client) Reviews(ctx context.Context, repo string, number int) ([]Review, error) {
	return getAll[Review](ctx, c, fmt.Sprintf("/repos/%s/pulls/%d/reviews?per_page=100", repo, number))
}

func (c *Client) ReviewComments(ctx context.Context, repo string, number int) ([]ReviewComment, error) {
	return getAll[ReviewComment](ctx, c, fmt.Sprintf("/repos/%s/pulls/%d/comments?per_page=100", repo, number))
}

func (c *Client) OpenPulls(ctx context.Context, repo string) ([]Pull, error) {
	return getAll[Pull](ctx, c, "/repos/"+repo+"/pulls?state=open&per_page=100")
}

func (c *Client) CheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error) {
	page, err := getOne[struct {
		CheckRuns []CheckRun `json:"check_runs"`
	}](ctx, c, fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", repo, sha))
	return page.CheckRuns, err
}

func (c *Client) CreateComment(ctx context.Context, repo string, number int, body string) (Comment, error) {
	var out Comment
	resp, err := c.do(ctx, http.MethodPost, fmt.Sprintf("%s/repos/%s/issues/%d/comments", c.Base, repo, number), map[string]string{"body": body})
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return out, fmt.Errorf("github: comment on %s#%d: %s", repo, number, resp.Status)
	}
	return out, json.NewDecoder(resp.Body).Decode(&out)
}
