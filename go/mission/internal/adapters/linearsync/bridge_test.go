package linearsync

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mission.local/prototype/internal/adapters/blobstore"
	"mission.local/prototype/internal/adapters/sqlitebus"
	"mission.local/prototype/internal/ports/bus"
)

type fakeAPI struct {
	issues    []Issue
	created   []NewIssue
	comments  []string
	reactions map[string]string
	deleted   []string
	since     []time.Time
	clock     time.Time
}

func newFake() *fakeAPI {
	return &fakeAPI{reactions: map[string]string{}, clock: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
}

func (f *fakeAPI) touch(i int) {
	f.clock = f.clock.Add(time.Minute)
	f.issues[i].UpdatedAt = f.clock
}

func (f *fakeAPI) Issues(_ context.Context, team string, since time.Time) ([]Issue, error) {
	f.since = append(f.since, since)
	var out []Issue
	for _, is := range f.issues {
		if is.Team == team && !is.UpdatedAt.Before(since) {
			out = append(out, is)
		}
	}
	return out, nil
}

func (f *fakeAPI) TeamID(_ context.Context, key string) (string, error) { return "team-" + key, nil }

func (f *fakeAPI) CreateIssue(_ context.Context, in NewIssue) (Issue, error) {
	f.created = append(f.created, in)
	f.clock = f.clock.Add(time.Minute)
	is := Issue{ID: fmt.Sprintf("uuid-%d", len(f.issues)+1), Identifier: fmt.Sprintf("ENG-%d", len(f.issues)+1), Title: in.Title, Description: in.Description,
		URL: "https://linear.app/x", State: "triage", Team: strings.TrimPrefix(in.TeamID, "team-"), ProjectID: in.ProjectID,
		Creator: &User{ID: "u1", Name: "Aviral", DisplayName: "aviral"}, UpdatedAt: f.clock}
	f.issues = append(f.issues, is)
	return is, nil
}

func (f *fakeAPI) CreateComment(_ context.Context, issueID, body string) (Comment, error) {
	f.comments = append(f.comments, body)
	c := Comment{ID: fmt.Sprintf("c-out-%d", len(f.comments)), Body: body, User: &User{ID: "u1", Name: "Aviral", DisplayName: "aviral"}}
	for i := range f.issues {
		if f.issues[i].ID == issueID {
			f.issues[i].Comments = append(f.issues[i].Comments, c)
			f.touch(i)
		}
	}
	return c, nil
}

func (f *fakeAPI) CreateReaction(_ context.Context, commentID, emoji string) (string, error) {
	id := "r-" + commentID + "-" + emoji
	f.reactions[id] = emoji
	return id, nil
}

func (f *fakeAPI) DeleteReaction(_ context.Context, id string) error {
	delete(f.reactions, id)
	f.deleted = append(f.deleted, id)
	return nil
}

type harness struct {
	t      *testing.T
	ctx    context.Context
	store  *sqlitebus.Store
	api    *fakeAPI
	bridge *Bridge
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	store, err := sqlitebus.Open(ctx, filepath.Join(t.TempDir(), "bus.db"), blobstore.Dir(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	api := newFake()
	cfg := Config{Interval: time.Minute, Backfill: 24 * time.Hour,
		Mappings: []Mapping{{Team: "ENG", Channel: "linear/eng"}, {Team: "ENG", Project: "p-missions", Channel: "linear/missions"}},
		Users:    map[string]string{"aviral": "aviral"}}
	h := &harness{t: t, ctx: ctx, store: store, api: api}
	h.bridge = &Bridge{Store: store, Links: store, API: api, Config: cfg, Now: func() time.Time { return api.clock }}
	return h
}

func (h *harness) once() {
	h.t.Helper()
	if err := h.bridge.Once(h.ctx); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) read(f bus.ReadFilter) []bus.Message {
	h.t.Helper()
	ms, err := h.store.Read(h.ctx, f)
	if err != nil {
		h.t.Fatal(err)
	}
	return ms
}

func (h *harness) post(in bus.PostInput) bus.Message {
	h.t.Helper()
	r, err := h.store.Post(h.ctx, in)
	if err != nil {
		h.t.Fatal(err)
	}
	return r.Message
}

func (h *harness) issue() {
	h.api.clock = h.api.clock.Add(time.Minute)
	h.api.issues = append(h.api.issues, Issue{ID: "uuid-a", Identifier: "ENG-7", Title: "Crash on start", Description: "see @aviral", URL: "https://linear.app/acme/issue/ENG-7",
		PriorityLabel: "High", State: "started", Team: "ENG", ProjectID: "p-missions", Project: "Mission CLI", Labels: []string{"Bug"},
		Creator: &User{ID: "u2", Name: "Grace Hopper", DisplayName: "grace"}, Assignee: &User{ID: "u1", Name: "Aviral", DisplayName: "aviral"},
		UpdatedAt: h.api.clock, Comments: []Comment{{ID: "c1", Body: "repro attached", User: &User{ID: "u2", Name: "Grace Hopper", DisplayName: "grace"}}}})
}

func TestIssueBecomesRootWithLabelsAndComments(t *testing.T) {
	h := newHarness(t)
	h.issue()
	h.once()
	ms := h.read(bus.ReadFilter{Channel: "linear/missions"})
	if len(ms) != 2 {
		t.Fatalf("messages %+v", ms)
	}
	root, reply := ms[0], ms[1]
	if root.Text != "ENG-7: Crash on start\nhttps://linear.app/acme/issue/ENG-7\n\nsee @aviral" || root.Author != "linear.grace" {
		t.Fatalf("root %q by %s", root.Text, root.Author)
	}
	want := map[string]string{"issue": "ENG-7", "state": "started", "priority": "High", "project": "Mission CLI", "tag.Bug": "", "assignee.aviral": ""}
	for k, v := range want {
		if got, ok := root.Labels[k]; !ok || got != v {
			t.Fatalf("label %s = %q, %v; labels %v", k, got, ok, root.Labels)
		}
	}
	if reply.Re != root.ID || reply.Text != "repro attached" || reply.Author != "linear.grace" {
		t.Fatalf("reply %+v", reply)
	}
	rev, _ := h.store.Rev(h.ctx)
	if err := h.store.SetSyncCursor(h.ctx, System, "since:ENG", "2000-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	h.once()
	if again, _ := h.store.Rev(h.ctx); again != rev {
		t.Fatalf("re-sync changed the bus: %d -> %d", rev, again)
	}
}

func TestStateEditsAndDeletesFollowLinear(t *testing.T) {
	h := newHarness(t)
	h.issue()
	h.once()
	h.api.issues[0].State = "completed"
	h.api.issues[0].Labels = nil
	h.api.issues[0].Title = "Crash on cold start"
	h.api.issues[0].Comments = nil
	h.api.touch(0)
	h.once()
	ms := h.read(bus.ReadFilter{Channel: "linear/missions"})
	root := ms[0]
	if root.Labels["state"] != "completed" || !strings.HasPrefix(root.Text, "ENG-7: Crash on cold start") {
		t.Fatalf("root %+v", root)
	}
	if _, ok := root.Labels["tag.Bug"]; ok {
		t.Fatalf("labels %v", root.Labels)
	}
	if ms[1].DeletedAt == nil {
		t.Fatalf("deleted comment not tombstoned: %+v", ms[1])
	}
}

func TestCursorResumesFromLastUpdate(t *testing.T) {
	h := newHarness(t)
	h.issue()
	h.once()
	updated := h.api.issues[0].UpdatedAt
	h.bridge = &Bridge{Store: h.store, Links: h.store, API: h.api, Config: h.bridge.Config, Now: func() time.Time { return updated.Add(time.Hour) }}
	h.once()
	if got, want := h.api.since[len(h.api.since)-1], updated.Add(-commentGrace); !got.Equal(want) {
		t.Fatalf("since %v, want %v", got, want)
	}
}

func TestCommentThatLeavesTheUpdateTimeAloneStillArrives(t *testing.T) {
	h := newHarness(t)
	h.issue()
	h.api.issues = append(h.api.issues, Issue{ID: "uuid-b", Identifier: "ENG-8", Title: "Newer", State: "started", Team: "ENG", ProjectID: "p-missions",
		UpdatedAt: h.api.clock.Add(5 * time.Second)})
	h.once()
	h.api.issues[0].Comments = append(h.api.issues[0].Comments, Comment{ID: "c2", Body: "quick follow-up", User: &User{ID: "u2", Name: "Grace Hopper", DisplayName: "grace"}})
	h.once()
	h.once()
	var got int
	for _, m := range h.read(bus.ReadFilter{Channel: "linear/missions"}) {
		if m.Text == "quick follow-up" {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("comment arrived %d times, want 1", got)
	}
}

func TestRootInMirroredChannelOpensIssue(t *testing.T) {
	h := newHarness(t)
	h.once()
	root := h.post(bus.PostInput{Channel: "linear/missions", Author: "aviral", Text: "Holotable drops typing\nSteps: open two panes"})
	h.post(bus.PostInput{Channel: "linear/missions", Author: "aviral/captain-x", Text: "agent root stays local"})
	h.post(bus.PostInput{Channel: "general", Author: "aviral", Text: "unmapped channel"})
	h.once()
	h.once()
	if len(h.api.created) != 1 {
		t.Fatalf("created %+v", h.api.created)
	}
	got := h.api.created[0]
	if got.TeamID != "team-ENG" || got.ProjectID != "p-missions" || got.Title != "Holotable drops typing" || !strings.HasPrefix(got.Description, "Steps: open two panes") {
		t.Fatalf("issue %+v", got)
	}
	ms := h.read(bus.ReadFilter{Thread: root.ID})
	if len(ms) != 1 || ms[0].Labels["issue"] != "ENG-1" || ms[0].Labels["state"] != "triage" || ms[0].Text != root.Text {
		t.Fatalf("root after sync %+v", ms)
	}
}

func TestCommentsAndReactionsGoOutWithoutEcho(t *testing.T) {
	h := newHarness(t)
	h.issue()
	h.once()
	root := h.read(bus.ReadFilter{Channel: "linear/missions"})[0]
	h.post(bus.PostInput{Channel: "linear/missions", Re: root.ID, Author: "aviral", Text: "fixed in #774"})
	h.once()
	h.once()
	if !slices.Equal(h.api.comments, []string{"**aviral** (mission): fixed in #774"}) {
		t.Fatalf("comments %q", h.api.comments)
	}
	thread := h.read(bus.ReadFilter{Thread: root.ID})
	if len(thread) != 3 {
		t.Fatalf("thread echoed: %+v", thread)
	}
	inbound := thread[1]
	if _, err := h.store.React(h.ctx, "aviral/captain-x", inbound.ID, "eyes", false); err != nil {
		t.Fatal(err)
	}
	h.once()
	if h.api.reactions["r-c1-eyes"] != "eyes" {
		t.Fatalf("reactions %v", h.api.reactions)
	}
	if _, err := h.store.React(h.ctx, "aviral/captain-x", inbound.ID, "eyes", true); err != nil {
		t.Fatal(err)
	}
	h.once()
	if len(h.api.reactions) != 0 || !slices.Equal(h.api.deleted, []string{"r-c1-eyes"}) {
		t.Fatalf("reactions %v, deleted %v", h.api.reactions, h.api.deleted)
	}
}

func TestClientSendsKeyAndDecodesIssues(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct{ Variables map[string]any }
		_ = json.Unmarshal(body, &req)
		if r.Header.Get("Authorization") != "lin_api_x" || req.Variables["team"] != "ENG" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"data":{"issues":{"nodes":[{"id":"i1","identifier":"ENG-1","title":"t","updatedAt":"2026-12-01T00:00:00Z",
"state":{"type":"started"},"team":{"key":"ENG"},"project":{"id":"p1","name":"P"},"labels":{"nodes":[{"name":"Bug"}]},
"comments":{"nodes":[{"id":"c1","body":"hi","user":{"displayName":"grace"}}]}}],"pageInfo":{"hasNextPage":false}}}}`)
	}))
	defer srv.Close()
	c := &Client{Endpoint: srv.URL, Key: "lin_api_x", HTTP: srv.Client()}
	got, err := c.Issues(context.Background(), "ENG", time.Now())
	if err != nil || len(got) != 1 {
		t.Fatalf("issues %+v, %v", got, err)
	}
	is := got[0]
	if is.Identifier != "ENG-1" || is.State != "started" || is.ProjectID != "p1" || !slices.Equal(is.Labels, []string{"Bug"}) || is.Comments[0].User.DisplayName != "grace" {
		t.Fatalf("issue %+v", is)
	}
}

func TestClientSendsAnOAuthTokenAsBearer(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		fmt.Fprint(w, `{"data":{"teams":{"nodes":[{"id":"t1"}]}}}`)
	}))
	defer srv.Close()
	for _, key := range []string{"lin_oauth_abc", "lin_api_x"} {
		c := &Client{Endpoint: srv.URL, Key: key, HTTP: srv.Client()}
		c.TeamID(context.Background(), "ENG")
	}
	if !slices.Equal(got, []string{"Bearer lin_oauth_abc", "lin_api_x"}) {
		t.Fatalf("authorization %v", got)
	}
}

func TestConfigRoutesProjectsBeforeTeams(t *testing.T) {
	c := Config{Mappings: []Mapping{{Team: "ENG", Channel: "eng"}, {Team: "ENG", Project: "p1", Channel: "p1"}}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for project, want := range map[string]string{"p1": "p1", "p2": "eng", "": "eng"} {
		if got, _ := c.channel("ENG", project); got != want {
			t.Fatalf("project %q routed to %q", project, got)
		}
	}
	if _, ok := c.channel("OPS", ""); ok {
		t.Fatal("unmapped team routed")
	}
	if err := (Config{Mappings: []Mapping{{Team: "ENG", Channel: "a"}, {Team: "ENG", Channel: "b"}}}).Validate(); err == nil {
		t.Fatal("duplicate team mapping validated")
	}
}
