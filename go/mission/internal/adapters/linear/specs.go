package linear

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions"
	"mission.local/prototype/internal/ports/missions/specmd"
)

const (
	plainMission = "mission"
	groupPrefix  = "mission:"
	stateGroup   = groupPrefix + "state"
)

type Specs struct {
	Team, BaseURL, Owner, ProjectID string
	States                          map[string]string
	Key                             func(context.Context) (string, error)
}

var _ missions.Specs = (*Specs)(nil)

type workflowState struct {
	ID, Name, Type string
	Position       float64
}

type specTeam struct {
	ID     string
	States connection[workflowState]
	Labels struct {
		Nodes    []label
		PageInfo struct {
			HasNextPage bool
			EndCursor   string
		}
	}
}

type issueLabel struct {
	ID, Name string
	Parent   *struct{ ID, Name string }
}

type linIssue struct {
	ID, Identifier, URL, Title, Description string
	UpdatedAt                               time.Time
	SubIssueSortOrder                       float64
	State                                   workflowState
	Assignee, Project                       *node
	Labels                                  connection[issueLabel]
	Parent                                  *struct {
		ID     string
		Labels connection[issueLabel]
	}
	Children connection[linIssue]
}

type linComment struct {
	ID, Body  string
	CreatedAt time.Time
	User      *struct{ ID, DisplayName string }
	BotActor  *node
}

const issueFields = `id identifier url title description updatedAt subIssueSortOrder
      state { id name type } assignee { id } labels { nodes { id name parent { id name } } }`

const missionTeamQuery = `query MissionTeam($filter: TeamFilter!, $after: String) {
  teams(first: 1, filter: $filter) { nodes {
    id
    states { nodes { id name type position } }
    labels(first: 250, after: $after) { nodes { id name isGroup parent { id } } pageInfo { hasNextPage endCursor } }
  } }
}`

const missionIssueQuery = `query MissionIssue($team: String!, $id: ID!) {
  team(id: $team) { issues(first: 1, includeArchived: true, filter: {id: {eq: $id}}) { nodes {
    ` + issueFields + `
    project { id }
    children(first: 250, includeArchived: true) { nodes { ` + issueFields + ` } }
  } } }
}`

const missionCommentsQuery = `query MissionComments($id: String!, $since: DateTimeOrDuration!) {
  issue(id: $id) { comments(first: 250, filter: {createdAt: {gt: $since}}) { nodes {
    id body createdAt user { id displayName } botActor { id }
  } } }
}`

const missionChangedQuery = `query MissionChanged($filter: IssueFilter!, $after: String) {
  issues(first: 100, after: $after, includeArchived: true, filter: $filter) {
    nodes { id labels { nodes { id name } } parent { id labels { nodes { id name } } } }
    pageInfo { hasNextPage endCursor }
  }
}`

const missionIssueCreate = `mutation MissionIssueCreate($input: IssueCreateInput!) {
  issueCreate(input: $input) { success issue { id url } }
}`

const missionIssueUpdate = `mutation MissionIssueUpdate($id: String!, $input: IssueUpdateInput!) {
  issueUpdate(id: $id, input: $input) { success }
}`

const missionCommentCreate = `mutation MissionCommentCreate($input: CommentCreateInput!) {
  commentCreate(input: $input) { success }
}`

const missionCommentUpdate = `mutation MissionCommentUpdate($id: String!, $input: CommentUpdateInput!) {
  commentUpdate(id: $id, input: $input) { success }
}`

func (g *Specs) api(ctx context.Context) (api, error) {
	key := g.Key
	if key == nil {
		key = func(context.Context) (string, error) {
			if k := strings.TrimSpace(os.Getenv("LINEAR_API_KEY")); k != "" {
				return k, nil
			}
			return "", fmt.Errorf("linear: set LINEAR_API_KEY: %w", missions.ErrNoLogin)
		}
	}
	k, err := key(ctx)
	if err != nil {
		return api{}, err
	}
	return api{ctx: ctx, endpoint: cmp.Or(g.BaseURL, endpoint), key: k}, nil
}

type session struct {
	api
	team specTeam
	spec *Specs
}

func (g *Specs) teamFilter() fields {
	key := "key"
	if teamUUID.MatchString(g.Team) {
		key = "id"
	}
	return fields{key: fields{"eq": g.Team}}
}

func (g *Specs) open(ctx context.Context) (*session, error) {
	if strings.TrimSpace(g.Team) == "" {
		return nil, errors.New("linear: expected a team")
	}
	a, err := g.api(ctx)
	if err != nil {
		return nil, err
	}
	vars := fields{"filter": g.teamFilter()}
	var t specTeam
	for {
		var data struct{ Teams connection[specTeam] }
		if err := a.query(missionTeamQuery, vars, &data); err != nil {
			return nil, err
		}
		if len(data.Teams.Nodes) != 1 || data.Teams.Nodes[0].ID == "" {
			return nil, errors.New("linear: team not found")
		}
		page := data.Teams.Nodes[0]
		t.ID, t.States = page.ID, page.States
		t.Labels.Nodes = append(t.Labels.Nodes, page.Labels.Nodes...)
		if !page.Labels.PageInfo.HasNextPage {
			break
		}
		if page.Labels.PageInfo.EndCursor == "" || page.Labels.PageInfo.EndCursor == vars["after"] {
			return nil, errors.New("linear: invalid label cursor")
		}
		vars["after"] = page.Labels.PageInfo.EndCursor
	}
	slices.SortStableFunc(t.States.Nodes, func(a, b workflowState) int { return cmp.Compare(a.Position, b.Position) })
	return &session{api: a, team: t, spec: g}, nil
}

func (s *session) groupLabel(key, value string) (string, error) {
	parent, err := s.ensure(groupPrefix+key, "", true)
	if err != nil {
		return "", err
	}
	return s.ensure(value, parent, false)
}

func (s *session) ensure(name, parent string, group bool) (string, error) {
	for _, l := range s.team.Labels.Nodes {
		if l.Parent.ID == parent && l.IsGroup == group && strings.EqualFold(l.Name, name) {
			return l.ID, nil
		}
	}
	input := fields{"teamId": s.team.ID, "name": name}
	if group {
		input["isGroup"], input["groupType"] = true, "multiSelect"
	}
	if parent != "" {
		input["parentId"] = parent
	}
	created, err := s.mutate("issueLabelCreate", createLabel, fields{"input": input})
	if err != nil {
		return "", err
	}
	if created.IssueLabel.ID == "" {
		return "", errors.New("linear: missing label ID")
	}
	l := label{ID: created.IssueLabel.ID, Name: name, IsGroup: group}
	l.Parent.ID = parent
	s.team.Labels.Nodes = append(s.team.Labels.Nodes, l)
	return l.ID, nil
}

func managed(l issueLabel) (key string, ok bool) {
	if l.Parent == nil {
		return "", false
	}
	return strings.CutPrefix(strings.ToLower(l.Parent.Name), groupPrefix)
}

func facetsOf(it linIssue) mission.Labels {
	out := mission.Labels{}
	for _, l := range it.Labels.Nodes {
		if k, ok := managed(l); ok && k != "state" {
			out[k] = l.Name
		}
	}
	return out
}

func (s *session) specLabels(it *linIssue, facetLabels mission.Labels, plain bool) ([]string, error) {
	ids := []string{}
	if it != nil {
		for _, l := range it.Labels.Nodes {
			k, ok := managed(l)
			keep := ok && k == "state" || !ok && !strings.EqualFold(l.Name, plainMission)
			if keep {
				ids = append(ids, l.ID)
			}
		}
	}
	if plain {
		id, err := s.ensure(plainMission, "", false)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	for k, v := range facetLabels {
		id, err := s.groupLabel(k, v)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func labelIDs(it linIssue) []string {
	var ids []string
	for _, l := range it.Labels.Nodes {
		ids = append(ids, l.ID)
	}
	slices.Sort(ids)
	return ids
}

func (s *session) issue(id string) (*linIssue, error) {
	var data struct {
		Team struct{ Issues connection[linIssue] }
	}
	if err := s.query(missionIssueQuery, fields{"team": s.team.ID, "id": id}, &data); err != nil {
		return nil, err
	}
	if len(data.Team.Issues.Nodes) == 0 {
		return nil, nil
	}
	it := data.Team.Issues.Nodes[0]
	if it.ID != id || it.URL == "" {
		return nil, errors.New("linear: unexpected or incomplete issue")
	}
	slices.SortStableFunc(it.Children.Nodes, func(a, b linIssue) int { return cmp.Compare(a.SubIssueSortOrder, b.SubIssueSortOrder) })
	return &it, nil
}

func (s *session) stateOfType(kind, name string) string {
	for _, st := range s.team.States.Nodes {
		if name != "" && strings.EqualFold(st.Name, name) {
			return st.ID
		}
	}
	for _, st := range s.team.States.Nodes {
		if st.Type == kind {
			return st.ID
		}
	}
	if kind == "backlog" {
		return s.stateOfType("unstarted", "")
	}
	return ""
}

var missionTypes = map[string]string{
	"ready": "unstarted", "stopped": "unstarted", "running": "started", "parked": "started", "retrying": "started", "waiting": "started", "merging": "started",
}

var stepTypes = map[string]string{
	"pending": "unstarted", "running": "started", "failed": "unstarted", "needs_changes": "unstarted",
}

var checkpointStates = map[string][2]string{
	"not_reached": {"backlog", ""}, "pending": {"started", "In Review"}, "changes_requested": {"unstarted", ""}, "invalidated": {"backlog", ""},
}

func (s *session) stateFor(v missions.ItemView) string {
	switch {
	case v.Closed && v.Reason == missions.NotPlanned:
		return s.stateOfType("canceled", "")
	case v.Closed:
		return s.stateOfType("completed", "")
	case v.State == "":
		return ""
	case v.Key == "":
		name := cmp.Or(s.spec.States[v.State], defaults[mission.MissionStatus(v.State)])
		return s.stateOfType(missionTypes[v.State], name)
	case strings.HasPrefix(v.Key, "C"):
		c := checkpointStates[v.State]
		return s.stateOfType(cmp.Or(c[0], "unstarted"), c[1])
	default:
		return s.stateOfType(cmp.Or(stepTypes[v.State], "unstarted"), "")
	}
}

var untouched = []string{string(mission.StatusReady), string(mission.StepPending), string(mission.CheckpointNotReached)}

func (s *session) leave(v missions.ItemView, it linIssue, adopted bool) bool {
	if closed, _ := closedReason(it.State); closed || v.Closed {
		return false
	}
	shown := s.item(v.Key, it).State
	return shown == v.State || adopted && shown == "" && !v.Assign && slices.Contains(untouched, v.State)
}

func closedReason(st workflowState) (bool, string) {
	switch st.Type {
	case "completed":
		return true, missions.Completed
	case "canceled":
		return true, missions.NotPlanned
	}
	return false, ""
}

func (g *Specs) Publish(ctx context.Context, sp missions.Spec, t *mission.Ticket) (mission.Ticket, error) {
	s, err := g.open(ctx)
	if err != nil {
		return mission.Ticket{}, err
	}
	id := stableID("mission:" + s.team.ID + ":" + sp.Handle)
	if t != nil && (t.Tracker != "linear" || t.ID != id && !t.Adopted) {
		return mission.Ticket{}, errors.New("linear: ticket does not match mission and team")
	}
	adopted := t != nil && t.Adopted
	if adopted {
		id = t.ID
	}
	parent, err := s.issue(id)
	if err != nil {
		return mission.Ticket{}, err
	}
	page := specmd.MissionPage(sp.Mission)
	if adopted && parent == nil {
		return mission.Ticket{}, fmt.Errorf("linear: issue %s is not in team %s", id, g.Team)
	}
	if adopted && specmd.SameText(specmd.Page{Title: parent.Title, Body: parent.Description}, sp.Mission) {
		page.Body = parent.Description
	}
	labels, err := s.specLabels(parent, page.Labels, true)
	if err != nil {
		return mission.Ticket{}, err
	}
	input := fields{"title": page.Title, "description": page.Body, "labelIds": labels}
	url := ""
	if parent == nil {
		input["id"], input["teamId"], input["stateId"] = id, s.team.ID, s.stateOfType("unstarted", "")
		if g.ProjectID != "" {
			input["projectId"] = g.ProjectID
		}
		out, err := s.mutate("issueCreate", missionIssueCreate, fields{"input": input})
		if err != nil {
			return mission.Ticket{}, err
		}
		if out.Issue.ID != id || out.Issue.URL == "" {
			return mission.Ticket{}, errors.New("linear: incomplete issue response")
		}
		url = out.Issue.URL
		parent = &linIssue{ID: id, URL: url}
	} else {
		url = parent.URL
		if parent.Title != page.Title || parent.Description != page.Body || !slices.Equal(labelIDs(*parent), labels) {
			if _, err := s.mutate("issueUpdate", missionIssueUpdate, fields{"id": id, "input": input}); err != nil {
				return mission.Ticket{}, err
			}
		}
	}
	kids := parent.Children.Nodes
	used := map[string]bool{}
	for i, e := range specmd.Layout(sp.Mission) {
		_, title := specmd.Key(e.Page.Title)
		var found *linIssue
		for _, match := range []func(linIssue) bool{
			func(c linIssue) bool { k, _ := specmd.Key(c.Title); return k == e.Key },
			func(c linIssue) bool {
				k, rest := specmd.Key(c.Title)
				return k == "" && strings.EqualFold(rest, title)
			},
		} {
			if j := slices.IndexFunc(kids, func(c linIssue) bool { return !used[c.ID] && match(c) }); j >= 0 && found == nil {
				found = &kids[j]
				used[found.ID] = true
			}
		}
		labels, err := s.specLabels(found, e.Page.Labels, false)
		if err != nil {
			return mission.Ticket{}, err
		}
		in := fields{"title": e.Page.Title, "description": e.Page.Body, "labelIds": labels, "subIssueSortOrder": float64(i + 1)}
		if found == nil {
			in["id"], in["teamId"], in["parentId"] = stableID(id+":"+e.Key), s.team.ID, id
			in["stateId"] = s.stateOfType("unstarted", "")
			if e.Checkpoint {
				in["stateId"] = s.stateOfType("backlog", "")
			}
			if _, err := s.mutate("issueCreate", missionIssueCreate, fields{"input": in}); err != nil {
				return mission.Ticket{}, err
			}
			continue
		}
		changed := found.Title != e.Page.Title || found.Description != e.Page.Body || !slices.Equal(labelIDs(*found), labels) || found.SubIssueSortOrder != float64(i+1)
		if found.State.Type == "canceled" {
			in["stateId"], changed = s.stateOfType("unstarted", ""), true
		}
		if changed {
			if _, err := s.mutate("issueUpdate", missionIssueUpdate, fields{"id": found.ID, "input": in}); err != nil {
				return mission.Ticket{}, err
			}
		}
	}
	for _, c := range kids {
		if k, _ := specmd.Key(c.Title); k != "" && !used[c.ID] && c.State.Type != "canceled" {
			if _, err := s.mutate("issueUpdate", missionIssueUpdate, fields{"id": c.ID, "input": fields{"stateId": s.stateOfType("canceled", "")}}); err != nil {
				return mission.Ticket{}, err
			}
		}
	}
	return mission.Ticket{Tracker: "linear", ID: id, URL: url, BlockHash: specmd.Hash(sp.Mission), Adopted: adopted}, nil
}

func (s *session) item(key string, it linIssue) missions.Item {
	closed, reason := closedReason(it.State)
	state := ""
	for _, l := range it.Labels.Nodes {
		if k, ok := managed(l); ok && k == "state" {
			state = l.Name
		}
	}
	assigned := s.spec.Owner != "" && it.Assignee != nil && it.Assignee.ID == s.spec.Owner
	return missions.Item{Key: key, Ref: it.ID, URL: it.URL, State: state, Closed: closed, Reason: reason, Assigned: assigned, UpdatedAt: it.UpdatedAt}
}

func (s *session) parent(t mission.Ticket) (*linIssue, error) {
	if t.Tracker != "linear" {
		return nil, fmt.Errorf("linear: ticket belongs to %s", t.Tracker)
	}
	it, err := s.issue(t.ID)
	if err != nil {
		return nil, err
	}
	if it == nil {
		return nil, fmt.Errorf("linear: issue %s is not in team %s", t.ID, s.spec.Team)
	}
	return it, nil
}

func (g *Specs) Fetch(ctx context.Context, t mission.Ticket, since time.Time) (missions.Snapshot, error) {
	var snap missions.Snapshot
	s, err := g.open(ctx)
	if err != nil {
		return snap, err
	}
	parent, err := s.parent(t)
	if err != nil {
		return snap, err
	}
	snap.Name = parent.Identifier
	if parent.Project != nil {
		snap.Project = parent.Project.ID
	}
	var m mission.Mission
	specmd.ParseMission(specmd.Page{Title: parent.Title, Body: parent.Description, Labels: facetsOf(*parent)}, &m)
	snap.Items = append(snap.Items, s.item("", *parent))
	for _, c := range parent.Children.Nodes {
		key, _ := specmd.Key(c.Title)
		removed := c.State.Type == "canceled"
		p := specmd.Page{Title: c.Title, Body: c.Description, Labels: facetsOf(c)}
		itemKey := key
		if key == "" {
			itemKey = c.Identifier
		}
		snap.Items = append(snap.Items, s.item(itemKey, c))
		if removed {
			continue
		}
		if strings.HasPrefix(key, "C") {
			m.Checkpoints = append(m.Checkpoints, specmd.ParseCheckpoint(p))
		} else {
			m.Steps = append(m.Steps, specmd.ParseStep(p))
		}
	}
	snap.Spec = missions.Spec{Mission: m}
	if since.IsZero() {
		return snap, nil
	}
	for _, it := range snap.Items {
		cs, err := s.comments(it.Ref, since)
		if err != nil {
			return snap, err
		}
		for _, c := range cs {
			if c.BotActor != nil || strings.Contains(c.Body, "<!-- mission:note ") || c.User == nil {
				continue
			}
			snap.Comments = append(snap.Comments, missions.Comment{Item: it.Key, ID: c.ID, Author: c.User.DisplayName, Body: c.Body, At: c.CreatedAt})
		}
	}
	return snap, nil
}

func (s *session) comments(issue string, since time.Time) ([]linComment, error) {
	var data struct {
		Issue struct{ Comments connection[linComment] }
	}
	if err := s.query(missionCommentsQuery, fields{"id": issue, "since": since.UTC().Format(time.RFC3339)}, &data); err != nil {
		return nil, err
	}
	return data.Issue.Comments.Nodes, nil
}

func (g *Specs) Project(ctx context.Context, t mission.Ticket, v missions.View) error {
	s, err := g.open(ctx)
	if err != nil {
		return err
	}
	parent, err := s.parent(t)
	if err != nil {
		return err
	}
	issues := map[string]linIssue{"": *parent}
	for _, c := range parent.Children.Nodes {
		if k, _ := specmd.Key(c.Title); k != "" {
			issues[k] = c
		}
	}
	for _, view := range v.Items {
		it, ok := issues[view.Key]
		if !ok {
			return fmt.Errorf("linear: %s has no issue for %s", t.URL, view.Key)
		}
		in := fields{}
		if st := s.stateFor(view); st != "" && st != it.State.ID && !s.leave(view, it, t.Adopted) {
			in["stateId"] = st
		}
		ids := []string{}
		for _, l := range it.Labels.Nodes {
			if k, ok := managed(l); !ok || k != "state" {
				ids = append(ids, l.ID)
			}
		}
		if view.State != "" {
			id, err := s.groupLabel("state", view.State)
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, labelIDs(it)) {
			in["labelIds"] = ids
		}
		if view.Assign && g.Owner != "" && (it.Assignee == nil || it.Assignee.ID != g.Owner) {
			in["assigneeId"] = g.Owner
		}
		if len(in) == 0 {
			continue
		}
		if _, err := s.mutate("issueUpdate", missionIssueUpdate, fields{"id": it.ID, "input": in}); err != nil {
			return err
		}
	}
	existing := map[string][]linComment{}
	for _, n := range v.Notes {
		it, ok := issues[n.Item]
		if !ok {
			return fmt.Errorf("linear: %s has no issue for %s", t.URL, n.Item)
		}
		if _, ok := existing[it.ID]; !ok {
			cs, err := s.comments(it.ID, time.Unix(0, 0))
			if err != nil {
				return err
			}
			existing[it.ID] = cs
		}
		id := stableID(it.ID + ":note:" + n.Key)
		text := strings.TrimRight(n.Body, "\n") + "\n\n<!-- mission:note " + n.Key + " -->"
		i := slices.IndexFunc(existing[it.ID], func(c linComment) bool { return c.ID == id })
		switch {
		case i < 0:
			if _, err := s.mutate("commentCreate", missionCommentCreate, fields{"input": fields{"id": id, "issueId": it.ID, "body": text}}); err != nil {
				return err
			}
			existing[it.ID] = append(existing[it.ID], linComment{ID: id, Body: text})
		case existing[it.ID][i].Body != text:
			if _, err := s.mutate("commentUpdate", missionCommentUpdate, fields{"id": id, "input": fields{"body": text}}); err != nil {
				return err
			}
			existing[it.ID][i].Body = text
		}
	}
	return nil
}

func (g *Specs) Changed(ctx context.Context, since time.Time) ([]string, error) {
	s, err := g.open(ctx)
	if err != nil {
		return nil, err
	}
	return s.tickets(fields{"updatedAt": fields{"gt": since.UTC().Format(time.RFC3339)}})
}

func (g *Specs) Open(ctx context.Context) ([]string, error) {
	s, err := g.open(ctx)
	if err != nil {
		return nil, err
	}
	filter := fields{"parent": fields{"null": true}, "labels": fields{"some": fields{"name": fields{"eqIgnoreCase": plainMission}}},
		"state": fields{"type": fields{"nin": []string{"completed", "canceled"}}}}
	if g.ProjectID != "" {
		filter["project"] = fields{"id": fields{"eq": g.ProjectID}}
	}
	return s.tickets(filter)
}

func (s *session) tickets(filter fields) ([]string, error) {
	filter["team"] = fields{"id": fields{"eq": s.team.ID}}
	vars := fields{"filter": filter}
	has := func(ls connection[issueLabel]) bool {
		return slices.ContainsFunc(ls.Nodes, func(l issueLabel) bool { return strings.EqualFold(l.Name, plainMission) && l.Parent == nil })
	}
	var tickets []string
	for {
		var data struct {
			Issues struct {
				Nodes    []linIssue
				PageInfo struct {
					HasNextPage bool
					EndCursor   string
				}
			}
		}
		if err := s.query(missionChangedQuery, vars, &data); err != nil {
			return nil, err
		}
		for _, it := range data.Issues.Nodes {
			id := ""
			switch {
			case has(it.Labels):
				id = it.ID
			case it.Parent != nil && has(it.Parent.Labels):
				id = it.Parent.ID
			}
			if id != "" && !slices.Contains(tickets, id) {
				tickets = append(tickets, id)
			}
		}
		page := data.Issues.PageInfo
		if !page.HasNextPage {
			return tickets, nil
		}
		if page.EndCursor == "" || page.EndCursor == vars["after"] {
			return nil, errors.New("linear: invalid issue cursor")
		}
		vars["after"] = page.EndCursor
	}
}
