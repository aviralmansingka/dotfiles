package linearfake

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"mission.local/prototype/internal/domain/mission"
	"mission.local/prototype/internal/ports/missions/specmd"
)

const (
	TeamID  = "6f1c2a3b-0000-4000-8000-00000000000a"
	TeamKey = "LAB"
	AppUser = "9a9a9a9a-0000-4000-8000-0000000000ff"
	Owner   = "0a0a0a0a-0000-4000-8000-000000000001"
)

type State struct{ ID, Name, Type string }

type Label struct {
	ID, Name string
	IsGroup  bool
	Parent   string
}

type Issue struct {
	ID, Identifier, Title, Description string
	State, Assignee, Parent, Project   string
	Labels                             []string
	Sort                               float64
	UpdatedAt                          time.Time
}

type Project struct{ ID, Name, Status, Type string }

type Comment struct {
	ID, Issue, Body, User string
	Bot                   bool
	CreatedAt, UpdatedAt  time.Time
}

type Server struct {
	URL     string
	Rewrite func(string) string

	mu       sync.Mutex
	now      time.Time
	states   []State
	labels   []Label
	projects []Project
	issues   map[string]*Issue
	comments []*Comment
	number   int
	ops      map[string]int
	fail     map[string]int
}

var uuidRE = regexp.MustCompile(`(?i)^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)

func New(t testing.TB) *Server {
	s := &Server{now: time.Now().UTC().Truncate(time.Second), issues: map[string]*Issue{}, ops: map[string]int{}, fail: map[string]int{}, number: 40,
		states: []State{
			{"st-backlog", "Backlog", "backlog"}, {"st-todo", "Todo", "unstarted"}, {"st-progress", "In Progress", "started"},
			{"st-review", "In Review", "started"}, {"st-done", "Done", "completed"}, {"st-canceled", "Canceled", "canceled"},
		}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func (s *Server) tick() time.Time {
	s.now = s.now.Add(time.Second)
	return s.now
}

func (s *Server) Now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now
}

func (s *Server) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.issues)
}

func (s *Server) Ops(name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ops[name]
}

func (s *Server) FailNext(op string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[op] = n
}

func (s *Server) Issue(id string) (Issue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.issues[id]
	if !ok {
		return Issue{}, false
	}
	return *it, true
}

func (s *Server) state(id string) State {
	for _, st := range s.states {
		if st.ID == id {
			return st
		}
	}
	return State{}
}

func (s *Server) children(parent string) []*Issue {
	var out []*Issue
	for _, it := range s.issues {
		if it.Parent == parent {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b *Issue) int {
		return cmp.Or(cmp.Compare(a.Sort, b.Sort), cmp.Compare(a.Identifier, b.Identifier))
	})
	return out
}

func (s *Server) find(t mission.Ticket, key string) (*Issue, error) {
	parent, ok := s.issues[t.ID]
	if !ok {
		return nil, fmt.Errorf("linearfake: no issue %s", t.ID)
	}
	if key == "" {
		return parent, nil
	}
	for _, c := range s.children(parent.ID) {
		if k, _ := specmd.Key(c.Title); k == key {
			return c, nil
		}
	}
	return nil, fmt.Errorf("linearfake: no sub-issue %s under %s", key, parent.Identifier)
}

func (s *Server) Edit(t mission.Ticket, key, title, body string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return err
	}
	if title != "" {
		it.Title = title
	}
	it.Description, it.UpdatedAt = body, s.tick()
	return nil
}

func (s *Server) Close(t mission.Ticket, key, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return err
	}
	it.State = "st-done"
	if reason == "not_planned" {
		it.State = "st-canceled"
	}
	it.UpdatedAt = s.tick()
	return nil
}

func (s *Server) Move(t mission.Ticket, key, state string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err == nil {
		it.State, it.UpdatedAt = state, s.tick()
	}
	return err
}

func (s *Server) Text(tb testing.TB, t mission.Ticket, key string) string {
	tb.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		tb.Fatal(err)
	}
	return it.Description
}

func (s *Server) StateOf(tb testing.TB, t mission.Ticket, key string) string {
	tb.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		tb.Fatal(err)
	}
	return it.State
}

func (s *Server) Comment(t mission.Ticket, key, author, body string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return err
	}
	at := s.tick()
	s.comments = append(s.comments, &Comment{ID: newID(), Issue: it.ID, Body: body, User: author, CreatedAt: at, UpdatedAt: at})
	it.UpdatedAt = at
	return nil
}

func (s *Server) AddItem(t mission.Ticket, title, body string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent, err := s.find(t, "")
	if err != nil {
		return err
	}
	sort := 0.0
	for _, c := range s.children(parent.ID) {
		sort = max(sort, c.Sort)
	}
	s.create(newID(), title, body, parent.ID, "st-todo", nil, sort+1)
	return nil
}

func (s *Server) labeled(it *Issue, name string) bool {
	return slices.ContainsFunc(s.labels, func(l Label) bool { return strings.EqualFold(l.Name, name) && slices.Contains(it.Labels, l.ID) })
}

func (s *Server) Open(title, body string) mission.Ticket {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.labels, func(l Label) bool { return l.Name == "mission" && l.Parent == "" })
	if i < 0 {
		i = len(s.labels)
		s.labels = append(s.labels, Label{ID: newID(), Name: "mission"})
	}
	it := s.create(newID(), title, body, "", "st-todo", []string{s.labels[i].ID}, 0)
	return mission.Ticket{Tracker: "linear", ID: it.ID, URL: "https://linear.app/lab/issue/" + it.Identifier, Adopted: true}
}

func (s *Server) File(title, body, state string) mission.Ticket {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := s.create(newID(), title, body, "", state, nil, 0)
	return mission.Ticket{Tracker: "linear", ID: it.ID, URL: "https://linear.app/lab/issue/" + it.Identifier}
}

func (s *Server) AddProject(name, status, kind string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := Project{ID: newID(), Name: name, Status: status, Type: kind}
	s.projects = append(s.projects, p)
	return p.ID
}

func (s *Server) MoveToProject(t mission.Ticket, project string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issues[t.ID].Project, s.issues[t.ID].UpdatedAt = project, s.tick()
}

func (s *Server) Notes(t mission.Ticket, key string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return nil
	}
	var out []string
	for _, c := range s.comments {
		if c.Issue == it.ID && c.Bot {
			out = append(out, c.Body)
		}
	}
	return out
}

func (s *Server) create(id, title, body, parent, state string, labels []string, sort float64) *Issue {
	s.number++
	it := &Issue{ID: id, Identifier: fmt.Sprintf("%s-%d", TeamKey, s.number), Title: title, Description: body, Parent: parent,
		State: state, Labels: slices.Clone(labels), Sort: sort, UpdatedAt: s.tick()}
	s.issues[id] = it
	return it
}

type object = map[string]any

func (s *Server) issueJSON(it *Issue, withChildren bool) object {
	labels := []object{}
	for _, id := range it.Labels {
		for _, l := range s.labels {
			if l.ID == id {
				var parent any
				if l.Parent != "" {
					for _, p := range s.labels {
						if p.ID == l.Parent {
							parent = object{"id": p.ID, "name": p.Name}
						}
					}
				}
				labels = append(labels, object{"id": l.ID, "name": l.Name, "parent": parent})
			}
		}
	}
	st := s.state(it.State)
	var assignee any
	if it.Assignee != "" {
		assignee = object{"id": it.Assignee}
	}
	var parent any
	if it.Parent != "" {
		p := s.issues[it.Parent]
		parent = object{"id": p.ID, "labels": s.issueJSON(p, false)["labels"]}
	}
	out := object{"id": it.ID, "identifier": it.Identifier, "url": "https://linear.app/lab/issue/" + it.Identifier, "title": it.Title,
		"description": it.Description, "updatedAt": it.UpdatedAt.Format(time.RFC3339), "subIssueSortOrder": it.Sort,
		"state": object{"id": st.ID, "name": st.Name, "type": st.Type}, "assignee": assignee, "parent": parent,
		"labels": object{"nodes": labels}}
	if it.Project != "" {
		out["project"] = object{"id": it.Project}
	}
	if withChildren {
		kids := []object{}
		for _, c := range s.children(it.ID) {
			kids = append(kids, s.issueJSON(c, false))
		}
		out["children"] = object{"nodes": kids}
	}
	return out
}

type request struct {
	Query     string
	Variables struct {
		Filter json.RawMessage
		Team   string
		ID     string
		Since  string
		After  string
		Input  map[string]any
	}
}

var opRE = regexp.MustCompile(`^\s*(?:query|mutation)\s+(\w+)`)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	m := opRE.FindStringSubmatch(req.Query)
	if m == nil {
		http.Error(w, "no operation", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	op := m[1]
	s.ops[op]++
	w.Header().Set("Content-Type", "application/json")
	if s.fail[op] > 0 {
		s.fail[op]--
		json.NewEncoder(w).Encode(object{"errors": []object{{"message": "upstream unavailable"}}})
		return
	}
	data, err := s.serve(op, req)
	if err != nil {
		json.NewEncoder(w).Encode(object{"errors": []object{{"message": err.Error()}}})
		return
	}
	json.NewEncoder(w).Encode(object{"data": data})
}

func (s *Server) serve(op string, req request) (object, error) {
	v := req.Variables
	in := v.Input
	str := func(k string) string { x, _ := in[k].(string); return x }
	switch op {
	case "MissionTeam":
		var filter struct {
			Key, ID struct{ Eq string }
		}
		json.Unmarshal(v.Filter, &filter)
		if filter.Key.Eq != TeamKey && filter.ID.Eq != TeamID {
			return object{"teams": object{"nodes": []object{}}}, nil
		}
		states := []object{}
		for i, st := range s.states {
			states = append(states, object{"id": st.ID, "name": st.Name, "type": st.Type, "position": i})
		}
		labels := []object{}
		for _, l := range s.labels {
			var parent any
			if l.Parent != "" {
				parent = object{"id": l.Parent}
			}
			labels = append(labels, object{"id": l.ID, "name": l.Name, "isGroup": l.IsGroup, "parent": parent})
		}
		team := object{"id": TeamID, "states": object{"nodes": states}, "labels": object{"nodes": labels, "pageInfo": object{"hasNextPage": false}}}
		return object{"teams": object{"nodes": []object{team}}}, nil
	case "MissionProjects":
		var filter struct {
			Key, ID struct{ Eq string }
		}
		json.Unmarshal(v.Filter, &filter)
		if filter.Key.Eq != TeamKey && filter.ID.Eq != TeamID {
			return object{"teams": object{"nodes": []object{}}}, nil
		}
		at, _ := strconv.Atoi(v.After)
		end := min(at+2, len(s.projects))
		nodes := []object{}
		for _, p := range s.projects[at:end] {
			nodes = append(nodes, object{"id": p.ID, "name": p.Name, "status": object{"name": p.Status, "type": p.Type}})
		}
		page := object{"hasNextPage": end < len(s.projects), "endCursor": strconv.Itoa(end)}
		return object{"teams": object{"nodes": []object{{"key": TeamKey, "projects": object{"nodes": nodes, "pageInfo": page}}}}}, nil
	case "MissionIssue":
		nodes := []object{}
		if it, ok := s.issues[v.ID]; ok && v.Team == TeamID {
			nodes = append(nodes, s.issueJSON(it, true))
		}
		return object{"team": object{"issues": object{"nodes": nodes}}}, nil
	case "MissionComments":
		it, ok := s.issues[v.ID]
		if !ok {
			return nil, fmt.Errorf("Entity not found: Issue")
		}
		since, _ := time.Parse(time.RFC3339, v.Since)
		nodes := []object{}
		for _, c := range s.comments {
			if c.Issue != it.ID || !c.CreatedAt.After(since) {
				continue
			}
			var bot any
			if c.Bot {
				bot = object{"id": "app"}
			}
			nodes = append(nodes, object{"id": c.ID, "body": c.Body, "createdAt": c.CreatedAt.Format(time.RFC3339),
				"user": object{"id": c.User, "displayName": c.User}, "botActor": bot})
		}
		return object{"issue": object{"comments": object{"nodes": nodes}}}, nil
	case "MissionChanged":
		var f struct {
			UpdatedAt struct{ Gt time.Time }
			Parent    *struct{ Null bool }
			Labels    struct {
				Some struct{ Name struct{ EqIgnoreCase string } }
			}
			State   struct{ Type struct{ Nin []string } }
			Project struct{ ID struct{ Eq string } }
		}
		if err := json.Unmarshal(v.Filter, &f); err != nil {
			return nil, err
		}
		var hits []*Issue
		for _, it := range s.issues {
			label := f.Labels.Some.Name.EqIgnoreCase
			if !it.UpdatedAt.After(f.UpdatedAt.Gt) || f.Parent != nil && f.Parent.Null != (it.Parent == "") ||
				label != "" && !s.labeled(it, label) || slices.Contains(f.State.Type.Nin, s.state(it.State).Type) ||
				f.Project.ID.Eq != "" && it.Project != f.Project.ID.Eq {
				continue
			}
			hits = append(hits, it)
		}
		slices.SortFunc(hits, func(a, b *Issue) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
		nodes := []object{}
		for _, it := range hits {
			nodes = append(nodes, s.issueJSON(it, false))
		}
		return object{"issues": object{"nodes": nodes, "pageInfo": object{"hasNextPage": false}}}, nil
	case "MissionTickets":
		var f struct {
			Team  struct{ Key, ID struct{ Eq string } }
			State struct{ Type struct{ In, Nin []string } }
		}
		if err := json.Unmarshal(v.Filter, &f); err != nil {
			return nil, err
		}
		var hits []*Issue
		for _, it := range s.issues {
			kind := s.state(it.State).Type
			if (f.Team.Key.Eq == TeamKey || f.Team.ID.Eq == TeamID) && !slices.Contains(f.State.Type.Nin, kind) && (f.State.Type.In == nil || slices.Contains(f.State.Type.In, kind)) {
				hits = append(hits, it)
			}
		}
		slices.SortFunc(hits, func(a, b *Issue) int { return a.UpdatedAt.Compare(b.UpdatedAt) })
		at, _ := strconv.Atoi(v.After)
		end := min(at+2, len(hits))
		nodes := []object{}
		for _, it := range hits[at:end] {
			n := s.issueJSON(it, false)
			if it.Parent != "" {
				n["parent"] = object{"identifier": s.issues[it.Parent].Identifier}
			}
			nodes = append(nodes, n)
		}
		return object{"issues": object{"nodes": nodes, "pageInfo": object{"hasNextPage": end < len(hits), "endCursor": strconv.Itoa(end)}}}, nil
	case "MissionIssueCreate":
		id := str("id")
		if !uuidRE.MatchString(id) || str("teamId") != TeamID || str("title") == "" {
			return nil, fmt.Errorf("Argument Validation Error")
		}
		if _, ok := s.issues[id]; ok {
			return nil, fmt.Errorf("Duplicate id")
		}
		if p := str("parentId"); p != "" {
			if _, ok := s.issues[p]; !ok {
				return nil, fmt.Errorf("Entity not found: parent")
			}
		}
		labels, err := s.labelIDs(in)
		if err != nil {
			return nil, err
		}
		sort, _ := in["subIssueSortOrder"].(float64)
		it := s.create(id, str("title"), str("description"), str("parentId"), cmp.Or(str("stateId"), "st-todo"), labels, sort)
		it.Project = str("projectId")
		return object{"issueCreate": object{"success": true, "issue": object{"id": it.ID, "url": "https://linear.app/lab/issue/" + it.Identifier}}}, nil
	case "MissionIssueUpdate":
		it, ok := s.issues[v.ID]
		if !ok {
			return nil, fmt.Errorf("Entity not found: Issue")
		}
		if _, ok := in["title"]; ok {
			it.Title = str("title")
		}
		if _, ok := in["description"]; ok {
			it.Description = str("description")
			if s.Rewrite != nil {
				it.Description = s.Rewrite(it.Description)
			}
		}
		if _, ok := in["stateId"]; ok {
			if s.state(str("stateId")).ID == "" {
				return nil, fmt.Errorf("Entity not found: WorkflowState")
			}
			it.State = str("stateId")
		}
		if _, ok := in["assigneeId"]; ok {
			it.Assignee = str("assigneeId")
		}
		if _, ok := in["labelIds"]; ok {
			labels, err := s.labelIDs(in)
			if err != nil {
				return nil, err
			}
			it.Labels = labels
		}
		if sort, ok := in["subIssueSortOrder"].(float64); ok {
			it.Sort = sort
		}
		it.UpdatedAt = s.tick()
		return object{"issueUpdate": object{"success": true}}, nil
	case "MissionCommentCreate":
		id := str("id")
		it, ok := s.issues[str("issueId")]
		if !ok || !uuidRE.MatchString(id) {
			return nil, fmt.Errorf("Argument Validation Error")
		}
		if slices.ContainsFunc(s.comments, func(c *Comment) bool { return c.ID == id }) {
			return nil, fmt.Errorf("Duplicate id")
		}
		at := s.tick()
		s.comments = append(s.comments, &Comment{ID: id, Issue: it.ID, Body: str("body"), User: AppUser, Bot: true, CreatedAt: at, UpdatedAt: at})
		it.UpdatedAt = at
		return object{"commentCreate": object{"success": true}}, nil
	case "MissionCommentUpdate":
		for _, c := range s.comments {
			if c.ID == v.ID {
				c.Body, c.UpdatedAt = str("body"), s.tick()
				return object{"commentUpdate": object{"success": true}}, nil
			}
		}
		return nil, fmt.Errorf("Entity not found: Comment")
	case "Label":
		name := str("name")
		if str("teamId") != TeamID || name == "" {
			return nil, fmt.Errorf("Argument Validation Error")
		}
		if utf8.RuneCountInString(name) > 80 {
			return nil, fmt.Errorf("label name is too long (maximum is 80 characters)")
		}
		group, _ := in["isGroup"].(bool)
		for _, l := range s.labels {
			if strings.EqualFold(l.Name, name) && l.Parent == str("parentId") {
				return nil, fmt.Errorf("Duplicate label name")
			}
		}
		l := Label{ID: newID(), Name: name, IsGroup: group, Parent: str("parentId")}
		s.labels = append(s.labels, l)
		return object{"issueLabelCreate": object{"success": true, "issueLabel": object{"id": l.ID}}}, nil
	}
	return nil, fmt.Errorf("unknown operation %s", op)
}

func (s *Server) labelIDs(in map[string]any) ([]string, error) {
	if v, ok := in["labelIds"]; ok && v == nil {
		return nil, fmt.Errorf("labelIds should not be null")
	}
	raw, _ := in["labelIds"].([]any)
	var out []string
	for _, x := range raw {
		id, _ := x.(string)
		if !slices.ContainsFunc(s.labels, func(l Label) bool { return l.ID == id && !l.IsGroup }) {
			return nil, fmt.Errorf("Entity not found: IssueLabel %s", id)
		}
		out = append(out, id)
	}
	return out, nil
}
