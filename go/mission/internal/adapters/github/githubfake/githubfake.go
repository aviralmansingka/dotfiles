package githubfake

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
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
	Bot        = "mission-bot[bot]"
	labelLimit = 50
)

type Comment struct {
	ID        int64
	Body      string
	Login     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Issue struct {
	ID          int64
	Number      int
	Title       string
	Body        string
	State       string
	StateReason string
	Labels      []string
	Assignees   []string
	UpdatedAt   time.Time
	Parent      int
	Subs        []int
	Comments    []*Comment
}

type Pull struct {
	Number int
	Title  string
	State  string
	Merged bool

	Head      string
	Mergeable *bool
	Labels    []string
	Checks    map[string]string
	Statuses  map[string]string
	Reviews   []Review
}

type Review struct{ Login, State, Commit string }

type Server struct {
	Repo string
	URL  string

	mu       sync.Mutex
	now      time.Time
	issues   map[int]*Issue
	pulls    map[int]*Pull
	byID     map[int64]*Issue
	next     int
	nextID   int64
	labels   map[string]string
	requests map[string]int
	fail     map[string]int
	refuse   map[string]refusal
	srv      *httptest.Server
}

type refusal struct {
	n      int
	status int
	body   any
}

func New(t testing.TB, repo string) *Server {
	s := Start(repo)
	t.Cleanup(s.Stop)
	return s
}

func Start(repo string) *Server {
	s := &Server{Repo: repo, now: time.Now().UTC().Truncate(time.Second), issues: map[int]*Issue{}, pulls: map[int]*Pull{}, byID: map[int64]*Issue{},
		next: 900, nextID: 5000, labels: map[string]string{}, requests: map[string]int{}, fail: map[string]int{}, refuse: map[string]refusal{}}
	s.srv = httptest.NewServer(s)
	s.URL = s.srv.URL
	return s
}

func (s *Server) Stop() {
	s.srv.Close()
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

func (s *Server) Requests(route string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requests[route]
}

func (s *Server) FailNext(route string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail[route] = n
}

func (s *Server) RefuseNext(route string, n, status int, body any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse[route] = refusal{n: n, status: status, body: body}
}

func (s *Server) Issues() []Issue {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Issue
	for _, it := range s.issues {
		out = append(out, *it)
	}
	slices.SortFunc(out, func(a, b Issue) int { return cmp.Compare(a.Number, b.Number) })
	return out
}

func (s *Server) Issue(n int) (Issue, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, ok := s.issues[n]
	if !ok {
		return Issue{}, false
	}
	return *it, true
}

func (s *Server) htmlURL(n int) string {
	return fmt.Sprintf("https://github.com/%s/issues/%d", s.Repo, n)
}

func (s *Server) PullURL(n int) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", s.Repo, n)
}

func (s *Server) OpenPull(number int, title string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pulls[number] = &Pull{Number: number, Title: title, State: "open", Head: "head-1"}
	s.nextID++
}

func (s *Server) ChangePull(number int, change func(*Pull)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.pulls[number]; ok {
		change(p)
		s.tick()
	}
}

func (s *Server) pullAt(head string) *Pull {
	for _, p := range s.pulls {
		if p.Head == head {
			return p
		}
	}
	return &Pull{}
}

func (s *Server) MergePull(number int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.pulls[number]; ok {
		p.State, p.Merged = "closed", true
		s.tick()
	}
}

func (s *Server) ClosePull(number int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.pulls[number]; ok {
		p.State, p.Merged = "closed", false
		s.tick()
	}
}

func (s *Server) find(t mission.Ticket, key string) (*Issue, error) {
	n, _ := strconv.Atoi(t.ID)
	parent, ok := s.issues[n]
	if !ok {
		return nil, fmt.Errorf("githubfake: no issue %s", t.ID)
	}
	if key == "" {
		return parent, nil
	}
	for _, sub := range parent.Subs {
		if k, _ := specmd.Key(s.issues[sub].Title); k == key {
			return s.issues[sub], nil
		}
	}
	return nil, fmt.Errorf("githubfake: no sub-issue %s under #%d", key, n)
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
	if m := marker.FindString(it.Body); m != "" && !marker.MatchString(body) {
		body = strings.TrimRight(body, "\n") + "\n\n" + strings.TrimSpace(m) + "\n"
	}
	it.Body = body
	it.UpdatedAt = s.tick()
	return nil
}

var marker = regexp.MustCompile(`<!-- mission \{[^\n]*?\} -->\s*$`)

func (s *Server) Open(title, body string) mission.Ticket {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := s.create(title, body, []string{"mission"}, nil)
	return mission.Ticket{Tracker: "github", ID: strconv.Itoa(it.Number), URL: s.htmlURL(it.Number), Adopted: true}
}

func (s *Server) NewIssue(title, body string) mission.Ticket {
	s.mu.Lock()
	defer s.mu.Unlock()
	it := s.create(title, body, nil, nil)
	return mission.Ticket{Tracker: "github", ID: strconv.Itoa(it.Number), URL: s.htmlURL(it.Number)}
}

func (s *Server) Notes(t mission.Ticket, key string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return nil
	}
	var out []string
	for _, c := range it.Comments {
		if c.Login == Bot {
			out = append(out, c.Body)
		}
	}
	return out
}

func (s *Server) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.issues)
}

func (s *Server) Close(t mission.Ticket, key, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return err
	}
	it.State, it.StateReason, it.UpdatedAt = "closed", reason, s.tick()
	return nil
}

func (s *Server) Comment(t mission.Ticket, key, author, body string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	it, err := s.find(t, key)
	if err != nil {
		return err
	}
	s.comment(it, author, body)
	return nil
}

func (s *Server) AddItem(t mission.Ticket, title, body string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	parent, err := s.find(t, "")
	if err != nil {
		return err
	}
	it := s.create(title, body, nil, nil)
	it.Parent = parent.Number
	parent.Subs = append(parent.Subs, it.Number)
	parent.UpdatedAt = s.now
	return nil
}

func (s *Server) comment(it *Issue, login, body string) *Comment {
	s.nextID++
	at := s.tick()
	c := &Comment{ID: s.nextID, Body: body, Login: login, CreatedAt: at, UpdatedAt: at}
	it.Comments = append(it.Comments, c)
	it.UpdatedAt = at
	return c
}

func (s *Server) create(title, body string, labels, assignees []string) *Issue {
	s.next++
	s.nextID++
	it := &Issue{ID: s.nextID, Number: s.next, Title: title, Body: body, State: "open", UpdatedAt: s.tick()}
	s.setLabels(it, labels)
	it.Assignees = slices.Clone(assignees)
	s.issues[it.Number], s.byID[it.ID] = it, it
	return it
}

func (s *Server) setLabels(it *Issue, labels []string) {
	it.Labels = nil
	for _, l := range labels {
		if _, ok := s.labels[strings.ToLower(l)]; !ok {
			s.labels[strings.ToLower(l)] = "ededed"
		}
		if !slices.Contains(it.Labels, l) {
			it.Labels = append(it.Labels, l)
		}
	}
}

func (s *Server) issueJSON(it *Issue) map[string]any {
	labels := []map[string]string{}
	for _, l := range it.Labels {
		labels = append(labels, map[string]string{"name": l})
	}
	assignees := []map[string]string{}
	for _, a := range it.Assignees {
		assignees = append(assignees, map[string]string{"login": a})
	}
	var reason any
	if it.StateReason != "" {
		reason = it.StateReason
	}
	return map[string]any{"id": it.ID, "number": it.Number, "html_url": s.htmlURL(it.Number), "title": it.Title, "body": it.Body,
		"state": it.State, "state_reason": reason, "labels": labels, "assignees": assignees, "comments": len(it.Comments),
		"updated_at": it.UpdatedAt.Format(time.RFC3339)}
}

func commentJSON(c *Comment) map[string]any {
	kind := "User"
	if strings.HasSuffix(c.Login, "[bot]") {
		kind = "Bot"
	}
	return map[string]any{"id": c.ID, "body": c.Body, "user": map[string]string{"login": c.Login, "type": kind},
		"created_at": c.CreatedAt.Format(time.RFC3339), "updated_at": c.UpdatedAt.Format(time.RFC3339)}
}

var routes = []struct {
	name string
	re   *regexp.Regexp
}{
	{"issues", regexp.MustCompile(`^/issues$`)},
	{"issue", regexp.MustCompile(`^/issues/(\d+)$`)},
	{"pull", regexp.MustCompile(`^/pulls/(\d+)$`)},
	{"pull-reviews", regexp.MustCompile(`^/pulls/(\d+)/reviews$`)},
	{"check-runs", regexp.MustCompile(`^/commits/([^/]+)/check-runs$`)},
	{"commit-status", regexp.MustCompile(`^/commits/([^/]+)/status$`)},
	{"sub_issues", regexp.MustCompile(`^/issues/(\d+)/sub_issues$`)},
	{"sub_issues/priority", regexp.MustCompile(`^/issues/(\d+)/sub_issues/priority$`)},
	{"comments", regexp.MustCompile(`^/issues/(\d+)/comments$`)},
	{"comment", regexp.MustCompile(`^/issues/comments/(\d+)$`)},
	{"labels", regexp.MustCompile(`^/labels$`)},
}

type payload struct {
	Title       *string   `json:"title"`
	Body        *string   `json:"body"`
	State       *string   `json:"state"`
	StateReason *string   `json:"state_reason"`
	Labels      *[]string `json:"labels"`
	Assignees   *[]string `json:"assignees"`
	SubIssueID  int64     `json:"sub_issue_id"`
	AfterID     int64     `json:"after_id"`
	BeforeID    int64     `json:"before_id"`
	Name, Color string
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := "/repos/" + s.Repo
	path, ok := strings.CutPrefix(r.URL.Path, prefix)
	if !ok {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	login := Bot
	if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
		http.Error(w, `{"message":"Requires authentication"}`, http.StatusUnauthorized)
		return
	}
	var p payload
	if r.Method != http.MethodGet {
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			http.Error(w, `{"message":"Problems parsing JSON"}`, http.StatusBadRequest)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, route := range routes {
		m := route.re.FindStringSubmatch(path)
		if m == nil {
			continue
		}
		key := r.Method + " " + route.name
		s.requests[key]++
		if s.fail[key] > 0 {
			s.fail[key]--
			http.Error(w, `{"message":"Server Error"}`, http.StatusBadGateway)
			return
		}
		if ref := s.refuse[key]; ref.n > 0 {
			ref.n--
			s.refuse[key] = ref
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(ref.status)
			json.NewEncoder(w).Encode(ref.body)
			return
		}
		var n int
		if len(m) > 1 {
			n, _ = strconv.Atoi(m[1])
		}
		status, out := s.serve(key, n, r, p, login)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(out)
		return
	}
	http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
}

func page[T any](r *http.Request, all []T) []T {
	per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if per <= 0 {
		per = 30
	}
	pg, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if pg <= 0 {
		pg = 1
	}
	lo := min((pg-1)*per, len(all))
	return all[lo:min(lo+per, len(all))]
}

func tooLongLabel(labels []string) (string, bool) {
	for _, l := range labels {
		if utf8.RuneCountInString(l) > labelLimit {
			return l, true
		}
	}
	return "", false
}

func labelRefusal(name string) (int, any) {
	return http.StatusUnprocessableEntity, map[string]any{"message": "Validation Failed", "errors": []map[string]string{
		{"resource": "Label", "field": "name", "code": "invalid", "value": name},
	}}
}

func (s *Server) serve(key string, n int, r *http.Request, p payload, login string) (int, any) {
	notFound := map[string]string{"message": "Not Found"}
	q := r.URL.Query()
	switch key {
	case "GET issues":
		var since time.Time
		if v := q.Get("since"); v != "" {
			since, _ = time.Parse(time.RFC3339, v)
		}
		want := strings.Split(q.Get("labels"), ",")
		var hits []*Issue
		for _, it := range s.issues {
			if q.Get("state") != "all" && it.State != cmp.Or(q.Get("state"), "open") {
				continue
			}
			if it.UpdatedAt.Before(since) {
				continue
			}
			if q.Get("labels") != "" && !hasAll(it.Labels, want) {
				continue
			}
			hits = append(hits, it)
		}
		slices.SortFunc(hits, func(a, b *Issue) int {
			if q.Get("sort") == "updated" {
				c := a.UpdatedAt.Compare(b.UpdatedAt)
				if q.Get("direction") == "asc" {
					return cmp.Or(c, cmp.Compare(a.Number, b.Number))
				}
				return cmp.Or(-c, cmp.Compare(b.Number, a.Number))
			}
			return cmp.Compare(b.Number, a.Number)
		})
		var out []map[string]any
		for _, it := range page(r, hits) {
			out = append(out, s.issueJSON(it))
		}
		if out == nil {
			out = []map[string]any{}
		}
		return http.StatusOK, out
	case "POST issues":
		if p.Title == nil || *p.Title == "" {
			return http.StatusUnprocessableEntity, map[string]string{"message": "title is required"}
		}
		var labels, assignees []string
		if p.Labels != nil {
			labels = *p.Labels
			if name, bad := tooLongLabel(labels); bad {
				return labelRefusal(name)
			}
		}
		if p.Assignees != nil {
			assignees = *p.Assignees
		}
		it := s.create(*p.Title, deref(p.Body), labels, assignees)
		return http.StatusCreated, s.issueJSON(it)
	case "GET issue":
		if p, ok := s.pulls[n]; ok {
			return http.StatusOK, map[string]any{"id": int64(p.Number), "number": p.Number, "html_url": s.PullURL(p.Number), "title": p.Title,
				"state": p.State, "pull_request": map[string]string{"url": s.PullURL(p.Number)}, "updated_at": s.now.Format(time.RFC3339)}
		}
		it, ok := s.issues[n]
		if !ok {
			return http.StatusNotFound, notFound
		}
		return http.StatusOK, s.issueJSON(it)
	case "GET pull":
		p, ok := s.pulls[n]
		if !ok {
			return http.StatusNotFound, notFound
		}
		var mergedAt any
		if p.Merged {
			mergedAt = s.now.Format(time.RFC3339)
		}
		labels := []map[string]string{}
		for _, name := range p.Labels {
			labels = append(labels, map[string]string{"name": name})
		}
		return http.StatusOK, map[string]any{"number": p.Number, "html_url": s.PullURL(p.Number), "title": p.Title,
			"state": p.State, "merged": p.Merged, "merged_at": mergedAt, "mergeable": p.Mergeable, "auto_merge": nil,
			"head": map[string]string{"sha": p.Head}, "base": map[string]string{"ref": "main"}, "labels": labels}
	case "GET pull-reviews":
		out := []map[string]any{}
		if p, ok := s.pulls[n]; ok {
			for _, rv := range p.Reviews {
				out = append(out, map[string]any{"state": rv.State, "commit_id": rv.Commit, "user": map[string]string{"login": rv.Login}})
			}
		}
		return http.StatusOK, out
	case "GET check-runs":
		out := []map[string]any{}
		for name, result := range s.pullAt(path.Base(path.Dir(r.URL.Path))).Checks {
			run := map[string]any{"name": name, "status": "completed", "conclusion": result}
			if result == "" {
				run["status"], run["conclusion"] = "in_progress", nil
			}
			out = append(out, run)
		}
		return http.StatusOK, map[string]any{"total_count": len(out), "check_runs": out}
	case "GET commit-status":
		out := []map[string]any{}
		for name, state := range s.pullAt(path.Base(path.Dir(r.URL.Path))).Statuses {
			out = append(out, map[string]any{"context": name, "state": state})
		}
		return http.StatusOK, map[string]any{"statuses": out}
	case "PATCH issue":
		it, ok := s.issues[n]
		if !ok {
			return http.StatusNotFound, notFound
		}
		if p.Labels != nil {
			if name, bad := tooLongLabel(*p.Labels); bad {
				return labelRefusal(name)
			}
		}
		if p.Title != nil {
			it.Title = *p.Title
		}
		if p.Body != nil {
			it.Body = *p.Body
		}
		if p.Labels != nil {
			s.setLabels(it, *p.Labels)
		}
		if p.Assignees != nil {
			it.Assignees = slices.Clone(*p.Assignees)
		}
		if p.State != nil {
			it.State = *p.State
			it.StateReason = ""
			if it.State == "closed" {
				it.StateReason = cmp.Or(deref(p.StateReason), "completed")
			}
		}
		it.UpdatedAt = s.tick()
		return http.StatusOK, s.issueJSON(it)
	case "GET sub_issues":
		it, ok := s.issues[n]
		if !ok {
			return http.StatusNotFound, notFound
		}
		var subs []*Issue
		for _, sub := range it.Subs {
			subs = append(subs, s.issues[sub])
		}
		out := []map[string]any{}
		for _, sub := range page(r, subs) {
			out = append(out, s.issueJSON(sub))
		}
		return http.StatusOK, out
	case "POST sub_issues":
		parent, ok := s.issues[n]
		child, found := s.byID[p.SubIssueID]
		if !ok || !found {
			return http.StatusNotFound, notFound
		}
		if child.Parent != 0 {
			return http.StatusUnprocessableEntity, map[string]string{"message": "Sub issue may only have one parent"}
		}
		child.Parent = parent.Number
		parent.Subs = append(parent.Subs, child.Number)
		parent.UpdatedAt = s.tick()
		return http.StatusCreated, s.issueJSON(parent)
	case "PATCH sub_issues/priority":
		parent, ok := s.issues[n]
		child, found := s.byID[p.SubIssueID]
		if !ok || !found || child.Parent != parent.Number {
			return http.StatusNotFound, notFound
		}
		subs := slices.DeleteFunc(slices.Clone(parent.Subs), func(x int) bool { return x == child.Number })
		anchor, after := p.AfterID, true
		if anchor == 0 {
			anchor, after = p.BeforeID, false
		}
		target, ok := s.byID[anchor]
		i := -1
		if ok {
			i = slices.Index(subs, target.Number)
		}
		if i < 0 {
			return http.StatusUnprocessableEntity, map[string]string{"message": "anchor is not a sub-issue"}
		}
		if after {
			i++
		}
		parent.Subs = slices.Insert(subs, i, child.Number)
		parent.UpdatedAt = s.tick()
		return http.StatusOK, s.issueJSON(parent)
	case "GET comments":
		it, ok := s.issues[n]
		if !ok {
			return http.StatusNotFound, notFound
		}
		var since time.Time
		if v := q.Get("since"); v != "" {
			since, _ = time.Parse(time.RFC3339, v)
		}
		var hits []*Comment
		for _, c := range it.Comments {
			if !c.UpdatedAt.Before(since) {
				hits = append(hits, c)
			}
		}
		out := []map[string]any{}
		for _, c := range page(r, hits) {
			out = append(out, commentJSON(c))
		}
		return http.StatusOK, out
	case "POST comments":
		it, ok := s.issues[n]
		if !ok {
			return http.StatusNotFound, notFound
		}
		return http.StatusCreated, commentJSON(s.comment(it, login, deref(p.Body)))
	case "PATCH comment":
		for _, it := range s.issues {
			for _, c := range it.Comments {
				if c.ID == int64(n) {
					c.Body, c.UpdatedAt = deref(p.Body), s.tick()
					it.UpdatedAt = c.UpdatedAt
					return http.StatusOK, commentJSON(c)
				}
			}
		}
		return http.StatusNotFound, notFound
	case "GET labels":
		var names []string
		for name := range s.labels {
			names = append(names, name)
		}
		slices.Sort(names)
		out := []map[string]string{}
		for _, name := range page(r, names) {
			out = append(out, map[string]string{"name": name, "color": s.labels[name]})
		}
		return http.StatusOK, out
	case "POST labels":
		if utf8.RuneCountInString(p.Name) > labelLimit {
			return http.StatusUnprocessableEntity, map[string]any{"message": "Validation Failed", "errors": []map[string]string{
				{"resource": "Label", "field": "name", "code": "custom", "message": "name is too long (maximum is 50 characters)"},
			}}
		}
		if _, ok := s.labels[strings.ToLower(p.Name)]; ok {
			return http.StatusUnprocessableEntity, map[string]string{"message": "Validation Failed"}
		}
		s.labels[strings.ToLower(p.Name)] = p.Color
		return http.StatusCreated, map[string]string{"name": p.Name, "color": p.Color}
	}
	return http.StatusNotFound, notFound
}

func hasAll(have, want []string) bool {
	for _, w := range want {
		if !slices.ContainsFunc(have, func(h string) bool { return strings.EqualFold(h, w) }) {
			return false
		}
	}
	return true
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
