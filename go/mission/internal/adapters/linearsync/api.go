package linearsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type User struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

type Comment struct {
	ID   string `json:"id"`
	Body string `json:"body"`
	User *User  `json:"user"`
}

type Issue struct {
	ID            string
	Identifier    string
	Title         string
	Description   string
	URL           string
	PriorityLabel string
	State         string
	Team          string
	ProjectID     string
	Project       string
	Creator       *User
	Assignee      *User
	Labels        []string
	UpdatedAt     time.Time
	Comments      []Comment
}

type NewIssue struct {
	TeamID      string
	ProjectID   string
	Title       string
	Description string
}

type API interface {
	Issues(ctx context.Context, team string, since time.Time) ([]Issue, error)
	TeamID(ctx context.Context, key string) (string, error)
	CreateIssue(ctx context.Context, in NewIssue) (Issue, error)
	CreateComment(ctx context.Context, issueID, body string) (Comment, error)
	CreateReaction(ctx context.Context, commentID, emoji string) (string, error)
	DeleteReaction(ctx context.Context, id string) error
}

type Client struct {
	Endpoint string
	Key      string
	HTTP     *http.Client
}

func authorization(key string) string {
	if strings.HasPrefix(key, "lin_api_") || strings.HasPrefix(key, "Bearer ") {
		return key
	}
	return "Bearer " + key
}

func NewClient(key string) *Client {
	return &Client{Endpoint: "https://api.linear.app/graphql", Key: key, HTTP: http.DefaultClient}
}

func (c *Client) query(ctx context.Context, query string, vars map[string]any, data any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authorization(c.Key))
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("linear: HTTP %d", resp.StatusCode)
	}
	var result struct {
		Data   json.RawMessage
		Errors []struct{ Message string }
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return errors.New("linear: invalid GraphQL response")
	}
	if len(result.Errors) > 0 {
		return fmt.Errorf("linear: %s", result.Errors[0].Message)
	}
	return json.Unmarshal(result.Data, data)
}

const issueFields = `id identifier title description url priorityLabel updatedAt
  state { type } team { key } project { id name }
  creator { id name displayName } assignee { id name displayName }
  labels(first: 50) { nodes { name } }
  comments(first: 100) { nodes { id body user { id name displayName } } }`

type wireIssue struct {
	ID, Identifier, Title, Description, URL, PriorityLabel string
	UpdatedAt                                              time.Time
	State                                                  struct{ Type string }
	Team                                                   struct{ Key string }
	Project                                                *struct{ ID, Name string }
	Creator, Assignee                                      *User
	Labels                                                 struct{ Nodes []struct{ Name string } }
	Comments                                               struct{ Nodes []Comment }
}

func (w wireIssue) issue() Issue {
	is := Issue{ID: w.ID, Identifier: w.Identifier, Title: w.Title, Description: w.Description, URL: w.URL, PriorityLabel: w.PriorityLabel,
		State: w.State.Type, Team: w.Team.Key, Creator: w.Creator, Assignee: w.Assignee, UpdatedAt: w.UpdatedAt, Comments: w.Comments.Nodes}
	if w.Project != nil {
		is.ProjectID, is.Project = w.Project.ID, w.Project.Name
	}
	for _, l := range w.Labels.Nodes {
		is.Labels = append(is.Labels, l.Name)
	}
	return is
}

const issuesQuery = `query Issues($team: String!, $since: DateTimeOrDuration!, $after: String) {
  issues(first: 50, after: $after, orderBy: updatedAt, filter: {team: {key: {eq: $team}}, updatedAt: {gte: $since}}) {
    nodes { ` + issueFields + ` }
    pageInfo { hasNextPage endCursor }
  }
}`

func (c *Client) Issues(ctx context.Context, team string, since time.Time) ([]Issue, error) {
	vars := map[string]any{"team": team, "since": since.UTC().Format(time.RFC3339Nano)}
	var out []Issue
	for {
		var data struct {
			Issues struct {
				Nodes    []wireIssue
				PageInfo struct {
					HasNextPage bool
					EndCursor   string
				}
			}
		}
		if err := c.query(ctx, issuesQuery, vars, &data); err != nil {
			return nil, err
		}
		for _, w := range data.Issues.Nodes {
			out = append(out, w.issue())
		}
		if !data.Issues.PageInfo.HasNextPage || data.Issues.PageInfo.EndCursor == "" {
			return out, nil
		}
		vars["after"] = data.Issues.PageInfo.EndCursor
	}
}

func (c *Client) TeamID(ctx context.Context, key string) (string, error) {
	var data struct {
		Teams struct{ Nodes []struct{ ID string } }
	}
	if err := c.query(ctx, `query Team($key: String!) { teams(filter: {key: {eq: $key}}) { nodes { id } } }`, map[string]any{"key": key}, &data); err != nil {
		return "", err
	}
	if len(data.Teams.Nodes) != 1 {
		return "", fmt.Errorf("linear: team %s not found", key)
	}
	return data.Teams.Nodes[0].ID, nil
}

func (c *Client) CreateIssue(ctx context.Context, in NewIssue) (Issue, error) {
	input := map[string]any{"teamId": in.TeamID, "title": in.Title, "description": in.Description}
	if in.ProjectID != "" {
		input["projectId"] = in.ProjectID
	}
	var data struct{ IssueCreate struct{ Issue wireIssue } }
	err := c.query(ctx, `mutation Create($input: IssueCreateInput!) { issueCreate(input: $input) { issue { `+issueFields+` } } }`,
		map[string]any{"input": input}, &data)
	return data.IssueCreate.Issue.issue(), err
}

func (c *Client) CreateComment(ctx context.Context, issueID, body string) (Comment, error) {
	var data struct{ CommentCreate struct{ Comment Comment } }
	err := c.query(ctx, `mutation Comment($input: CommentCreateInput!) { commentCreate(input: $input) { comment { id body } } }`,
		map[string]any{"input": map[string]any{"issueId": issueID, "body": body}}, &data)
	return data.CommentCreate.Comment, err
}

func (c *Client) CreateReaction(ctx context.Context, commentID, emoji string) (string, error) {
	var data struct {
		ReactionCreate struct{ Reaction struct{ ID string } }
	}
	err := c.query(ctx, `mutation React($input: ReactionCreateInput!) { reactionCreate(input: $input) { reaction { id } } }`,
		map[string]any{"input": map[string]any{"commentId": commentID, "emoji": emoji}}, &data)
	return data.ReactionCreate.Reaction.ID, err
}

func (c *Client) DeleteReaction(ctx context.Context, id string) error {
	var data struct{ ReactionDelete struct{ Success bool } }
	if err := c.query(ctx, `mutation Unreact($id: String!) { reactionDelete(id: $id) { success } }`, map[string]any{"id": id}, &data); err != nil {
		return err
	}
	if !data.ReactionDelete.Success {
		return fmt.Errorf("linear: reactionDelete %s failed", id)
	}
	return nil
}
