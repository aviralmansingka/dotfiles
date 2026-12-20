package linear

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/tracker"
	"mission.local/prototype/internal/ports/tracker/ticketmd"
)

const endpoint = "https://api.linear.app/graphql"

type Tracker struct {
	mission.Reader
	Team, BaseURL string
	States        map[string]string
}

var defaults = map[mission.MissionStatus]string{
	mission.StatusReady: "Todo", mission.StatusStopped: "Todo",
	mission.StatusRunning: "In Progress", mission.StatusRetrying: "In Progress",
	mission.StatusWaiting: "In Review", mission.StatusSucceeded: "Done",
	mission.StatusFailed: "Canceled", mission.StatusCanceled: "Canceled",
}

type issue struct {
	ID, URL, Description string
	LabelIDs             []string
	Comments             connection[node]
}

func stableID(key string) string {
	sum := sha256.Sum256([]byte(key))
	sum[6] = sum[6]&0x0f | 0x40
	sum[8] = sum[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

const findIssue = `query Find($team: String!, $id: ID!, $comments: [ID!]!) {
  team(id: $team) {
    issues(first: 1, includeArchived: true, filter: {id: {eq: $id}}) { nodes {
      id url description labelIds
      comments(first: 2, filter: {id: {in: $comments}}) { nodes { id } }
    } }
  }
}`

func (a api) find(teamID, id string, comments []string) (issue, error) {
	var data struct {
		Team struct{ Issues connection[issue] }
	}
	if err := a.query(findIssue, fields{"team": teamID, "id": id, "comments": comments}, &data); err != nil {
		return issue{}, err
	}
	nodes := data.Team.Issues.Nodes
	if nodes == nil {
		return issue{}, errors.New("linear: missing issue list")
	}
	if len(nodes) == 0 {
		return issue{}, nil
	}
	if nodes[0].ID != id || nodes[0].URL == "" || nodes[0].LabelIDs == nil || nodes[0].Comments.Nodes == nil {
		return issue{}, errors.New("linear: unexpected or incomplete issue")
	}
	return nodes[0], nil
}

const createIssue = `mutation Create($input: IssueCreateInput!) {
  issueCreate(input: $input) { success issue { id url } }
}`
const updateIssue = `mutation Update($id: String!, $input: IssueUpdateInput!) {
  issueUpdate(id: $id, input: $input) { success }
}`
const createComment = `mutation Comment($input: CommentCreateInput!) {
  commentCreate(input: $input) { success }
}`

func (g *Tracker) Sync(r tracker.Record, e tracker.Event) (*mission.Ticket, error) {
	state := cmp.Or(g.States[r.State], defaults[mission.MissionStatus(r.State)])
	if strings.TrimSpace(g.Team) == "" || state == "" || r.Handle == "" {
		return nil, errors.New("linear: expected team, workflow state and mission handle")
	}
	key := strings.TrimSpace(os.Getenv("LINEAR_API_KEY"))
	if key == "" {
		return nil, errors.New("linear: set LINEAR_API_KEY")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a := api{ctx: ctx, endpoint: cmp.Or(g.BaseURL, endpoint), key: key}
	t, err := a.team(g.Team, state)
	if err != nil {
		return nil, err
	}
	id := stableID("mission:" + t.ID + ":" + r.Handle)
	if r.Ticket != nil && (r.Ticket.Tracker != "linear" || r.Ticket.ID != id) {
		return nil, errors.New("linear: ticket does not match mission and team")
	}
	commentIDs := []string{}
	if e.ID != "" {
		commentIDs = []string{stableID(id + ":repair:" + e.ID), stableID(id + ":event:" + e.ID)}
	}
	it, err := a.find(t.ID, id, commentIDs)
	if err != nil {
		return nil, err
	}
	create := it.ID == ""
	if create && r.Ticket != nil {
		return nil, errors.New("linear: ticket not found in team")
	}
	labels, err := a.labels(t, r, it.LabelIDs)
	if err != nil {
		return nil, err
	}
	body, hash, repair := ticketmd.Render(r, it.Description)
	input := fields{"description": body, "stateId": t.States.Nodes[0].ID, "labelIds": labels}
	if create {
		input["id"], input["teamId"], input["title"] = id, t.ID, "["+r.Handle+"] "+r.Title
		out, err := a.mutate("issueCreate", createIssue, fields{"input": input})
		if err != nil {
			return nil, err
		}
		it = out.Issue
		if it.ID != id || it.URL == "" {
			return nil, errors.New("linear: incomplete issue response")
		}
	}
	for i, text := range []string{repair, ticketmd.Comment(r, e)} {
		if text == "" {
			continue
		}
		comment := fields{"issueId": id, "body": text}
		if e.ID != "" {
			if slices.Contains(it.Comments.Nodes, node{ID: commentIDs[i]}) {
				continue
			}
			comment["id"] = commentIDs[i]
		}
		if _, err := a.mutate("commentCreate", createComment, fields{"input": comment}); err != nil {
			return nil, err
		}
	}
	if !create {
		if _, err := a.mutate("issueUpdate", updateIssue, fields{"id": id, "input": input}); err != nil {
			return nil, err
		}
	}
	return &mission.Ticket{Tracker: "linear", ID: id, URL: it.URL, BlockHash: hash}, nil
}
